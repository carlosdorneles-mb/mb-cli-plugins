package commands

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"software/internal/installer"
	"software/internal/mbkit"
	"software/internal/store"
)

// job is one software of an install, with what was agreed about it.
type job struct {
	req   installer.Request
	setup setup
	// needs names the companions that are in the same install.
	needs []string
	// skip says the person left it out because it needs sudo.
	sudo, skip bool
	// err is what already rules it out, found before any change.
	err error
}

// Install installs one software, or those picked in the list. --version
// (MB_FLAG_VERSION) picks a version and pins it. A copy from outside mb would
// stay next to the new one, so the person confirms first, unless --yes
// (MB_FLAG_YES) is given. Every question comes before the first change, so
// leaving one installs nothing. With several, one that fails does not stop the
// others.
func Install(ctx context.Context, e Env, args []string) error {
	var options []string
	if len(args) == 0 {
		st, err := e.Svc.Layout.LoadState()
		if err != nil {
			return err
		}
		options = offered(ctx, e, st, false)
	}
	names, _, err := namesArg(ctx, e, "install", args, options)
	if err != nil {
		return err
	}
	several := len(names) > 1
	if several && e.Getenv("MB_FLAG_VERSION") != "" {
		return errors.New("--version works with one software at a time")
	}
	jobs, err := planInstall(ctx, e, names)
	if err != nil {
		return err
	}
	var going []installer.Request
	for _, j := range jobs {
		if j.err == nil && !j.skip {
			going = append(going, j.req)
		}
	}
	release, err := e.Svc.Prefetch(ctx, going)
	defer release()
	if err != nil {
		return err
	}
	if !several {
		for _, j := range jobs {
			if err := installOne(ctx, e, j, printResult); err != nil {
				if j.req.Companion {
					return fmt.Errorf("%s was not installed, because of its companion %s: %w", names[0], j.req.Name, err)
				}
				return err
			}
		}
		return nil
	}

	t := newTally(e)
	for _, j := range jobs {
		t.width = max(t.width, len(j.req.Name))
	}
	failed := map[string]bool{}
	var errs []error
	for _, j := range jobs {
		if j.skip {
			t.result(installer.Result{Name: j.req.Name, Skipped: true, Reason: reasonNoSudo})
			continue
		}
		err := j.err
		if i := slices.IndexFunc(j.needs, func(c string) bool { return failed[c] }); err == nil && i >= 0 {
			err = fmt.Errorf("%s was not installed, because of its companion %s", j.req.Name, j.needs[i])
		}
		if err == nil {
			err = installOne(ctx, e, j, func(_ Env, r installer.Result) { t.result(r) })
		}
		if errors.Is(err, mbkit.ErrCanceled) || ctx.Err() != nil {
			return err
		}
		if err != nil {
			failed[j.req.Name] = true
			errs = append(errs, err)
			t.fail(err)
		}
	}
	return t.finish(errs)
}

