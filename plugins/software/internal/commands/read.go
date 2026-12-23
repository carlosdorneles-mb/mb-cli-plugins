// Package commands holds the plugin commands as plain functions over an Env,
// so they run without cobra, a terminal or the real home in tests.
package commands

import (
	"context"
	"io"
	"slices"
	"sort"
	"strings"
	"text/tabwriter"

	"software/internal/catalog"
	"software/internal/installer"
	"software/internal/live"
	"software/internal/store"
)

// Env is what a command needs from the process.
type Env struct {
	Svc      *installer.Service
	Out, Err io.Writer
	Getenv   func(string) string
	// Color paints Out, ErrColor paints Err and Links makes names clickable;
	// ColorEnabled and LinksEnabled decide them.
	Color, ErrColor, Links bool
	// Live is the line of the step running now, nil when it cannot be drawn.
	Live *live.Line
	// Choose asks the person to pick one option.
	Choose func(ctx context.Context, prompt string, options []string) (string, error)
	// ChooseMany asks the person to pick one option or more.
	ChooseMany func(ctx context.Context, prompt string, options []string) ([]string, error)
	// Confirm asks a yes or no question; a no is mbkit.ErrDeclined.
	Confirm func(ctx context.Context, prompt string) error
	// ConfirmYes is Confirm with yes already picked, for what is expected.
	ConfirmYes func(ctx context.Context, prompt string) error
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
	// Not "update available": these copies are only updated once the person agrees.
	statusOutsideOld = "outdated, " + statusOutside
	statusOutsideNew = "newer, " + statusOutside

	statusGone        = "not in catalog"
	statusVersionGone = "version not in catalog"
)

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
	if sw.Versions[s.version].Revoked && s.by == "mb" {
		label += ", revoked" // update replaces it despite the pin
	} else if s.pinned {
		label += ", pinned"
	}
	if missing := s.missing(); len(missing) > 0 {
		label += ", missing " + strings.Join(missing, ", ")
	}
	if sw.Hidden && s.by == "" {
		label += ", hidden"
	}
	if sw.UpdateOnly && s.by == "" {
		label += ", update only"
	}
	return label
}

func (s state) missing() []string {
	if s.by != "mb" {
		return nil
	}
	return absentNames(s.companions)
}

func (s state) color(sw catalog.Software) string {
	if sw.Versions[s.version].Revoked && s.by == "mb" {
		return ansiRed
	}
	if len(s.missing()) > 0 {
		return ansiYellow
	}
	return statusColor(s.status)
}

// systemPackage is the Debian package of a copy from outside. An update of it
// takes over that same copy; any other kind would end up as a second one.
func (s state) systemPackage() string {
	name, _ := strings.CutPrefix(s.outside, installer.PackagePrefix)
	if name == s.outside {
		return ""
	}
	return name
}

// loose reports whether the copy from outside is plain files in the folder and
// under the names this plugin would link, so that it can take their place.
func (s state) loose(e Env, name string) bool {
	return s.version != "" && slices.Contains(e.Svc.LooseFiles(name), s.outside)
}

// adopt records the copy from outside that s describes. ok is false when it is
// not one this plugin can manage.
func (s state) adopt(e Env, name string) (res installer.Result, ok bool, err error) {
	if pkg := s.systemPackage(); pkg != "" && s.version != "" {
		res, err = e.Svc.Adopt(name, installer.SystemPackage{Name: pkg, Version: s.version}, s.status == statusOutsideOld)
		return res, true, err
	}
	if s.loose(e, name) {
		res, err = e.Svc.AdoptFiles(name, s.version)
		return res, true, err
	}
	return res, false, nil
}

// adoptLoose records the loose files of those of names that have them, which
// changes nothing on the machine. What cannot be recorded now stays as it is.
func adoptLoose(ctx context.Context, e Env, names []string) error {
	st, err := e.Svc.Layout.LoadState()
	if err != nil {
		return err
	}
	var adopted []string
	for _, name := range names {
		if _, installed := st.Records[name]; installed || len(e.Svc.LooseFiles(name)) == 0 {
			continue
		}
		res, _, err := ownState(ctx, e, st, e.Svc.Catalog[name]).adopt(e, name)
		if err != nil {
			e.log("debug", err.Error())
		}
		if res.Adopted {
			adopted = append(adopted, name)
		}
	}
	sayAdopted(e, adopted)
	return nil
}

func sayAdopted(e Env, names []string) {
	if len(names) > 0 {
		e.log("info", "Now managed by mb: "+strings.Join(names, ", "))
	}
}

// unlisted keeps the software out of the lists while it is not on the machine.
func unlisted(sw catalog.Software) bool { return sw.Hidden || sw.UpdateOnly }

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
	if _, listed := e.Svc.Catalog[sw.Name]; installed && !listed {
		s.status = statusGone
		return s
	}
	if !runs {
		return s
	}
	if !installed {
		if found := e.Svc.FoundOutside(ctx, sw, target, e.Getenv); found.Where != "" {
			s.version, s.status, s.by, s.outside = found.Version, statusOutside, "outside", found.Where
			if c := catalog.CompareInstalled(found.Version, target); c < 0 {
				s.status = statusOutsideOld
			} else if c > 0 {
				s.status = statusOutsideNew
			}
			return s
		}
	}
	// apt, or the updater of the software itself, may have moved it on since
	// the record was made.
	live, have := e.Svc.Live(ctx, rec)
	if live.Version != rec.Version {
		rec, s.version = live, live.Version
	}
	if rec.Format == "" && have != "" && e.Svc.RevokedVersion(sw.Name, have) == "" {
		s.version = have // a loose file, newer than the catalog or not
	} else if rec.Scope == "system" && rec.Format == "deb" && !rec.Pinned {
		if c := catalog.CompareInstalled(have, target); have != "" && c >= 0 && catalog.CompareInstalled(have, rec.Version) > 0 {
			rec.Version, s.version = target, target
			if c > 0 {
				s.version = have
			}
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
	system := sw.ScopeFor(target, plat) == "system" || rec.Scope == "system"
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
		if system && !sw.UpdateOnly {
			return "needs sudo"
		}
		return "not installed"
	}
	if !listed {
		return statusVersionGone
	}
	return "ok"
}

// Complete returns the candidates of command for the argument named target.
// Only the software argument completes; anything else yields none. A hidden
// software shows up once it is installed. An update_only one always does,
// except to install: the TAB does not look for copies from outside.
func Complete(e Env, command, target string) []string {
	if target != "software" {
		return nil
	}
	st, _ := e.Svc.Layout.LoadState() // the TAB never shows an error
	return slices.DeleteFunc(sortedNames(e.Svc.Catalog), func(name string) bool {
		_, installed := st.Records[name]
		sw := e.Svc.Catalog[name]
		return !installed && (sw.Hidden || sw.UpdateOnly && command == "install")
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
