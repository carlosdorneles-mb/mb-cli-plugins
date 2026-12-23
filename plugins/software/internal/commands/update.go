package commands

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"software/internal/installer"
	"software/internal/mbkit"
	"software/internal/store"
)

// Reported is a failure the person has already read, so it only decides the
// exit code.
type Reported struct{ Err error }

func (r Reported) Error() string { return r.Err.Error() }
func (r Reported) Unwrap() error { return r.Err }

// Update moves one software, or every installed one, to the recommended
// version. --force (MB_FLAG_FORCE) reinstalls, pinned ones included. One that is
// named and came from outside as a system package is taken over; without a
// name, the person is asked about the outdated ones, before anything changes,
// and those that need no update are only recorded. What needs sudo is named
// before anything changes: the person can leave it out, and the password is
// asked for once.
func Update(ctx context.Context, e Env, args []string) error {
	if len(args) > 1 {
		return errors.New("usage: update [<software>] [--force]")
	}
	if len(args) == 1 {
		return update(ctx, e, args[0], updatePlan{}, func(_ string, r installer.Result, err error) {
			if err == nil || r.Changed {
				printResult(e, r)
			}
		})
	}
	return updateAll(ctx, e)
}

func updateAll(ctx context.Context, e Env) error {
	if err := adoptLoose(ctx, e, sortedNames(e.Svc.Catalog)); err != nil {
		return err
	}
	st, err := e.Svc.Layout.LoadState()
	if err != nil {
		return err
	}
	outside, fresh := outsidePackages(ctx, e, st)
	if len(st.Records)+len(outside)+len(fresh) == 0 {
		fmt.Fprintln(e.Out, "No software installed.")
		return nil
	}
	if outside, err = agreeOutside(ctx, e, outside); err != nil {
		return err
	}
	if len(st.Records)+len(outside)+len(fresh) == 0 {
		return nil
	}

	changes := toMove(ctx, e, st)
	plan, going, err := planUpdate(ctx, e, st, changes, outside)
	if err != nil {
		return err
	}
	release, err := e.Svc.Prefetch(ctx, going)
	defer release()
	if err != nil {
		return err
	}

	t := newTally(e)
	names := append([]string{""}, outside...)
	for _, name := range slices.Concat(sortedNames(st.Records), outside, sortedNames(fresh)) {
		t.width = max(t.width, len(name))
	}
	e.Live.Expect(len(going))
	var errs []error
	for i, name := range names {
		if i == 0 && len(st.Records) == 0 {
			continue
		}
		failed := t.failed
		err := update(ctx, e, name, plan, t.add)
		if errors.Is(err, mbkit.ErrCanceled) || ctx.Err() != nil {
			return err
		}
		if err != nil && t.failed == failed {
			t.fail(err) // before it got to any software
		}
		errs = append(errs, err)
	}
	for _, name := range sortedNames(fresh) {
		res, err := e.Svc.Adopt(name, fresh[name], false)
		t.add(name, res, err)
		errs = append(errs, err)
	}
	return t.finish(errs)
}

// updatePlan is what was settled before an update of everything.
type updatePlan struct {
	// skipped need sudo and the person left them out; denied need it and did not
	// get it.
	skipped, denied map[string]bool
	setups          map[string]setup
}

func (p updatePlan) leave(name string) (string, error) {
	switch {
	case p.skipped[name]:
		return reasonNoSudo, nil
	case p.denied[name]:
		return "", installer.NeedsAdmin(name)
	}
	return "", nil
}

