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
func List(_ context.Context, e Env, args []string) error {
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
	for _, name := range sortedNames(e.Svc.Catalog) {
		sw := e.Svc.Catalog[name]
		rec, installed := st.Records[name]
		target, runs := sw.RecommendedFor(host)
		if !all && !installed && !runs {
			continue
		}
		status := "unavailable"
		if runs {
			status = listStatus(sw, target, host.Platform, rec, installed)
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", name, sw.Kind, orDash(target), orDash(rec.Version), status)
		rows = append(rows, listRow{name, sw.Homepage, status, statusColor(status, installed)})
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	_, err = io.WriteString(e.Out, paintList(buf.String(), rows, e.Color, e.Links))
	return err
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
	if !installed && system {
		return "needs sudo"
	}
	if installed && !listed {
		return "pinned, not in catalog"
	}
	return "ok"
}

// Info prints the details of one software.
func Info(_ context.Context, e Env, args []string) error {
	if len(args) != 1 {
		return fmt.Errorf("usage: info <software>")
	}
	name := args[0]
	// Checked before any lookup so a path-like name never reaches a path.
	if !catalog.ValidName(name) {
		return fmt.Errorf("invalid software name %q", name)
	}
	sw, ok := e.Svc.Catalog[name]
	if !ok {
		return fmt.Errorf("%s is not in the catalog", name)
	}
	host := e.Svc.CurrentHost()
	target, _ := sw.RecommendedFor(host)
	rec := sw.Versions[target]
	fmt.Fprintf(e.Out, "Name:         %s\n", sw.Name)
	fmt.Fprintf(e.Out, "Description:  %s\n", sw.Description)
	fmt.Fprintf(e.Out, "Homepage:     %s\n", orDash(sw.Homepage))
	fmt.Fprintf(e.Out, "Kind:         %s\n", sw.Kind)
	fmt.Fprintf(e.Out, "Scope:        %s\n", sw.ScopeFor(target, host.Platform))
	fmt.Fprintf(e.Out, "Source:       %s\n", orDash(rec.Source))
	fmt.Fprintf(e.Out, "Recommended:  %s\n", orDash(target))
	if sw.Kind == "shell" {
		fmt.Fprintf(e.Out, "Shell setup:  add to ~/.zshrc or ~/.bashrc once: %s\n", e.Svc.InitLine())
	}
	fmt.Fprintln(e.Out)

	tw := table(e.Out)
	fmt.Fprintln(tw, "VERSION\tSOURCE\tNOTES")
	for _, v := range sortedVersions(sw.Versions) {
		ver := sw.Versions[v]
		var notes []string
		if v == target {
			notes = append(notes, "recommended")
		}
		if ver.Revoked {
			notes = append(notes, "revoked")
		}
		if why := ver.Unsupported(host); why != "" {
			notes = append(notes, why)
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\n", v, orDash(ver.Source), strings.Join(notes, ", "))
	}
	return tw.Flush()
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
