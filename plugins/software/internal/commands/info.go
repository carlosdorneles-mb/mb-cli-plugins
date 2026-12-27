package commands

import (
	"bytes"
	"cmp"
	"context"
	"fmt"
	"io"
	"strings"

	"software/internal/catalog"
	"software/internal/mbkit"
	"software/internal/store"
)

// infoItem is a contract with scripts, as listItem.
type infoItem struct {
	listItem
	Scope    string        `json:"scope"`
	Source   string        `json:"source"`
	Versions []infoVersion `json:"versions"`
}

// infoVersion is one row of the version table. Unsupported is why it does not
// serve this machine, null when it does.
type infoVersion struct {
	Version     string  `json:"version"`
	Source      string  `json:"source"`
	Recommended bool    `json:"recommended"`
	Installed   bool    `json:"installed"`
	Revoked     bool    `json:"revoked"`
	Unsupported *string `json:"unsupported"`
}

// Info prints the details of one software, for scripts with --json (MB_OUTPUT).
func Info(ctx context.Context, e Env, args []string) error {
	st, err := e.Svc.Layout.LoadState()
	if err != nil {
		return err
	}
	asJSON := e.Getenv("MB_OUTPUT") == "json"
	if asJSON && len(args) == 0 {
		return missingName("info", mbkit.ErrNoTerminal) // a script has no one to pick from the list
	}
	name, err := nameArg(ctx, e, "info", args, offered(ctx, e, st, true))
	if err != nil {
		return err
	}
	// Checked before any lookup so a path-like name never reaches a path.
	if !catalog.ValidName(name) {
		return fmt.Errorf("invalid software name %q", name)
	}
	sw, ok := e.Svc.Catalog[name]
	if rec, installed := st.Records[name]; !ok && installed {
		return fmt.Errorf("%s %s is installed, but it is no longer in the catalog; to remove it, run: mb software remove %s", name, rec.Version, name)
	}
	if !ok {
		return fmt.Errorf("%s is not in the catalog", name)
	}
	host := e.Svc.CurrentHost()
	rec, installed := st.Records[name]
	current := currentState(ctx, e, st, sw)
	target, status := current.target, current.status
	if asJSON {
		item := infoItem{
			listItem: toListItem(sw, current), Scope: sw.ScopeFor(target, host.Platform),
			Source: sw.Versions[target].Source, Versions: []infoVersion{},
		}
		for _, v := range sortedVersions(sw.Versions) {
			ver := sw.Versions[v]
			item.Versions = append(item.Versions, infoVersion{v, ver.Source, v == target, v == rec.Version, ver.Revoked, orNull(ver.Unsupported(host))})
		}
		return writeJSON(e.Out, item)
	}
	have := orDash(current.version)
	if current.outside != "" {
		have = "outside mb (" + current.outside + ")"
		if current.version != "" {
			have = current.version + ", " + have
		}
	}
	homepage := orDash(sw.Homepage)
	if e.Links && sw.Homepage != "" {
		homepage = link(sw.Homepage, sw.Homepage)
	}

	var b strings.Builder
	field := func(label, value string) {
		if label != "" {
			label += ":"
		}
		// Padded before painting: escapes would count as width.
		b.WriteString(paint(e.Color, ansiDim, fmt.Sprintf("%-14s", label)) + value + "\n")
	}
	if e.Color {
		fmt.Fprintf(&b, "%s  %s\n%s\n\n", paint(true, ansiBold, sw.Name), orDash(target), sw.Description)
	} else {
		field("Name", sw.Name)
		field("Description", sw.Description)
	}
	field("Status", paint(e.Color, current.color(), current.label(sw)))
	field("Installed", have)
	field("Recommended", orDash(target))
	field("Homepage", homepage)
	field("Kind", sw.Kind)
	field("Scope", sw.ScopeFor(target, host.Platform))
	field("Source", orDash(sw.Versions[target].Source))
	if len(current.companions) > 0 {
		field("Companions", companionList(current.companions))
	}
	if mains := companionTo(e, st, name); len(mains) > 0 {
		field("Companion of", strings.Join(mains, ", "))
	}
	if sw.Shell() {
		field("Shell setup", "add to ~/.zshrc or ~/.bashrc once: "+e.Svc.InitLine())
	}
	label := "Setup"
	for _, m := range sw.SetupFor(versionHere(e, st, sw), host.Platform).Moments() {
		for _, step := range catalog.StepsFor(m.Steps, host.Platform) {
			field(label, strings.ReplaceAll(m.Label, "_", " ")+": "+step.Description)
			field("", paint(e.Color, ansiDim, "  "+commandLine(step.Run)))
			label = ""
		}
	}
	b.WriteString("\n" + versionTable(sw, host, target, rec.Version, e.Color))
	next, command := nextStep(name, status, rec, installed)
	switch {
	case current.by == "outside" && current.outdated() && current.updatable(e, name):
		next, command = "Update", "mb software update "+name
		if status == statusOutsideNew {
			next = "Downgrade"
		}
	case sw.UpdateOnly && current.by == "":
		next, command = "", ""
	}
	if missing := current.missing(); command == "" && len(missing) > 0 {
		next, command = "Install", "mb software install "+missing[0]
	}
	if command != "" {
		b.WriteString("\n")
		field(next, paint(e.Color, ansiBold, command))
	}
	_, err = io.WriteString(e.Out, b.String())
	return err
}

