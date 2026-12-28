package installer

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"software/internal/catalog"
	"software/internal/store"
	"software/internal/verify"
)

const brewFormula = "tool-formula"

// addBrew adds a brew version for a fresh machine: like the real one, brew
// list --versions exits 1 without a word until brew install has run, then
// prints listed. The error comes from the real Runner, so its form is right.
func (f *fixture) addBrew(version, listed string) {
	var installed atomic.Bool
	_, absent := verify.ExecRunner{}.Run(context.Background(), verify.Cmd{Name: "false"})
	f.addBrewHook(version, func(c verify.Cmd) (string, bool, error) {
		switch c.Args[0] {
		case "install":
			installed.Store(true)
		case "list":
			if installed.Load() {
				return listed, true, nil
			}
			return "", true, absent
		}
		return "", true, nil
	})
}

func TestInstall_SwitchBetweenBrewAndDownload_Refused(t *testing.T) {
	t.Parallel()
	for _, fromBrew := range []bool{true, false} {
		f := newFixture(t)
		add := func(brew bool, version string) {
			f.sw.Recommended = version
			if brew {
				f.addBrewPre(version, brewFormula+" "+version+"\n")
			} else {
				f.addVersion(version, true)
			}
		}
		add(fromBrew, "1.0.0")
		f.mustInstall(Request{Name: "tool"})
		before, _ := f.record()
		add(!fromBrew, "2.0.0")

		if _, err := f.install(Request{Name: "tool"}); err == nil || !strings.Contains(err.Error(), "mb software remove tool") {
			t.Fatalf("fromBrew %v: err = %v, want the hint to remove first", fromBrew, err)
		}
		if rec, _ := f.record(); rec.Version != "1.0.0" || rec.Source != before.Source {
			t.Fatalf("fromBrew %v: record changed to %+v", fromBrew, rec)
		}
		if _, err := f.remove("tool"); err != nil {
			t.Fatal(err)
		}
		f.mustInstall(Request{Name: "tool"})
	}
}

func TestSilentExit1_OnlyWithoutMessage(t *testing.T) {
	t.Parallel()
	run := func(script string) error {
		_, err := verify.ExecRunner{}.Run(context.Background(), verify.Cmd{Name: "sh", Args: []string{"-c", script}})
		return err
	}
	for script, want := range map[string]bool{"exit 1": true, "echo broken >&2; exit 1": false, "exit 2": false} {
		if got := silentExit1(run(script)); got != want {
			t.Errorf("%q = %v, want %v", script, got, want)
		}
	}
}

// addBrewPre adds a brew version whose formula is already installed: brew
// list --versions prints listed from the start.
func (f *fixture) addBrewPre(version, listed string) {
	f.addBrewHook(version, func(c verify.Cmd) (string, bool, error) {
		if c.Args[0] == "list" {
			return listed, true, nil
		}
		return "", true, nil
	})
}

func (f *fixture) addBrewHook(version string, brew func(verify.Cmd) (string, bool, error)) {
	f.sw.Versions[version] = catalog.Version{Source: "brew", Formula: brewFormula}
	f.svc.Catalog["tool"] = f.sw
	f.svc.LookPath = func(string) (string, error) { return "/opt/homebrew/bin/brew", nil }
	f.runner.hook = func(c verify.Cmd) (string, bool, error) {
		if c.Name != "brew" {
			return "", false, nil
		}
		return brew(c)
	}
}

// brewCalls returns the brew subcommands run so far, in order.
func (f *fixture) brewCalls() []string {
	f.runner.mu.Lock()
	defer f.runner.mu.Unlock()
	var out []string
	for _, c := range f.runner.calls {
		out = append(out, c.Args[0])
	}
	return out
}

func (f *fixture) brewArgs() [][]string {
	var out [][]string
	for _, c := range f.runner.calls {
		out = append(out, append([]string{c.Name}, c.Args...))
	}
	return out
}

func TestInstallBrew_NoBrew_Refused(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.addBrew("1.0.0", "")
	f.svc.LookPath = func(string) (string, error) { return "", errors.New("not found") }

	_, err := f.install(Request{Name: "tool"})
	if err == nil || err.Error() != "Homebrew is not installed" {
		t.Fatalf("err = %v", err)
	}
	if len(f.runner.calls) != 0 {
		t.Fatalf("ran %v", f.runner.calls)
	}
	f.assertNothingInstalled()
}