// planInstall asks everything about names and orders the work: companions go
// before what counts on them, each one once.
func planInstall(ctx context.Context, e Env, names []string) ([]job, error) {
	version, yes := e.Getenv("MB_FLAG_VERSION"), e.Getenv("MB_FLAG_YES") == "1"
	if err := adoptLoose(ctx, e, names); err != nil {
		return nil, err
	}
	settled, byName := map[string]bool{}, map[string]job{}
	for _, n := range names {
		settled[n] = true
	}
	var mains []string
	for _, name := range names {
		if err := refuseUpdateOnly(e, name); err != nil {
			return nil, err
		}
		if !yes {
			err := confirmSecondCopy(ctx, e, name, version)
			if errors.Is(err, mbkit.ErrDeclined) && len(names) > 1 {
				continue // the answer is about this one only
			}
			if err != nil {
				return nil, err
			}
		}
		main := installer.Request{Name: name, Version: version, Pin: version != ""}
		mains = append(mains, name)
		if err := e.Svc.Check(main); err != nil {
			if len(names) == 1 {
				return nil, err
			}
			byName[name] = job{req: main, err: err}
			continue
		}
		companions, err := companionsToInstall(ctx, e, name, targetOf(e, main), settled)
		if err != nil {
			return nil, err
		}
		for _, c := range companions {
			byName[c] = job{req: installer.Request{Name: c, Companion: true}}
		}
		byName[name] = job{req: main}
	}
	if len(mains) == 0 {
		return nil, mbkit.ErrDeclined
	}

	var jobs []job
	placed := map[string]bool{}
	place := func(j job) {
		if !placed[j.req.Name] {
			placed[j.req.Name] = true
			jobs = append(jobs, j)
		}
	}
	for _, name := range mains {
		main := byName[name]
		for _, c := range e.Svc.Catalog[name].CompanionsFor(targetOf(e, main.req), e.Svc.CurrentPlatform()) {
			if j, ok := byName[c]; ok {
				main.needs = append(main.needs, c)
				place(j) // a companion has no companions of its own
			}
		}
		place(main)
	}

	sudo, err := sudoForInstall(ctx, e, jobs, len(names) > 1 && !yes)
	if err != nil {
		return nil, err
	}
	st, err := e.Svc.Layout.LoadState()
	if err != nil {
		return nil, err
	}
	total := 0
	for i, j := range jobs {
		if j.err != nil || j.skip {
			continue
		}
		total++
		target := targetOf(e, j.req)
		if jobs[i].setup, err = askSetup(ctx, e, j.req.Name, target, installOperation(st, j.req.Name, target), yes); err != nil {
			return nil, err
		}
	}
	if sudo {
		// After the questions: leaving one of them must not cost a password.
		granted, err := openSudo(ctx, e)
		if err != nil {
			return nil, err
		}
		for i, j := range jobs {
			if granted || !j.sudo || j.err != nil {
				continue
			}
			jobs[i].err = installer.NeedsAdmin(j.req.Name)
			total--
			if len(names) == 1 {
				return nil, jobs[i].err // before its companions go in
			}
		}
	}
	e.Live.Expect(total)
	return jobs, nil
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

func installOne(ctx context.Context, e Env, j job, report func(Env, installer.Result)) error {
	if err := j.setup.runBefore(ctx, e); err != nil {
		return err
	}
	res, err := e.Svc.Install(ctx, j.req)
	if err != nil {
		return err
	}
	report(e, res)
	if !res.Changed {
		return nil
	}
	return j.setup.runAfter(ctx, e)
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

// Remove uninstalls one software, or those picked in the list. The manifest
// marks it destructive, so mb has already asked for confirmation (or got
// --yes). That was before the list, so what was picked there is confirmed
// again by name. With several, one that fails does not stop the others.
func Remove(ctx context.Context, e Env, args []string) error {
	names, picked, err := namesArg(ctx, e, "remove", args, CompleteInstalled(e))
	if err != nil {
		return err
	}
	if picked && e.Getenv("MB_YES") != "1" {
		if err := e.Confirm(ctx, "Remove "+strings.Join(names, ", ")+"?"); err != nil {
			return err
		}
	}
	if e.Svc.Log != nil {
		e.Svc.Log("debug", "Removal confirmed", "yes", e.Getenv("MB_YES"))
	}
	st, err := e.Svc.Layout.LoadState()
	if err != nil {
		return err
	}
	for _, n := range names {
		if err := refuseOutside(ctx, e, st, n); err != nil {
			return err
		}
	}
	names = companionsLast(e, st, names)
	settled := map[string]bool{}
	for _, n := range names {
		settled[n] = true
	}
	var companions []string
	for _, n := range names {
		more, err := companionsToRemove(ctx, e, n, names, settled)
		if err != nil {
			return err
		}
		companions = append(companions, more...)
	}
	all := slices.Concat(names, companions)
	var changes []change
	for _, n := range all {
		changes = append(changes, change{name: n, from: st.Records[n].Version, sudo: removalNeedsSudo(st.Records[n])})
	}
	sudo, others := split(changes)
	agreed := len(sudo) > 0
	if agreed && len(names) > 1 && len(others) > 0 && e.Getenv("MB_YES") != "1" {
		if agreed, err = agreeSudo(ctx, e, "Remove", sudo, true); err != nil {
			return err
		}
	}
	going := all
	if !agreed {
		going = slices.DeleteFunc(slices.Clone(all), func(n string) bool { return removalNeedsSudo(st.Records[n]) })
	}
	if err := confirmOriginals(ctx, e, st, going); err != nil {
		return err
	}
	setups, err := removalSetups(ctx, e, going)
	if err != nil {
		return err
	}
	granted := true
	if agreed {
		if granted, err = openSudo(ctx, e); err != nil {
			return err
		}
		if !granted && len(names) == 1 {
			return installer.NeedsAdmin(sudo[0].name)
		}
	}
	// Removing the files of one in the home is instant and shows no step.
	steps := 0
	for _, n := range going {
		if rec := st.Records[n]; rec.Source == "brew" || granted && removalNeedsSudo(rec) {
			steps++
		}
	}
	e.Live.Expect(steps)
	if len(names) == 1 {
		// What was named goes first: if it stays, its companions have to stay too.
		for _, n := range all {
			if err := removeOne(ctx, e, n, setups[n], printRemoved); err != nil {
				return err
			}
		}
		return nil
	}

	t := newTally(e)
	for _, n := range all {
		t.width = max(t.width, len(n))
	}
	stays := map[string]bool{}
	var errs []error
	for i, n := range all {
		if i >= len(names) {
			mains := companionTo(e, st, n)
			if j := slices.IndexFunc(mains, func(m string) bool { return stays[m] }); j >= 0 {
				e.log("info", n+" stays installed, because "+mains[j]+" was not removed")
				continue
			}
		}
		var err error
		switch needs := removalNeedsSudo(st.Records[n]); {
		case needs && !agreed:
			stays[n] = true
			t.result(installer.Result{Name: n, Version: st.Records[n].Version, Skipped: true, Reason: reasonNoSudo})
			continue
		case needs && !granted:
			err = installer.NeedsAdmin(n)
		default:
			err = removeOne(ctx, e, n, setups[n], func(_ Env, r installer.Result) { t.removed(r) })
		}
		if errors.Is(err, mbkit.ErrCanceled) || ctx.Err() != nil {
			return err
		}
		if err != nil {
			stays[n] = true
			errs = append(errs, err)
			t.fail(err)
		}
	}
	return t.finish(errs)
}

// refuseOutside says why a copy this plugin did not install stays. A loose one
// can be removed after an update records it; a package would only be forgotten.
func refuseOutside(ctx context.Context, e Env, st store.State, name string) error {
	sw, listed := e.Svc.Catalog[name]
	if _, installed := st.Records[name]; installed || !listed {
		return nil
	}
	s := ownState(ctx, e, st, sw)
	switch {
	case s.by == "":
		return nil
	case s.loose(e, name):
		return fmt.Errorf("%s was installed outside mb (%s); to remove it with mb, first run: mb software update %s", name, s.outside, name)
	}
	return fmt.Errorf("%s was installed outside mb (%s); remove it with the tool that installed it", name, s.outside)
}

// confirmOriginals names the files that this plugin did not install before they
// are deleted: unlike a system package, nothing else would bring them back.
func confirmOriginals(ctx context.Context, e Env, st store.State, names []string) error {
	var files []string
	for _, n := range names {
		files = append(files, e.Svc.NotOurs(st.Records[n])...)
	}
	if len(files) == 0 || e.Getenv("MB_YES") == "1" {
		return nil
	}
	err := e.Confirm(ctx, "Delete "+strings.Join(files, ", ")+", installed outside mb?")
	if errors.Is(err, mbkit.ErrNoTerminal) {
		return errors.New("it would delete files installed outside mb; pass --yes to confirm")
	}
	return err
}

// companionsLast puts the companions among names after what uses them, whose
// setup may still need them.
func companionsLast(e Env, st store.State, names []string) []string {
	var first, last []string
	for _, n := range names {
		if slices.ContainsFunc(companionTo(e, st, n), func(main string) bool { return slices.Contains(names, main) }) {
			last = append(last, n)
		} else {
			first = append(first, n)
		}
	}
	return append(first, last...)
}

func removeOne(ctx context.Context, e Env, name string, s setup, report func(Env, installer.Result)) error {
	if err := s.runBefore(ctx, e); err != nil {
		return err
	}
	res, err := e.Svc.Remove(ctx, name)
	if err != nil {
		return err
	}
	report(e, res)
	return s.runAfter(ctx, e)
}

func printRemoved(e Env, r installer.Result) {
	if r.Changed {
		printDone(e, "removed", r.Name, "")
		return
	}
	// The software is still there, so it gets no check mark.
	keptMark := ""
	if e.Color {
		keptMark = paint(true, ansiYellow, "- ")
	}
	fmt.Fprintf(e.Out, "%s%s is no longer managed by mb, %s\n", keptMark, paint(e.Color, ansiBold, r.Name), r.Reason)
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
