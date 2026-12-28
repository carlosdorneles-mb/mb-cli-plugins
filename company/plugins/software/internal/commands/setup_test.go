package commands

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"software/internal/catalog"
	"software/internal/mbkit"
	"software/internal/store"
)

func step(args ...string) []catalog.Step {
	return []catalog.Step{{Run: args, Description: "does " + args[1]}}
}

// withSetup gives tool a step in every moment and records what runs. A step
// whose argument is in fail returns an error.
func withSetup(t *testing.T, fail string) (*fixture, *[]string) {
	t.Helper()
	f := withHelper(t)
	tool, helper := f.svc.Catalog["tool"], f.svc.Catalog["helper"]
	tool.Setup = &catalog.Setup{
		BeforeInstall: step("helper", "before-install"), AfterInstall: step("tool", "after-install"),
		BeforeUpdate: step("tool", "before-update"), AfterUpdate: step("tool", "after-update"),
		BeforeRemove: step("tool", "before-remove"), AfterRemove: step("helper", "after-remove"),
	}
	helper.Setup = &catalog.Setup{AfterInstall: step("helper", "helper-ready")}
	f.svc.Catalog["tool"], f.svc.Catalog["helper"] = tool, helper
	if err := errors.Join(catalog.ValidateAll(f.svc.Catalog)...); err != nil {
		t.Fatal(err)
	}
	ran := &[]string{}
	f.runSetup = func(_ context.Context, program string, args []string) error {
		if filepath.Dir(program) != f.svc.Layout.Bin {
			t.Errorf("ran %s, not the link of the plugin", program)
		}
		*ran = append(*ran, args[0])
		if args[0] == fail {
			return errors.New("boom")
		}
		return nil
	}
	return f, ran
}

func TestSetup_RunsAroundEveryOperation(t *testing.T) {
	t.Parallel()
	f, ran := withSetup(t, "")
	ctx := context.Background()
	flags := map[string]string{"MB_FLAG_WITH_SETUP": "1", "MB_FLAG_WITH_COMPANIONS": "1", "MB_FLAG_YES": "1", "MB_YES": "1"}
	check := func(what string, err error, want ...string) {
		t.Helper()
		if err != nil || !reflect.DeepEqual(*ran, want) {
			t.Fatalf("%s: err = %v, ran %q, want %q", what, err, *ran, want)
		}
		*ran = nil
	}

	// The companion is ready before the software that counts on it starts.
	check("install", Install(ctx, f.withEnv(flags), []string{"tool"}), "helper-ready", "before-install", "after-install")
	check("same version", Install(ctx, f.withEnv(flags), []string{"tool"}))
	check("nothing to update", Update(ctx, f.withEnv(flags), []string{"tool"}))

	st, _ := f.svc.Layout.LoadState()
	rec := st.Records["tool"]
	rec.Version = "1.0"
	st.Records["tool"] = rec
	if err := f.svc.Layout.SaveState(st); err != nil {
		t.Fatal(err)
	}
	check("update", Update(ctx, f.withEnv(flags), []string{"tool"}), "before-update", "after-update")

	flags["MB_FLAG_VERSION"] = "1.0"
	check("install of another version", Install(ctx, f.withEnv(flags), []string{"tool"}), "before-update", "after-update")
	check("remove", Remove(ctx, f.withEnv(flags), []string{"tool"}), "before-remove", "after-remove")
	if left := f.records(t); len(left) != 0 {
		t.Errorf("left %v", left)
	}
}

func TestSetup_AFailureBeforeStopsAndAfterDoesNotUndo(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		fail, want    string
		remove        bool
		toolInstalled bool
	}{
		{fail: "helper-ready", want: "tool was not installed, because of its companion helper"},
		{fail: "before-install", want: "tool was not installed, because its setup failed: helper before-install"},
		{fail: "after-install", want: "tool was installed, but its setup failed: boom; to go on, run: tool after-install", toolInstalled: true},
		{fail: "before-remove", remove: true, want: "tool was not removed", toolInstalled: true},
		{fail: "after-remove", remove: true, want: "tool was removed, but its setup failed"},
	} {
		f, _ := withSetup(t, c.fail)
		e := f.withEnv(map[string]string{"MB_FLAG_WITH_SETUP": "1", "MB_FLAG_WITH_COMPANIONS": "1"})
		err := Install(context.Background(), e, []string{"tool"})
		if c.remove && err == nil {
			err = Remove(context.Background(), e, []string{"tool"})
		}
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err = %v, want %q", c.fail, err, c.want)
		}
		if _, ok := f.records(t)["tool"]; ok != c.toolInstalled {
			t.Errorf("%s: tool installed = %v", c.fail, ok)
		}
	}
}