func TestInstallBrew_VerifiesWithListVersions(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.addBrew("1.0.0", brewFormula+" 1.0.0\n")

	res := f.mustInstall(Request{Name: "tool"})
	if !res.Changed {
		t.Fatalf("result = %+v", res)
	}
	want := [][]string{{"brew", "list", "--versions", brewFormula}, {"brew", "install", brewFormula}, {"brew", "list", "--versions", brewFormula}}
	if got := f.brewArgs(); !slices.EqualFunc(got, want, slices.Equal[[]string]) {
		t.Fatalf("calls = %v, want %v", got, want)
	}
	for _, c := range f.runner.calls {
		for _, e := range []string{"HOMEBREW_NO_AUTO_UPDATE=1", "HOMEBREW_NO_ANALYTICS=1"} {
			if !slices.Contains(c.Env, e) {
				t.Errorf("%v lacks %s", c.Args, e)
			}
		}
	}
	rec, ok := f.record()
	if !ok || rec.Source != "brew" || rec.Version != "1.0.0" || len(rec.Links) != 0 || rec.Scope != "user" {
		t.Fatalf("record = %+v", rec)
	}
	if got := f.optEntries(); len(got) != 0 {
		t.Fatalf("opt entries = %v", got)
	}
}

func TestInstallBrew_VerifyMismatch_UninstallsAndErrors(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.addBrew("1.0.0", brewFormula+" 2.0.0\n")

	_, err := f.install(Request{Name: "tool"})
	if err == nil || !strings.Contains(err.Error(), "version mismatch") {
		t.Fatalf("err = %v", err)
	}
	last := f.runner.last()
	if last.Name != "brew" || !slices.Equal(last.Args, []string{"uninstall", brewFormula}) {
		t.Fatalf("last call = %v", last)
	}
	f.assertNothingInstalled()
}

func TestInstallBrew_InstallFails_NothingRecorded(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.addBrew("1.0.0", "")
	f.runner.hook = func(c verify.Cmd) (string, bool, error) {
		if c.Args[0] == "list" {
			return "", true, errors.New("brew: exit status 1: Error: No such keg: x")
		}
		return "", true, errors.New("brew: exit status 1")
	}

	if _, err := f.install(Request{Name: "tool"}); err == nil || !strings.Contains(err.Error(), "brew install") {
		t.Fatalf("err = %v", err)
	}
	f.assertNothingInstalled()
}

func TestInstallBrew_SameVersion_NoOpWhenStillInstalled(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.addBrew("1.0.0", brewFormula+" 1.0.0\n")
	f.mustInstall(Request{Name: "tool"})
	n := len(f.runner.calls)

	res := f.mustInstall(Request{Name: "tool"})
	if res.Changed {
		t.Fatalf("result = %+v", res)
	}
	for _, c := range f.runner.calls[n:] {
		if c.Args[0] == "install" {
			t.Fatalf("reinstalled: %v", c)
		}
	}
}

func TestInstallBrew_UnsafeFormula_RefusedBeforeRunning(t *testing.T) {
	t.Parallel()
	for _, formula := range []string{"-x", "a b", "A", "../x", "a;b", ""} {
		t.Run(formula, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			f.addBrew("1.0.0", "")
			f.sw.Versions["1.0.0"] = catalog.Version{Source: "brew", Formula: formula}
			f.svc.Catalog["tool"] = f.sw

			if _, err := f.install(Request{Name: "tool"}); err == nil || !strings.Contains(err.Error(), "invalid brew formula") {
				t.Fatalf("err = %v", err)
			}
			if len(f.runner.calls) != 0 {
				t.Fatalf("ran %v", f.runner.calls)
			}
		})
	}
}

func TestInstallBrew_VersionedFormula_Accepted(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.addBrew("1.0.0", "node@20 1.0.0\n")
	f.sw.Versions["1.0.0"] = catalog.Version{Source: "brew", Formula: "node@20"}
	f.svc.Catalog["tool"] = f.sw

	f.mustInstall(Request{Name: "tool"})
}