// planUpdate asks everything about changes and about the packages from outside,
// already agreed on, the password last. going is what the update installs.
func planUpdate(ctx context.Context, e Env, st store.State, changes []change, outside []string) (p updatePlan, going []installer.Request, err error) {
	p = updatePlan{skipped: map[string]bool{}, setups: map[string]setup{}}
	sudo, others := split(changes)
	needs := slices.Clone(outside)
	if len(sudo) > 0 {
		agreed, err := agreeSudo(ctx, e, "Update", sudo, len(outside)+len(others) > 0)
		if err != nil {
			return p, nil, err
		}
		for _, c := range sudo {
			if p.skipped[c.name] = !agreed; agreed {
				needs = append(needs, c.name)
			}
		}
	}

	force := e.Getenv("MB_FLAG_FORCE") == "1"
	ask := func(name, version string) (err error) {
		p.setups[name], err = askSetup(ctx, e, name, version, "update", false)
		return err
	}
	for _, c := range changes {
		if p.skipped[c.name] {
			continue
		}
		going = append(going, installer.Request{Name: c.name, Force: force})
		if !c.reinstall {
			if err := ask(c.name, c.to); err != nil {
				return p, nil, err
			}
		}
	}
	for _, n := range outside {
		sw := e.Svc.Catalog[n]
		going = append(going, installer.Request{Name: n, TakeOver: ownState(ctx, e, st, sw).systemPackage()})
		target, _ := sw.RecommendedFor(e.Svc.CurrentHost())
		if err := ask(n, target); err != nil {
			return p, nil, err
		}
	}
	if p.denied, err = denySudo(ctx, e, needs); err != nil {
		return p, nil, err
	}
	return p, slices.DeleteFunc(going, func(r installer.Request) bool { return p.denied[r.Name] }), nil
}

// toMove lists the installed software an update of everything changes.
func toMove(ctx context.Context, e Env, st store.State) []change {
	force := e.Getenv("MB_FLAG_FORCE") == "1"
	var list []change
	for _, name := range sortedNames(st.Records) {
		if _, runs := e.Svc.Catalog[name].RecommendedFor(e.Svc.CurrentHost()); !runs {
			continue
		}
		rec, have := e.Svc.Live(ctx, st.Records[name])
		target := e.Svc.UpdateTarget(name, rec, force)
		if !force && target == rec.Version {
			continue
		}
		if have == "" {
			have = rec.Version
		}
		list = append(list, change{
			name: name, from: have, to: target, reinstall: target == rec.Version,
			sudo: e.Svc.NeedsSudo(ctx, installer.Request{Name: name, Force: force}),
		})
	}
	return list
}

// outsidePackages finds the system packages from outside: the names of those
// behind the catalog, and the ones that need no update.
func outsidePackages(ctx context.Context, e Env, st store.State) (outdated []string, fresh map[string]installer.SystemPackage) {
	fresh = map[string]installer.SystemPackage{}
	for _, name := range sortedNames(e.Svc.Catalog) {
		sw := e.Svc.Catalog[name]
		target, runs := sw.RecommendedFor(e.Svc.CurrentHost())
		art, _ := sw.Versions[target].ArtifactFor(e.Svc.CurrentPlatform())
		if _, installed := st.Records[name]; installed || !runs || art.Format != "deb" {
			continue
		}
		s := ownState(ctx, e, st, sw)
		switch pkg := s.systemPackage(); {
		case pkg == "" || s.version == "":
		case s.status == statusOutsideOld, e.Svc.RevokedVersion(name, s.version) != "":
			outdated = append(outdated, name)
		case !st.Released[name]:
			fresh[name] = installer.SystemPackage{Name: pkg, Version: s.version}
		}
	}
	return outdated, fresh
}

// agreeOutside asks once for all of them, since each needs sudo and becomes
// this plugin's to update. A no leaves them, and so does having no one to ask.
func agreeOutside(ctx context.Context, e Env, names []string) ([]string, error) {
	if len(names) == 0 {
		return nil, nil
	}
	st, err := e.Svc.Layout.LoadState()
	if err != nil {
		return nil, err
	}
	list := make([]change, len(names))
	for i, n := range names {
		target, _ := e.Svc.Catalog[n].RecommendedFor(e.Svc.CurrentHost())
		list[i] = change{name: n, from: ownState(ctx, e, st, e.Svc.Catalog[n]).version, to: target}
	}
	printChanges(e, "These system packages were installed outside mb, are outdated and need sudo:", list)
	err = e.Confirm(ctx, "Update them too?")
	switch {
	case errors.Is(err, mbkit.ErrDeclined):
		return nil, nil
	case errors.Is(err, mbkit.ErrNoTerminal):
		for _, n := range names {
			e.log("warn", n+" was not updated; run: mb software update "+n)
		}
		return nil, nil
	}
	return names, err
}

