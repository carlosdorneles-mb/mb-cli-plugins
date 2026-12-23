// Package commands holds the plugin commands as plain functions over an Env,
// so they run without cobra, a terminal or the real home in tests.
package commands

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"sort"
	"strings"
	"sync"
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

// List prints the catalog with each installed version and status. Software
// with no download for this machine is left out unless it is installed or
// --all (MB_FLAG_ALL) is given.
func List(ctx context.Context, e Env, args []string) error {
	if len(args) != 0 {
		return fmt.Errorf("usage: list [--all]")
	}
	st, err := e.Svc.Layout.LoadState()
	if err != nil {
		return err
	}
	host := e.Svc.CurrentHost()
	all := e.Getenv("MB_FLAG_ALL") == "1"

	var buf bytes.Buffer
	var rows []listRow
	tw := table(&buf)
	fmt.Fprintln(tw, "NAME\tKIND\tRECOMMENDED\tINSTALLED\tSTATUS")
	var names []string
	for _, name := range sortedNames(e.Svc.Catalog) {
		_, installed := st.Records[name]
		_, runs := e.Svc.Catalog[name].RecommendedFor(host)
		if all || installed || runs {
			names = append(names, name)
		}
	}
	// In parallel: reading the version of a copy from outside runs it.
	states := make([]state, len(names))
	var wg sync.WaitGroup
	for i, name := range names {
		wg.Go(func() { states[i] = currentState(ctx, e, st, e.Svc.Catalog[name]) })
	}
	wg.Wait()
	for i, name := range names {
		sw, s := e.Svc.Catalog[name], states[i]
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", name, sw.Kind, orDash(s.target), orDash(s.version), s.status)
		rows = append(rows, listRow{name, sw.Homepage, s.status, statusColor(s.status)})
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	_, err = io.WriteString(e.Out, paintList(buf.String(), rows, e.Color, e.Links))
	return err
}

const statusOutside = "installed outside mb"

// state is a software on this machine. version is the installed one, by this
// plugin or not; outside is where a copy it did not install is.
type state struct{ target, version, status, outside string }

func currentState(ctx context.Context, e Env, st store.State, sw catalog.Software) state {
	rec, installed := st.Records[sw.Name]
	target, runs := sw.RecommendedFor(e.Svc.CurrentHost())
	s := state{target: target, version: rec.Version, status: "unavailable"}
	if !runs {
		return s
	}
	if !installed {
		if found := e.Svc.FoundOutside(ctx, sw, target, e.Getenv); found.Where != "" {
			s.version, s.status, s.outside = found.Version, statusOutside, found.Where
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
		if system {
			return "update available, needs sudo"
		}
		return "update available"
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
// software argument completes; anything else yields none.
func Complete(e Env, target string) []string {
	if target != "software" {
		return nil
	}
	return sortedNames(e.Svc.Catalog)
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