func TestInstallBrew_Revoked_RefusedBeforeBrew(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.addBrew("1.0.0", "")
	f.sw.Versions["1.0.0"] = catalog.Version{Source: "brew", Formula: brewFormula, Revoked: true}
	f.svc.Catalog["tool"] = f.sw

	if _, err := f.install(Request{Name: "tool", Version: "1.0.0"}); err == nil || !strings.Contains(err.Error(), "revoked") {
		t.Fatalf("err = %v", err)
	}
	if len(f.runner.calls) != 0 {
		t.Fatalf("ran %v", f.runner.calls)
	}
}

func TestInstallBrew_PreexistingOtherVersion_RefusedUntouched(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.addBrewPre("2.0.0", brewFormula+" 1.5.0\n")

	_, err := f.install(Request{Name: "tool", Version: "2.0.0"})
	if err == nil || !strings.Contains(err.Error(), brewFormula+" is already installed at 1.5.0; run brew upgrade or brew uninstall it first") {
		t.Fatalf("err = %v", err)
	}
	for _, c := range f.brewCalls() {
		if c == "install" || c == "uninstall" {
			t.Fatalf("brew %s ran: %v", c, f.brewCalls())
		}
	}
	f.assertNothingInstalled()
}

func TestInstallBrew_PreexistingSameVersion_RecordsWithoutInstalling(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.addBrewPre("1.0.0", brewFormula+" 1.0.0\n")

	res := f.mustInstall(Request{Name: "tool"})
	if !res.Changed {
		t.Fatalf("result = %+v", res)
	}
	for _, c := range f.brewCalls() {
		if c == "install" || c == "uninstall" {
			t.Fatalf("brew %s ran: %v", c, f.brewCalls())
		}
	}
	if rec, ok := f.record(); !ok || rec.Source != "brew" || rec.Version != "1.0.0" {
		t.Fatalf("record = %+v, %v", rec, ok)
	}
}

func TestInstallBrew_UninstallRunsWithBrewEnv(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.addBrew("1.0.0", brewFormula+" 2.0.0\n")

	if _, err := f.install(Request{Name: "tool"}); err == nil {
		t.Fatal("want mismatch error")
	}
	last := f.runner.last()
	if last.Args[0] != "uninstall" {
		t.Fatalf("last call = %v", last)
	}
	for _, e := range []string{"HOMEBREW_NO_AUTO_UPDATE=1", "HOMEBREW_NO_ANALYTICS=1"} {
		if !slices.Contains(last.Env, e) {
			t.Errorf("uninstall lacks %s: %v", e, last.Env)
		}
	}
}

func TestInstallBrew_HoldsTheLock(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.addBrew("1.0.0", brewFormula+" 1.0.0\n")
	unlock, err := f.layout.Lock()
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()

	if _, err := f.install(Request{Name: "tool"}); !errors.Is(err, store.ErrLocked) {
		t.Fatalf("err = %v, want ErrLocked", err)
	}
	if len(f.runner.calls) != 0 {
		t.Fatalf("ran %v", f.brewCalls())
	}
}

func TestInstallBrew_CancelAfterInstall_UninstallsFreshFormula(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.addBrew("1.0.0", brewFormula+" 1.0.0\n")
	ctx, cancel := context.WithCancel(context.Background())
	inner := f.runner.hook
	f.runner.hook = func(c verify.Cmd) (string, bool, error) {
		if c.Name == "brew" && c.Args[0] == "install" {
			cancel()
		}
		return inner(c)
	}

	_, err := f.svc.Install(ctx, Request{Name: "tool"})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if got := f.brewCalls(); got[len(got)-1] != "uninstall" {
		t.Fatalf("calls = %v, want uninstall last", got)
	}
	f.assertNothingInstalled()
}

func TestInstallBrew_SaveStateFails_UninstallsFreshFormula(t *testing.T) {
	t.Parallel()
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	f := newFixture(t)
	f.addBrew("1.0.0", brewFormula+" 1.0.0\n")
	inner := f.runner.hook
	f.runner.hook = func(c verify.Cmd) (string, bool, error) {
		if c.Name == "brew" && c.Args[0] == "install" {
			// The lock file is already open; only the state write needs the folder.
			if err := os.Chmod(f.layout.Data, 0o500); err != nil {
				t.Error(err)
			}
			t.Cleanup(func() { _ = os.Chmod(f.layout.Data, 0o755) })
		}
		return inner(c)
	}

	_, err := f.install(Request{Name: "tool"})
	if err == nil || !strings.Contains(err.Error(), "save state") {
		t.Fatalf("err = %v", err)
	}
	if got := f.brewCalls(); got[len(got)-1] != "uninstall" {
		t.Fatalf("calls = %v, want uninstall last", got)
	}
}