// update runs the update of name, or of everything installed when it is "".
// done gets each software as it ends.
func update(ctx context.Context, e Env, name string, plan updatePlan, done func(string, installer.Result, error)) error {
	from, current, err := takeOver(ctx, e, name, func(r installer.Result) { done(name, r, nil) })
	if err != nil || current {
		return err
	}
	var agreed setup
	_, err = e.Svc.Update(ctx, name, e.Getenv("MB_FLAG_FORCE") == "1", installer.UpdateHooks{
		Before: func(n, version string) error {
			var asked bool
			if agreed, asked = plan.setups[n]; !asked {
				var err error
				if agreed, err = askSetup(ctx, e, n, version, "update", false); err != nil {
					return err
				}
			}
			return agreed.runBefore(ctx, e)
		},
		After:    func(string, string) error { return agreed.runAfter(ctx, e) },
		Leave:    plan.leave,
		Done:     done,
		TakeOver: from,
	})
	if err != nil || name == "" {
		return err
	}
	st, err := e.Svc.Layout.LoadState()
	if err != nil {
		return err
	}
	sw := e.Svc.Catalog[name]
	warnAbsent(e, name, absentNames(companionsOf(ctx, e, st, sw, versionHere(e, st, sw))))
	return nil
}

// takeOver finds the system package an update of name starts from, when this
// plugin did not install it. done says there is nothing to update, and then the
// package is only recorded. What it
// cannot tell, such as an unknown name, is left for the update to report.
func takeOver(ctx context.Context, e Env, name string, report func(installer.Result)) (from installer.SystemPackage, done bool, err error) {
	st, err := e.Svc.Layout.LoadState()
	if err != nil {
		return from, false, err
	}
	sw, listed := e.Svc.Catalog[name]
	if _, installed := st.Records[name]; installed || !listed {
		return from, false, nil
	}
	s := ownState(ctx, e, st, sw)
	pkg := s.systemPackage()
	switch {
	case s.by == "":
		return from, false, nil
	case s.loose(e, name):
		res, err := e.Svc.AdoptFiles(name, s.version)
		behind := s.status == statusOutsideOld || e.Svc.RevokedVersion(name, s.version) != ""
		if err != nil || behind || s.status == statusOutside && e.Getenv("MB_FLAG_FORCE") == "1" {
			return from, false, err // recorded, so the update goes on from it
		}
		report(res)
		return from, true, nil
	case pkg == "":
		return from, false, fmt.Errorf("%s was installed outside mb (%s); update it with the tool that installed it", name, s.outside)
	case s.version == "":
		return from, false, fmt.Errorf("%s: cannot read the version of the %s", name, s.outside)
	case e.Svc.RevokedVersion(name, s.version) != "":
		// Recorded first, so that the update knows it may go back a version.
		_, err := e.Svc.Adopt(name, installer.SystemPackage{Name: pkg, Version: s.version}, false)
		return from, false, err
	case s.status == statusOutsideNew, s.status == statusOutside && e.Getenv("MB_FLAG_FORCE") != "1":
		res, err := e.Svc.Adopt(name, installer.SystemPackage{Name: pkg, Version: s.version}, false)
		if err == nil {
			report(res)
		}
		return from, true, err
	}
	return installer.SystemPackage{Name: pkg, Version: s.version}, false, nil
}

type outcome int

const (
	current outcome = iota
	skipped
	reinstalled
	updated
	installed
	removed
	forgotten
	adopted
)

// tally reports work on several software: a line for what changed or needs
// attention and only a count of what was already up to date.
type tally struct {
	e      Env
	width  int
	failed int
	seen   map[string]outcome
	// lines says something is above the summary.
	lines bool
}

func newTally(e Env) *tally { return &tally{e: e, seen: map[string]outcome{}} }

// finish prints the count. The failures in errs were already shown.
func (t *tally) finish(errs []error) error {
	if t.lines {
		fmt.Fprintln(t.e.Out)
	}
	fmt.Fprintln(t.e.Out, t.summary())
	if err := errors.Join(errs...); err != nil {
		return Reported{err}
	}
	return nil
}

