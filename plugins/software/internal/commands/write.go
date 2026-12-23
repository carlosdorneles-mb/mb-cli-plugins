package commands

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"software/internal/installer"
	"software/internal/mbkit"
	"software/internal/store"
)

// Install installs one software. --version (MB_FLAG_VERSION) picks a version
// and pins it. A copy from outside mb would stay next to the new one, so the
// person confirms first, unless --yes (MB_FLAG_YES) is given. The companions
// go first, because the software counts on them, and one that fails stops the
// rest. Every question comes before the first change, so leaving one installs
// nothing.
func Install(ctx context.Context, e Env, args []string) error {
	var options []string
	if len(args) == 0 {
		st, err := e.Svc.Layout.LoadState()
		if err != nil {
			return err
		}
		options = offered(ctx, e, st, false)
	}
	name, err := nameArg(ctx, e, "install", args, options)
	if err != nil {
		return err
	}
	if err := refuseUpdateOnly(e, name); err != nil {
		return err
	}
	version := e.Getenv("MB_FLAG_VERSION")
	if e.Getenv("MB_FLAG_YES") != "1" {
		if err := confirmSecondCopy(ctx, e, name, version); err != nil {
			return err
		}
	}
	main := installer.Request{Name: name, Version: version, Pin: version != ""}
	if err := e.Svc.Check(main); err != nil {
		return err
	}
	companions, err := companionsToInstall(ctx, e, name, targetOf(e, main))
	if err != nil {
		return err
	}
	st, err := e.Svc.Layout.LoadState()
	if err != nil {
		return err
	}
	var reqs []installer.Request
	for _, c := range companions {
		reqs = append(reqs, installer.Request{Name: c, Companion: true})
	}
	reqs = append(reqs, main)
	e.Live.Expect(len(reqs))
	setups := make([]setup, len(reqs))
	for i, req := range reqs {
		operation := installOperation(st, req.Name, targetOf(e, req))
		if setups[i], err = askSetup(ctx, e, req.Name, targetOf(e, req), operation, e.Getenv("MB_FLAG_YES") == "1"); err != nil {
			return err
		}
	}
	for i, req := range reqs {
		if err := installOne(ctx, e, req, setups[i]); err != nil {
			if req.Companion {
				return fmt.Errorf("%s was not installed, because of its companion %s: %w", name, req.Name, err)
			}
			return err
		}
	}
	return nil
}

// refuseUpdateOnly lets an update_only software through once this plugin has
// it, so --version can still pin one.
func refuseUpdateOnly(e Env, name string) error {
	st, err := e.Svc.Layout.LoadState()
	if err != nil {
		return err
	}
	if _, installed := st.Records[name]; installed || !e.Svc.Catalog[name].UpdateOnly {
		return nil
	}
	return fmt.Errorf("mb only updates %s, on machines that already have it; run: mb software update %s", name, name)
}

func installOne(ctx context.Context, e Env, req installer.Request, s setup) error {
	if err := s.runBefore(ctx, e); err != nil {
		return err
	}
	res, err := e.Svc.Install(ctx, req)
	if err != nil {
		return err
	}
	printResult(e, res)
	if !res.Changed {
		return nil
	}
	return s.runAfter(ctx, e)
}

// targetOf is the version req installs.
func targetOf(e Env, req installer.Request) string {
	if req.Version != "" {
		return req.Version
	}
	version, _ := e.Svc.Catalog[req.Name].RecommendedFor(e.Svc.CurrentHost())
	return version
}

// installOperation names the setup an install calls for: that of an update
// when it moves an installed software to another version, and none when it
// stays where it is.
func installOperation(st store.State, name, target string) string {
	rec, had := st.Records[name]
	switch {
	case !had:
		return "install"
	case rec.Version != target:
		return "update"
	}
	return ""
}

