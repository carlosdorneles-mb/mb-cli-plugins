// Package commands holds the plugin commands as plain functions over an Env,
// so they run without cobra, a terminal or the real home in tests.
package commands

import (
	"context"
	"fmt"
	"io"
	"slices"
	"sort"
	"strings"
	"text/tabwriter"

	"software/internal/catalog"
	"software/internal/installer"
	"software/internal/store"
)

// Env is what a command needs from the process.
type Env struct {
	Svc      *installer.Service
	Out, Err io.Writer
	Getenv   func(string) string
	// Color paints the output and Links makes names clickable; ColorEnabled
	// and LinksEnabled decide them.
	Color, Links bool
	// Choose asks the person to pick one option.
	Choose func(ctx context.Context, prompt string, options []string) (string, error)
	// Confirm asks a yes or no question; a no is mbkit.ErrDeclined.
	Confirm func(ctx context.Context, prompt string) error
	// RunSetup runs a setup command in the person's terminal.
	RunSetup func(ctx context.Context, program string, args []string) error
}

func sortedNames[V any](m map[string]V) []string {
	names := make([]string, 0, len(m))
	for n := range m {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

func table(w io.Writer) *tabwriter.Writer { return tabwriter.NewWriter(w, 0, 8, 2, ' ', 0) }

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

const (
	statusOutside = "installed outside mb"
	// Not "update available": mb software update leaves these copies alone.
	statusOutsideOld = "outdated, " + statusOutside
	statusOutsideNew = "newer, " + statusOutside
)

// compareOutside orders have, a version read from the system, against target:
// negative when it is behind, positive when it is ahead. What a packager adds,
// a Debian epoch ("1:4.99") or a build ("4.99.0-245822"), does not count.
func compareOutside(have, target string) int {
	if have == "" {
		return 0
	}
	if _, v, ok := strings.Cut(have, ":"); ok {
		have = v
	}
	have, target = releaseOf(have), releaseOf(target)
	switch {
	case catalog.VersionLess(have, target):
		return -1
	case catalog.VersionLess(target, have):
		return 1
	}
	return 0
}

// releaseOf keeps the release numbers only, with 2.9.0 as 2.9: some tools
// print the short form.
func releaseOf(v string) string {
	if i := strings.IndexAny(v, "-+~"); i > 0 {
		v = v[:i]
	}
	for strings.HasSuffix(v, ".0") {
		v = strings.TrimSuffix(v, ".0")
	}
	return v
}

// state is a software on this machine. version is the installed one, by this
// plugin or not; by says who installed it, "mb" or "outside", and is empty
// when nobody did; outside is where a copy this plugin did not install is.
type state struct {
	target, version, status, by, outside string
	pinned                               bool
	companions                           []companion
}

// label is the status as the person reads it. Only what this plugin installed
// is said to miss a companion: the rest is not its to complete.
func (s state) label(sw catalog.Software) string {
	label := s.status
	if missing := s.missing(); len(missing) > 0 {
		label += ", missing " + strings.Join(missing, ", ")
	}
	if sw.Hidden && s.by == "" {
		label += ", hidden"
	}
	return label
}

func (s state) missing() []string {
	if s.by != "mb" {
		return nil
	}
	return absentNames(s.companions)
}

func (s state) color() string {
	if len(s.missing()) > 0 {
		return ansiYellow
	}
	return statusColor(s.status)
}

// outdated leaves out a pinned version, which is behind on purpose, and a
// downgrade.
func (s state) outdated() bool {
	return s.status == statusOutsideOld || strings.HasPrefix(s.status, "update available")
}

func currentState(ctx context.Context, e Env, st store.State, sw catalog.Software) state {
	s := ownState(ctx, e, st, sw)
	s.companions = companionsOf(ctx, e, st, sw, versionHere(e, st, sw))
	return s
}

// ownState is currentState without the companions.
func ownState(ctx context.Context, e Env, st store.State, sw catalog.Software) state {
	rec, installed := st.Records[sw.Name]
	target, runs := sw.RecommendedFor(e.Svc.CurrentHost())
	s := state{target: target, version: rec.Version, status: "unavailable", pinned: rec.Pinned}
	if installed {
		s.by = "mb"
	}
	if !runs {
		return s
	}
	if !installed {
		if found := e.Svc.FoundOutside(ctx, sw, target, e.Getenv); found.Where != "" {
			s.version, s.status, s.by, s.outside = found.Version, statusOutside, "outside", found.Where
			if c := compareOutside(found.Version, target); c < 0 {
				s.status = statusOutsideOld
			} else if c > 0 {
				s.status = statusOutsideNew
			}
			return s
		}
	}
	s.status = listStatus(sw, target, e.Svc.CurrentPlatform(), rec, installed)
	return s
}

// listStatus compares the record with target, the version update would install.
// "needs sudo" comes from the catalog scope alone: probing sudo can take
// seconds on some machines, and install checks it for real.
func listStatus(sw catalog.Software, target string, plat catalog.Platform, rec store.Record, installed bool) string {
	current, listed := sw.Versions[rec.Version]
	// A pinned record stays where it is on purpose, so it is not outdated,
	// unless its version was revoked: update replaces that one despite the pin.
	needsChange := !installed || (rec.Version != target && (!rec.Pinned || current.Revoked))
	system := sw.ScopeFor(target, plat) == "system"
	if installed && needsChange {
		status := "update available"
		// The catalog went back to an older version, and update follows it.
		if catalog.VersionLess(target, rec.Version) {
			status = "downgrade available"
		}
		if system {
			status += ", needs sudo"
		}
		return status
	}
	if !installed {
		if system {
			return "needs sudo"
		}
		return "not installed"
	}
	if !listed {
		return "pinned, not in catalog"
	}
	return "ok"
}

// Installed lists what the state file records.
func Installed(ctx context.Context, e Env, args []string) error {
	return InstalledState(ctx, e, args, true)
}

// InstalledState is Installed; withCatalog false skips the notes that compare
// the record with the catalog, for when the catalog could not be loaded.
func InstalledState(_ context.Context, e Env, args []string, withCatalog bool) error {
	if len(args) != 0 {
		return fmt.Errorf("usage: installed takes no arguments")
	}
	st, err := e.Svc.Layout.LoadState()
	if err != nil {
		return err
	}
	if len(st.Records) == 0 {
		fmt.Fprintln(e.Out, "No software installed.")
		return nil
	}
	tw := table(e.Out)
	fmt.Fprintln(tw, "NAME\tVERSION\tSCOPE\tSOURCE\tNOTES")
	for _, name := range sortedNames(st.Records) {
		r := st.Records[name]
		var notes []string
		if r.Pinned {
			notes = append(notes, "pinned")
		}
		if withCatalog {
			if sw, ok := e.Svc.Catalog[name]; !ok {
				notes = append(notes, "not in catalog")
			} else if v, ok := sw.Versions[r.Version]; !ok {
				notes = append(notes, "version not in catalog")
			} else if v.Revoked {
				notes = append(notes, "revoked")
			}
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", name, r.Version, orDash(r.Scope), orDash(r.Source), strings.Join(notes, ", "))
	}
	return tw.Flush()
}

// Complete returns the candidates for the argument named target. Only the
// software argument completes; anything else yields none. A hidden software
// shows up once it is installed.
func Complete(e Env, target string) []string {
	if target != "software" {
		return nil
	}
	st, _ := e.Svc.Layout.LoadState() // the TAB never shows an error
	return slices.DeleteFunc(sortedNames(e.Svc.Catalog), func(name string) bool {
		_, installed := st.Records[name]
		return e.Svc.Catalog[name].Hidden && !installed
	})
}

// CompleteInstalled returns the installed names, for commands that only act
// on what is already installed.
func CompleteInstalled(e Env) []string {
	st, err := e.Svc.Layout.LoadState()
	if err != nil {
		return nil
	}
	return sortedNames(st.Records)
}

// sortedVersions orders names so that "9.0" comes before "10.0". The catalog
// keeps versions in a map, so it has no order of its own to reuse.
func sortedVersions(m map[string]catalog.Version) []string {
	names := sortedNames(m)
	sort.SliceStable(names, func(i, j int) bool { return catalog.VersionLess(names[i], names[j]) })
	return names
}