func TestSetup_AsksOnceBeforeAnyChange(t *testing.T) {
	t.Parallel()
	never := false
	for _, c := range []struct {
		name       string
		answer     error
		flag       string
		ask        *bool
		asked, ran int
		installed  bool
	}{
		{name: "accepted", asked: 1, ran: 2, installed: true},
		{name: "declined", answer: mbkit.ErrDeclined, asked: 1, installed: true},
		{name: "canceled", answer: mbkit.ErrCanceled, asked: 1},
		{name: "no terminal", answer: mbkit.ErrNoTerminal, asked: 1, ran: 2, installed: true},
		{name: "yes", flag: "MB_FLAG_YES", ran: 2, installed: true},
		{name: "without", flag: "MB_FLAG_WITHOUT_SETUP", installed: true},
		{name: "ask: false", ask: &never, ran: 2, installed: true},
		{name: "ask: false, without", ask: &never, flag: "MB_FLAG_WITHOUT_SETUP", installed: true},
	} {
		f, ran := withSetup(t, "")
		if err := Install(context.Background(), f.withEnv(map[string]string{"MB_FLAG_YES": "1", "MB_FLAG_WITHOUT_SETUP": "1"}), []string{"helper"}); err != nil {
			t.Fatal(err)
		}
		tool := f.svc.Catalog["tool"]
		tool.Setup.Ask = c.ask
		asked := 0
		f.errb.Reset()
		e := f.withEnv(map[string]string{c.flag: "1"})
		e.ConfirmYes = func(context.Context, string) error {
			asked++
			if _, ok := f.records(t)["tool"]; ok || !strings.Contains(f.errb.String(), "after install: does after-install\n    tool after-install\n") {
				t.Errorf("%s: installed = %v, shown %q", c.name, ok, f.errb.String())
			}
			return c.answer
		}
		err := Install(context.Background(), e, []string{"tool"})
		_, installed := f.records(t)["tool"]
		if (err == nil) != c.installed || installed != c.installed || asked != c.asked || len(*ran) != c.ran {
			t.Errorf("%s: err = %v, installed = %v, asked %d, ran %q", c.name, err, installed, asked, *ran)
		}
	}
}

func TestSetup_AScriptIsNotShownInTheQuestion(t *testing.T) {
	t.Parallel()
	f, _ := withSetup(t, "")
	script := "set -e; " + strings.Repeat("echo long; ", 20)
	f.svc.Catalog["tool"].Setup.BeforeInstall = nil
	f.svc.Catalog["tool"].Setup.AfterInstall = []catalog.Step{{Run: []string{"sh", "-c", script}, Description: "Add the menu entry"}}
	e := f.withEnv(map[string]string{"MB_FLAG_WITH_COMPANIONS": "1"})
	f.svc.Catalog["helper"].Setup.AfterInstall = nil
	e.ConfirmYes = func(_ context.Context, prompt string) error {
		if prompt != "Run it?" {
			t.Errorf("prompt = %q", prompt)
		}
		return mbkit.ErrDeclined
	}
	if err := Install(context.Background(), e, []string{"tool"}); err != nil {
		t.Fatal(err)
	}
	want := "tool has a setup step:\n  after install: Add the menu entry\n    a script; to read it: mb software info tool\n"
	if got := f.errb.String(); !strings.Contains(got, want) || strings.Contains(got, "echo long") {
		t.Errorf("question = %q", got)
	}
	f.out.Reset()
	if err := Info(context.Background(), f.env(), []string{"tool"}); err != nil || !strings.Contains(f.out.String(), "echo long") {
		t.Errorf("info = %q, %v", f.out.String(), err)
	}
}

// Its data would go while the software stays.
func TestSetup_NeverRunsForAPkgTheRemoveRefuses(t *testing.T) {
	t.Parallel()
	tool := sw("tool", "cli", "system", "1", map[string]catalog.Version{"1": ver(plat)})
	tool.Setup = &catalog.Setup{BeforeRemove: step("tool", "wipe")}
	f := newFixture(t, map[string]catalog.Software{"tool": tool}, store.Record{Name: "tool", Version: "1", Scope: "system", Format: "pkg"})
	e := f.withEnv(map[string]string{"MB_FLAG_WITH_SETUP": "1"})
	e.RunSetup = func(context.Context, string, []string) error { t.Error("ran"); return nil }
	if err := Remove(context.Background(), e, []string{"tool"}); err == nil {
		t.Error("want an error")
	}
}

func TestSetup_UpdateAllAsksBeforeAnyDownload(t *testing.T) {
	t.Parallel()
	f, _ := withSetup(t, "")
	ctx := context.Background()
	if err := Install(ctx, f.withEnv(map[string]string{"MB_FLAG_YES": "1", "MB_FLAG_WITH_COMPANIONS": "1"}), []string{"tool"}); err != nil {
		t.Fatal(err)
	}
	st, _ := f.svc.Layout.LoadState()
	for name, rec := range st.Records {
		rec.Version = "1.0"
		st.Records[name] = rec
	}
	if err := f.svc.Layout.SaveState(st); err != nil {
		t.Fatal(err)
	}
	e, asked := f.env(), 0
	e.ConfirmYes = func(context.Context, string) error { asked++; return mbkit.ErrCanceled }
	if err := Update(ctx, e, nil); !errors.Is(err, mbkit.ErrCanceled) || asked != 1 {
		t.Errorf("err = %v, asked %d", err, asked)
	}
	for name, rec := range f.records(t) {
		if rec.Version != "1.0" {
			t.Errorf("%s moved to %s", name, rec.Version)
		}
	}
}
