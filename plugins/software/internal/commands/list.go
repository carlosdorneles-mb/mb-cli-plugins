package commands

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"sync"

	"software/internal/catalog"
	"software/internal/installer"
	"software/internal/mbkit"
	"software/internal/store"
)

// listFilter keeps part of the list; empty is what to say when nothing is left.
type listFilter struct {
	flag, empty string
	keep        func(state) bool
}

var listFilters = []listFilter{
	{"MB_FLAG_INSTALLED", "No installed software.", func(s state) bool { return s.by != "" }},
	{"MB_FLAG_MISSING", "Every software is installed.", func(s state) bool { return s.by == "" }},
	{"MB_FLAG_OUTDATED", "No outdated software.", state.outdated},
}

func pickFilter(getenv func(string) string) (listFilter, error) {
	picked := listFilter{keep: func(state) bool { return true }}
	for _, f := range listFilters {
		if getenv(f.flag) != "1" {
			continue
		}
		if picked.flag != "" {
			return listFilter{}, errors.New("--installed, --missing and --outdated cannot be used together")
		}
		picked = f
	}
	return picked, nil
}

// List prints the catalog with each installed version and status. Software
// with no download for this machine, hidden or update_only, is left out unless it is installed or
// --all (MB_FLAG_ALL) is given. --kind (MB_FLAG_KIND), --installed, --missing
// and --outdated keep part of it, --json (MB_OUTPUT) prints it for scripts, and --filter
// (MB_FLAG_FILTER) lets the person pick one to see its details.
func List(ctx context.Context, e Env, args []string) error {
	if len(args) != 0 {
		return errors.New("usage: list [--all] [--kind <kind>] [--installed | --missing | --outdated] [--filter] [--json]")
	}
	filter, err := pickFilter(e.Getenv)
	if err != nil {
		return err
	}
	st, err := e.Svc.Layout.LoadState()
	if err != nil {
		return err
	}
	host := e.Svc.CurrentHost()
	all := e.Getenv("MB_FLAG_ALL") == "1"
	kind := e.Getenv("MB_FLAG_KIND")
	var listed []catalog.Software
	names := maps.Clone(e.Svc.Catalog)
	for name := range st.Records {
		if _, ok := names[name]; !ok {
			// It left the catalog, but it is still on the machine.
			names[name] = catalog.Software{Name: name}
		}
	}
	for _, name := range sortedNames(names) {
		sw := names[name]
		if kind != "" && sw.Kind != kind {
			continue
		}
		_, installed := st.Records[name]
		if _, runs := sw.RecommendedFor(host); all || installed || runs {
			listed = append(listed, sw)
		}
	}
	// In parallel: reading the version of a copy from outside runs it.
	states := make([]state, len(listed))
	var wg sync.WaitGroup
	for i, sw := range listed {
		wg.Go(func() { states[i] = currentState(ctx, e, st, sw) })
	}
	wg.Wait()
	if err := adoptListed(ctx, e, st, listed, states); err != nil {
		return err
	}
	// The filters depend on the state, so they come after it.
	var shown []catalog.Software
	var kept []state
	for i, s := range states {
		if unlisted(listed[i]) && !all && s.by == "" {
			continue
		}
		if filter.keep(s) {
			shown, kept = append(shown, listed[i]), append(kept, s)
		}
	}
	asJSON, ask := e.Getenv("MB_OUTPUT") == "json", e.Getenv("MB_FLAG_FILTER") == "1"
	if asJSON && ask {
		return errors.New("--filter and --json cannot be used together")
	}
	if asJSON {
		return listJSON(e.Out, shown, kept)
	}
	empty := filter.empty
	if kind != "" {
		empty = fmt.Sprintf("No software of kind %s to show.", kind)
	}
	if len(shown) == 0 && empty != "" {
		_, err := fmt.Fprintln(e.Out, empty)
		return err
	}
	text, rows, err := listText(shown, kept)
	if err != nil {
		return err
	}
	if ask && len(rows) > 0 {
		return pickAndShow(ctx, e, text)
	}
	_, err = io.WriteString(e.Out, paintList(text, rows, e.Color, e.Links))
	return err
}