// add ignores a cancel, which ends the update and is no failure.
func (t *tally) add(_ string, r installer.Result, err error) {
	if err == nil || r.Changed {
		t.result(r)
	}
	if err != nil && !errors.Is(err, mbkit.ErrCanceled) && !errors.Is(err, context.Canceled) {
		t.fail(err)
	}
}

func (t *tally) fail(err error) {
	t.failed++
	t.lines = true
	t.e.log("error", err.Error())
}

func (t *tally) result(r installer.Result) {
	got := current
	switch {
	case r.Skipped:
		got = skipped
	case r.Adopted:
		got = adopted
	case r.Changed && r.From == "":
		got = installed
	case r.Changed && r.From == r.Version:
		got = reinstalled
	case r.Changed:
		got = updated
	}
	// The companion of a package from outside comes up twice.
	if before, again := t.seen[r.Name]; again && got <= before {
		return
	}
	t.seen[r.Name] = got

	if got == current && t.e.Getenv("MB_VERBOSE") != "1" {
		return
	}
	t.lines = true
	color, name := t.e.Color, r.Name+strings.Repeat(" ", max(0, t.width-len(r.Name)))
	switch {
	case !color || got == current:
		printResult(t.e, r)
	case got == skipped:
		fmt.Fprintf(t.e.Out, "%s %s  %s, %s\n", paint(true, ansiYellow, "-"), name, paint(true, ansiYellow, "skipped"), r.Reason)
	case got == adopted:
		fmt.Fprintf(t.e.Out, "%s%s  %s, %s\n", doneMark, paint(true, ansiBold, name), paint(true, ansiGreen, r.Version), r.Reason)
	case got == installed:
		fmt.Fprintf(t.e.Out, "%s%s  installed %s%s\n", doneMark, paint(true, ansiBold, name), paint(true, ansiGreen, r.Version), note(r.Reason))
	case got == reinstalled:
		fmt.Fprintf(t.e.Out, "%s%s  %s%s\n", doneMark, paint(true, ansiBold, name), paint(true, ansiGreen, r.Version), note(joinReason("reinstalled", r.Reason)))
	default:
		fmt.Fprintf(t.e.Out, "%s%s  %s -> %s%s\n", doneMark, paint(true, ansiBold, name), paint(true, ansiDim, r.From), paint(true, ansiGreen, r.Version), note(r.Reason))
	}
}

func (t *tally) removed(r installer.Result) {
	got, mark, text := removed, doneMark, "removed"
	if !r.Changed {
		got, mark, text = forgotten, paint(true, ansiYellow, "- "), "no longer managed by mb, "+r.Reason
	}
	t.seen[r.Name] = got
	t.lines = true
	if !t.e.Color {
		printRemoved(t.e, r)
		return
	}
	name := r.Name + strings.Repeat(" ", max(0, t.width-len(r.Name)))
	fmt.Fprintf(t.e.Out, "%s%s  %s\n", mark, paint(true, ansiBold, name), text)
}

func joinReason(first, second string) string {
	if second == "" {
		return first
	}
	return first + ", " + second
}

func (t *tally) summary() string {
	count := map[outcome]int{}
	for _, o := range t.seen {
		count[o]++
	}
	var parts []string
	for _, p := range []struct {
		n           int
		text, style string
	}{
		{count[installed], "installed", ansiGreen},
		{count[removed], "removed", ansiGreen},
		{count[updated], "updated", ansiGreen},
		{count[reinstalled], "reinstalled", ansiGreen},
		{count[adopted], "now managed by mb", ansiGreen},
		{t.failed, "failed", ansiRed},
		{count[skipped], "skipped", ansiYellow},
		{count[forgotten], "no longer managed by mb", ansiYellow},
		{count[current], "already up to date", ansiDim},
	} {
		if p.n > 0 {
			parts = append(parts, paint(t.e.Color, p.style, fmt.Sprintf("%d %s", p.n, p.text)))
		}
	}
	return strings.Join(parts, ", ")
}