// confirmSecondCopy asks only when the install would really leave two copies.
// What it cannot tell, such as an unknown name, is left for the install to
// report.
func confirmSecondCopy(ctx context.Context, e Env, name, version string) error {
	st, err := e.Svc.Layout.LoadState()
	if err != nil {
		return err
	}
	sw, listed := e.Svc.Catalog[name]
	if _, installed := st.Records[name]; installed || !listed {
		return nil
	}
	if version == "" {
		version, _ = sw.RecommendedFor(e.Svc.CurrentHost())
	}
	found := e.Svc.FoundOutside(ctx, sw, version, e.Getenv)
	switch dir := filepath.Dir(found.Where); {
	case found.Where == "":
		return nil
	case dir == e.Svc.Layout.Bin, dir == e.Svc.Layout.Apps:
		// The install refuses to replace what is there and says so.
		return nil
	case sw.ScopeFor(version, e.Svc.CurrentPlatform()) == "system" && !strings.HasPrefix(found.Where, "flatpak "):
		// apt works on the same package, so there is no second copy.
		return nil
	}
	have := name
	if found.Version != "" {
		have += " " + found.Version
	}
	have += " is already installed outside mb (" + found.Where + ")"
	err = e.Confirm(ctx, have+". Install another copy?")
	if errors.Is(err, mbkit.ErrNoTerminal) {
		return fmt.Errorf("%s; pass --yes to install another copy", have)
	}
	return err
}

// Remove uninstalls one software. The manifest marks it destructive, so mb
// has already asked for confirmation (or got --yes). The plugin only asks
// which one, when no name was given.
func Remove(ctx context.Context, e Env, args []string) error {
	name, err := nameArg(ctx, e, "remove", args, CompleteInstalled(e))
	if err != nil {
		return err
	}
	if e.Svc.Log != nil {
		e.Svc.Log("debug", "Removal confirmed", "yes", e.Getenv("MB_YES"))
	}
	companions, err := companionsToRemove(ctx, e, name)
	if err != nil {
		return err
	}
	// name goes first: if it stays, what it works with has to stay too.
	names := append([]string{name}, companions...)
	e.Live.Expect(len(names))
	setups, err := removalSetups(ctx, e, names)
	if err != nil {
		return err
	}
	for _, n := range names {
		if err := setups[n].runBefore(ctx, e); err != nil {
			return err
		}
		res, err := e.Svc.Remove(ctx, n)
		if err != nil {
			return err
		}
		if res.Changed {
			printDone(e, "removed", res.Name, "")
		} else {
			// The software is still there, so it gets no check mark.
			keptMark := ""
			if e.Color {
				keptMark = paint(true, ansiYellow, "- ")
			}
			fmt.Fprintf(e.Out, "%s%s is no longer managed by mb, %s\n", keptMark, paint(e.Color, ansiBold, res.Name), res.Reason)
		}
		if err := setups[n].runAfter(ctx, e); err != nil {
			return err
		}
	}
	return nil
}

// removalSetups asks about the setup of each of names, all before anything is
// removed. One the plugin cannot uninstall is left out: its data would go
// while the software stays.
func removalSetups(ctx context.Context, e Env, names []string) (map[string]setup, error) {
	st, err := e.Svc.Layout.LoadState()
	if err != nil {
		return nil, err
	}
	setups := map[string]setup{}
	for _, n := range names {
		rec, installed := st.Records[n]
		if !installed || rec.Format == "pkg" || rec.Preexisting {
			continue
		}
		if setups[n], err = askSetup(ctx, e, n, rec.Version, "remove", e.Getenv("MB_YES") == "1"); err != nil {
			return nil, err
		}
	}
	return setups, nil
}

// printResult makes what changed stand out from what stayed. Without color the
// words are the same, and only the mark is left out.
func printResult(e Env, r installer.Result) {
	version := " " + paint(e.Color, ansiGreen, r.Version)
	switch {
	case r.Skipped:
		fmt.Fprintf(e.Out, "%s %s%s\n", paint(e.Color, ansiYellow, "skipped"), r.Name, note(r.Reason))
	case !r.Changed:
		fmt.Fprintln(e.Out, paint(e.Color, ansiDim, r.Name+" is already at "+r.Version+note(r.Reason)))
	case r.From != "" && r.From != r.Version:
		printDone(e, "updated", r.Name, " "+paint(e.Color, ansiDim, r.From)+" ->"+version+note(r.Reason))
	case r.From != "":
		printDone(e, "reinstalled", r.Name, version+note(r.Reason))
	default:
		printDone(e, "installed", r.Name, version+note(r.Reason))
	}
}

const doneMark = ansiBold + ansiGreen + "✔ " + ansiReset

func printDone(e Env, verb, name, rest string) {
	mark := ""
	if e.Color {
		mark = doneMark
	}
	fmt.Fprintf(e.Out, "%s%s %s%s\n", mark, verb, paint(e.Color, ansiBold, name), rest)
}

func note(reason string) string {
	if reason == "" {
		return ""
	}
	return " (" + reason + ")"
}