// adoptListed records the system packages from outside, so that update takes
// care of them, and updates their states. It installs nothing. One that cannot
// be recorded now, as during an install, stays listed as it is.
func adoptListed(ctx context.Context, e Env, st store.State, listed []catalog.Software, states []state) error {
	var adopted []string
	for i, s := range states {
		name, pkg := listed[i].Name, s.systemPackage()
		if pkg == "" || s.version == "" || st.Released[name] {
			continue
		}
		if _, err := e.Svc.Adopt(name, installer.SystemPackage{Name: pkg, Version: s.version}, s.status == statusOutsideOld); err != nil {
			e.log("debug", err.Error())
			continue
		}
		adopted = append(adopted, name)
	}
	if len(adopted) == 0 {
		return nil
	}
	st, err := e.Svc.Layout.LoadState()
	if err != nil {
		return err
	}
	for i, sw := range listed {
		if slices.Contains(adopted, sw.Name) {
			states[i] = currentState(ctx, e, st, sw)
		}
	}
	e.log("info", "Now managed by mb: "+strings.Join(adopted, ", "))
	return nil
}

// pickAndShow offers the lines of the list, so the person chooses knowing the
// version and the status, and shows the details of the chosen one.
func pickAndShow(ctx context.Context, e Env, text string) error {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	choice, err := e.Choose(ctx, "Which software to show?", lines[1:])
	if errors.Is(err, mbkit.ErrNoTerminal) {
		return errors.New("--filter needs a terminal")
	}
	if err != nil {
		return err
	}
	name, _, _ := strings.Cut(strings.TrimSpace(choice), " ")
	return Info(ctx, e, []string{name})
}

// listText aligns the list without color; rows follow its lines, header aside.
func listText(shown []catalog.Software, states []state) (string, []listRow, error) {
	var buf bytes.Buffer
	rows := make([]listRow, len(shown))
	tw := table(&buf)
	fmt.Fprintln(tw, "NAME\tKIND\tRECOMMENDED\tINSTALLED\tSTATUS")
	for i, sw := range shown {
		s := states[i]
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", sw.Name, orDash(sw.Kind), orDash(s.target), orDash(s.version), s.label(sw))
		rows[i] = listRow{name: sw.Name, homepage: sw.Homepage, status: s.label(sw), color: s.color(sw)}
		if s.outside != "" {
			rows[i].outside = orDash(s.version)
		}
	}
	if err := tw.Flush(); err != nil {
		return "", nil, err
	}
	return buf.String(), rows, nil
}

// listItem is a contract with scripts: add fields, never rename or remove one.
// A null says there is nothing to report, or that it is not known.
type listItem struct {
	Name        string  `json:"name"`
	Description string  `json:"description"`
	Kind        string  `json:"kind"`
	Homepage    *string `json:"homepage"`
	Recommended string  `json:"recommended"`
	Version     *string `json:"version"`
	InstalledBy *string `json:"installed_by"`
	Location    *string `json:"location"`
	Pinned      bool    `json:"pinned"`
	Outdated    bool    `json:"outdated"`
	Hidden      bool    `json:"hidden"`
	UpdateOnly  bool    `json:"update_only"`
	Status      string  `json:"status"`

	Companions []listCompanion `json:"companions"`
}

type listCompanion struct {
	Name      string `json:"name"`
	Installed bool   `json:"installed"`
}

func listJSON(w io.Writer, shown []catalog.Software, states []state) error {
	orNull := func(s string) *string {
		if s == "" {
			return nil
		}
		return &s
	}
	// Never nil, so an empty list prints [] and not null.
	items := make([]listItem, len(shown))
	for i, sw := range shown {
		s := states[i]
		items[i] = listItem{
			Name: sw.Name, Description: sw.Description, Kind: sw.Kind, Homepage: orNull(sw.Homepage),
			Recommended: s.target, Version: orNull(s.version), InstalledBy: orNull(s.by),
			Location: orNull(s.outside), Pinned: s.pinned, Outdated: s.outdated(), Hidden: sw.Hidden, UpdateOnly: sw.UpdateOnly, Status: s.label(sw),
			Companions: make([]listCompanion, len(s.companions)),
		}
		for j, c := range s.companions {
			items[i].Companions[j] = listCompanion{c.name, c.by != ""}
		}
	}
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	return enc.Encode(items)
}