func (f *fixture) assertNoUninstall() {
	f.t.Helper()
	for _, c := range f.brewCalls() {
		if c == "uninstall" {
			f.t.Fatalf("uninstalled a formula this run did not install: %v", f.brewCalls())
		}
	}
}

// nthBrewCall runs fn on the nth brew call (1-based) and then defers to inner.
func (f *fixture) nthBrewCall(n int, fn func()) {
	inner := f.runner.hook
	var calls atomic.Int32
	f.runner.hook = func(c verify.Cmd) (string, bool, error) {
		if c.Name == "brew" && int(calls.Add(1)) == n {
			fn()
		}
		return inner(c)
	}
}

func TestInstallBrew_PreexistingCancelAfterProbe_NotUninstalled(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.addBrewPre("1.0.0", brewFormula+" 1.0.0\n")
	ctx, cancel := context.WithCancel(context.Background())
	// Call 1 is the probe; call 2 is the verify list that follows it.
	f.nthBrewCall(2, cancel)

	_, err := f.svc.Install(ctx, Request{Name: "tool"})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if got := f.brewCalls(); len(got) != 2 {
		t.Fatalf("calls = %v, want probe and verify only", got)
	}
	f.assertNoUninstall()
	f.assertNothingInstalled()
}

func TestInstallBrew_PreexistingSaveStateFails_NotUninstalled(t *testing.T) {
	t.Parallel()
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	f := newFixture(t)
	f.addBrewPre("1.0.0", brewFormula+" 1.0.0\n")
	f.nthBrewCall(2, func() {
		if err := os.Chmod(f.layout.Data, 0o500); err != nil {
			t.Error(err)
		}
		t.Cleanup(func() { _ = os.Chmod(f.layout.Data, 0o755) })
	})

	_, err := f.install(Request{Name: "tool"})
	if err == nil || !strings.Contains(err.Error(), "save state") {
		t.Fatalf("err = %v", err)
	}
	f.assertNoUninstall()
}

func TestInstallBrew_PreexistingVerifyFails_NotUninstalled(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	var lists atomic.Int32
	f.addBrewHook("1.0.0", func(c verify.Cmd) (string, bool, error) {
		if c.Args[0] != "list" {
			return "", true, nil
		}
		if lists.Add(1) == 1 {
			return brewFormula + " 1.0.0\n", true, nil // the probe sees the wanted version
		}
		return brewFormula + " 9.9.9\n", true, nil // the verify does not
	})

	_, err := f.install(Request{Name: "tool"})
	if err == nil || !strings.Contains(err.Error(), "version mismatch") {
		t.Fatalf("err = %v", err)
	}
	f.assertNoUninstall()
	f.assertNothingInstalled()
}

func TestInstallBrew_UnknownProbeFailure_AbortsBeforeInstall(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.addBrewHook("1.0.0", func(c verify.Cmd) (string, bool, error) {
		return "", true, errors.New("brew: exit status 1: Error: cannot connect to the Homebrew daemon")
	})

	_, err := f.install(Request{Name: "tool"})
	if err == nil || !strings.Contains(err.Error(), "cannot check whether "+brewFormula+" is already installed") {
		t.Fatalf("err = %v", err)
	}
	if got := f.brewCalls(); len(got) != 1 || got[0] != "list" {
		t.Fatalf("calls = %v, want only the probe", got)
	}
	f.assertNothingInstalled()
}

func TestInstallBrew_NoSuchKegProbeFailure_IsAbsentAndInstalls(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	var installed atomic.Bool
	f.addBrewHook("1.0.0", func(c verify.Cmd) (string, bool, error) {
		switch {
		case c.Args[0] == "install":
			installed.Store(true)
		case c.Args[0] == "list" && !installed.Load():
			return "", true, errors.New("brew: exit status 1: Error: No such keg: /opt/homebrew/Cellar/" + brewFormula)
		case c.Args[0] == "list":
			return brewFormula + " 1.0.0\n", true, nil
		}
		return "", true, nil
	})

	f.mustInstall(Request{Name: "tool"})
	if rec, ok := f.record(); !ok || rec.Source != "brew" {
		t.Fatalf("record = %+v, %v", rec, ok)
	}
}
