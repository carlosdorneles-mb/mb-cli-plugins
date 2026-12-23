package commands

import (
	"context"
	"errors"
	"fmt"
	"io"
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
		options = offered(e, st, false)
	}
	name, err := nameArg(ctx, e, "install", args, options)
	if err != nil {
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

func installOne(ctx context.Context, e Env, req installer.Request, s setup) error {
	if err := s.runBefore(ctx, e); err != nil {
		return err
	}
	res, err := e.Svc.Install(ctx, req)
	if err != nil {
		return err
	}
	printResult(e.Out, res)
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

// Update moves one software, or every installed one, to the recommended
// version. --force (MB_FLAG_FORCE) reinstalls, pinned ones included.
func Update(ctx context.Context, e Env, args []string) error {
	if len(args) > 1 {
		return errors.New("usage: update [<software>] [--force]")
	}
	name := ""
	if len(args) == 1 {
		name = args[0]
	}
	var agreed setup
	results, err := e.Svc.Update(ctx, name, e.Getenv("MB_FLAG_FORCE") == "1", installer.UpdateHooks{
		Before: func(n, version string) error {
			var err error
			if agreed, err = askSetup(ctx, e, n, version, "update", false); err != nil {
				return err
			}
			return agreed.runBefore(ctx, e)
		},
		After: func(string, string) error { return agreed.runAfter(ctx, e) },
	})
	// What did succeed is printed even when another software failed.
	for _, r := range results {
		printResult(e.Out, r)
	}
	if err != nil {
		return err
	}
	if name == "" {
		if len(results) == 0 {
			fmt.Fprintln(e.Out, "No software installed.")
		}
		return nil
	}
	st, err := e.Svc.Layout.LoadState()
	if err != nil {
		return err
	}
	sw := e.Svc.Catalog[name]
	warnAbsent(e, name, absentNames(companionsOf(ctx, e, st, sw, versionHere(e, st, sw))))
	return nil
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
			fmt.Fprintf(e.Out, "removed %s\n", res.Name)
		} else {
			fmt.Fprintf(e.Out, "forgot %s%s\n", res.Name, note(res.Reason))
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

func printResult(w io.Writer, r installer.Result) {
	switch {
	case r.Skipped:
		fmt.Fprintf(w, "skipped %s%s\n", r.Name, note(r.Reason))
	case !r.Changed:
		fmt.Fprintf(w, "%s is already at %s%s\n", r.Name, r.Version, note(r.Reason))
	case r.From != "" && r.From != r.Version:
		fmt.Fprintf(w, "updated %s %s -> %s%s\n", r.Name, r.From, r.Version, note(r.Reason))
	case r.From != "":
		fmt.Fprintf(w, "reinstalled %s %s%s\n", r.Name, r.Version, note(r.Reason))
	default:
		fmt.Fprintf(w, "installed %s %s%s\n", r.Name, r.Version, note(r.Reason))
	}
}

func note(reason string) string {
	if reason == "" {
		return ""
	}
	return " (" + reason + ")"
}