func companionList(companions []companion) string {
	var out []string
	for _, c := range companions {
		text := c.name
		if v := cmp.Or(c.version, c.target); v != "" {
			text += " " + v
		}
		out = append(out, text+" ("+c.status+")")
	}
	return strings.Join(out, ", ")
}

// nextStep is the command that moves the software forward, if there is one.
func nextStep(name, status string, rec store.Record, installed bool) (label, command string) {
	switch {
	case status == "unavailable", strings.HasSuffix(status, statusOutside):
		return "", ""
	case !installed:
		return "Install", "mb software install " + name
	case strings.HasPrefix(status, "update available"):
		return "Update", "mb software update " + name
	case strings.HasPrefix(status, "downgrade available"):
		return "Downgrade", "mb software update " + name
	case rec.Pinned && status != "ok":
		return "Update", "mb software update --force " + name
	}
	return "", ""
}

func versionTable(sw catalog.Software, host catalog.Host, target, have string, color bool) string {
	var buf bytes.Buffer
	var plain, painted []string
	tw := table(&buf)
	fmt.Fprintln(tw, "VERSION\tSOURCE\tNOTES")
	for _, v := range sortedVersions(sw.Versions) {
		ver := sw.Versions[v]
		var notes, styled []string
		add := func(note, style string) {
			notes = append(notes, note)
			styled = append(styled, paint(color, style, note))
		}
		if v == target {
			add("recommended", ansiGreen)
		}
		if v == have {
			add("installed", ansiGreen)
		}
		if ver.Revoked {
			add("revoked", ansiRed)
		}
		if why := ver.Unsupported(host); why != "" {
			add(why, ansiDim)
		}
		plain = append(plain, strings.Join(notes, ", "))
		painted = append(painted, strings.Join(styled, ", "))
		fmt.Fprintf(tw, "%s\t%s\t%s\n", v, orDash(ver.Source), plain[len(plain)-1])
	}
	_ = tw.Flush() // a bytes.Buffer never fails
	lines := strings.Split(strings.TrimRight(buf.String(), "\n"), "\n")
	lines[0] = paint(color, ansiBold, lines[0])
	for i := range plain {
		lines[i+1] = strings.TrimSuffix(lines[i+1], plain[i]) + painted[i]
	}
	return strings.Join(lines, "\n") + "\n"
}
