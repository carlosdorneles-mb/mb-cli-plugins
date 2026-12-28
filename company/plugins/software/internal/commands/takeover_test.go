package commands

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"software/internal/catalog"
	"software/internal/installer"
	"software/internal/mbkit"
	"software/internal/store"
)

// withSystem has the update_only tool, as a system package whose installed
// version is have, "" for none.
func withSystem(t *testing.T, have string) *fixture {
	t.Helper()
	v := catalog.Version{Source: "url", Artifacts: map[catalog.Platform]catalog.Artifact{plat: {URL: "https://example.com/tool_2_amd64.deb", Format: "deb", SHA256: strings.Repeat("0", 64)}}}
	tool := sw("tool", "app", "system", "2", map[string]catalog.Version{"2": v})
	tool.UpdateOnly = true
	f := newFixture(t, map[string]catalog.Software{"tool": tool})
	if have != "" {
		f.runner.out = "installed " + have
	}
	return f
}

func TestTakeOver_OnlyAnOlderSystemPackage(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, have, force, pkg, out, err string
		user                             bool
	}{
		{name: "older", have: "1-1", pkg: "tool"},
		{name: "same", have: "2-1", out: "tool is already at 2-1 (now managed by mb)\n"},
		{name: "same, forced", have: "2-1", force: "1", pkg: "tool"},
		{name: "newer, forced", have: "3", force: "1", out: "tool is already at 3 (now managed by mb)\n"},
		{name: "absent"},
		{name: "not a package", user: true, err: "tool was installed outside mb (/bin/sh); update it with the tool that installed it"},
	} {
		f := withSystem(t, c.have)
		if c.user {
			f.svc.Catalog = map[string]catalog.Software{"tool": sw("tool", "cli", "user", "2", map[string]catalog.Version{"2": ver(plat)})}
			// It needs a path that exists.
			f.svc.LookPath = func(string) (string, error) { return "/bin/sh", nil }
		}
		from, done, err := takeOver(context.Background(), f.withEnv(map[string]string{"MB_FLAG_FORCE": c.force}), "tool", func(r installer.Result) { printResult(f.env(), r) })
		got := ""
		if err != nil {
			got = err.Error()
		}
		if from.Name != c.pkg || done != (c.out != "") || f.out.String() != c.out || got != c.err {
			t.Errorf("%s: from = %+v, done = %v, out = %q, err = %q", c.name, from, done, f.out.String(), got)
		}
		// One that needs no update is recorded, as a package that was there.
		if rec, ok := f.records(t)["tool"]; ok != done || done && (rec.Version != "2" || rec.Package != "tool" || rec.Scope != "system" || !rec.Preexisting) {
			t.Errorf("%s: record = %+v", c.name, rec)
		}
	}
}

func TestUpdateOnly_NeverInstalls(t *testing.T) {
	t.Parallel()
	f := withSystem(t, "1")
	err := Install(context.Background(), f.withEnv(map[string]string{"MB_FLAG_YES": "1"}), []string{"tool"})
	if err == nil || !strings.HasSuffix(err.Error(), "run: mb software update tool") {
		t.Errorf("err = %v", err)
	}
	if got := Complete(f.env(), "install", "software"); len(got) != 0 {
		t.Errorf("install completes %v", got)
	}
	if got := Complete(f.env(), "update", "software"); !slices.Equal(got, []string{"tool"}) {
		t.Errorf("update completes %v", got)
	}
}

func TestUpdateOnly_ShowsUpOnlyWhereItIs(t *testing.T) {
	t.Parallel()
	for have, shown := range map[string]bool{"": false, "1": true} {
		f := withSystem(t, have)
		out, err := listWith(t, f)
		if err != nil || strings.Contains(out, "tool") != shown {
			t.Errorf("have %q: list = %q, %v", have, out, err)
		}
		if got := offered(context.Background(), f.env(), store.State{}, true); (len(got) == 1) != shown {
			t.Errorf("have %q: info offers %v", have, got)
		}
		if got := offered(context.Background(), f.env(), store.State{}, false); len(got) != 0 {
			t.Errorf("have %q: install offers %v", have, got)
		}
		if out, _ := listWith(t, f, "MB_FLAG_ALL=1"); !shown && !strings.Contains(out, "not installed, update only") {
			t.Errorf("list --all = %q", out)
		}
		f.out.Reset()
		if err := Info(context.Background(), f.env(), []string{"tool"}); err != nil || strings.Contains(f.out.String(), "mb software update tool") != shown {
			t.Errorf("have %q: info = %q, %v", have, f.out.String(), err)
		}
	}
}

func TestUpdateAll_AsksAboutOutdatedPackagesFromOutside(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, have string
		answer     error
		asked      bool
		tried      bool
		warned     bool
		canceled   bool
		out        string
	}{
		// Without sudo here, trying shows up as the refusal of the install.
		{name: "yes", have: "1", asked: true, tried: true, out: "\n1 failed\n"},
		{name: "no", have: "1", answer: mbkit.ErrDeclined, asked: true},
		{name: "escape", have: "1", answer: mbkit.ErrCanceled, asked: true, canceled: true},
		{name: "no terminal", have: "1", answer: mbkit.ErrNoTerminal, asked: true, warned: true},
		{name: "up to date", have: "2", out: "tool is already at 2 (now managed by mb)\n\n1 now managed by mb\n"},
		{name: "absent", out: "No software installed.\n"},
	} {
		f := withSystem(t, c.have)
		f.svc.CanSudo = nil
		var warning string
		f.svc.Log = func(level, msg string, _ ...string) {
			if level == "warn" {
				warning = msg
			}
		}
		e, asked := f.env(), false
		e.Confirm = func(context.Context, string) error { asked = true; return c.answer }
		err := Update(context.Background(), e, nil)
		if asked != c.asked || errors.Is(err, installer.ErrNeedsAdmin) != c.tried || errors.Is(err, mbkit.ErrCanceled) != c.canceled ||
			!c.tried && !c.canceled && err != nil || f.out.String() != c.out {
			t.Errorf("%s: asked = %v, err = %v, out = %q", c.name, asked, err, f.out.String())
		}
		if (warning == "tool was not updated; run: mb software update tool") != c.warned {
			t.Errorf("%s: warning = %q", c.name, warning)
		}
		if asked && !strings.Contains(f.errb.String(), "  tool  1 -> 2\n") {
			t.Errorf("%s: shown = %q", c.name, f.errb.String())
		}
	}
}

func TestList_ShowsPackagesFromOutside(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ name, have, status string }{
		{"older", "1:1-1", "outdated, installed outside mb"},
		{"same", "2-1", "installed outside mb"},
		{"newer", "3-1", "newer, installed outside mb"},
	} {
		if got := statusOf(t, withSystem(t, c.have), "tool"); got != c.status {
			t.Errorf("%s: status = %q, want %q", c.name, got, c.status)
		}
	}
}

func TestList_RecordedPackages(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ name, have, recorded, installed, status string }{
		{"older", "1:1-1", "1-1", "1-1", "update available, needs sudo"},
		{"same", "2-1", "2", "2", "ok"},
		{"newer", "3-1", "2", "3-1", "ok"},
		{"revoked", "4-1", "4", "4", "downgrade available, needs sudo, revoked"},
	} {
		f := withSystem(t, c.have)
		bad := f.svc.Catalog["tool"].Versions["2"]
		bad.Revoked = true
		f.svc.Catalog["tool"].Versions["4"] = bad
		rec := store.Record{Name: "tool", Version: c.recorded, Scope: "system", Source: "url", Package: "tool", Format: "deb", Preexisting: true}
		if err := f.svc.Layout.SaveState(store.State{Records: map[string]store.Record{"tool": rec}}); err != nil {
			t.Fatal(err)
		}
		if got := statusOf(t, f, "tool"); got != c.status {
			t.Errorf("%s: status = %q", c.name, got)
		}
		if row := rowsByName(f.out.String())["tool"]; row[3] != c.installed {
			t.Errorf("%s: row = %v", c.name, row)
		}
	}
}

// A list used to record an outdated package, and the next update then took it with sudo without asking.
func TestUpdateAll_StillAsksAfterAList(t *testing.T) {
	t.Parallel()
	f := withSystem(t, "1")
	if _, err := listWith(t, f); err != nil {
		t.Fatal(err)
	}
	e, asked := f.env(), false
	e.Confirm = func(context.Context, string) error { asked = true; return mbkit.ErrDeclined }
	if err := Update(context.Background(), e, nil); err != nil || !asked || len(f.records(t)) != 0 {
		t.Errorf("err = %v, asked = %v, records = %v", err, asked, f.records(t))
	}
}

func TestRemove_AReleasedPackageIsRecordedAgainOnlyByName(t *testing.T) {
	t.Parallel()
	f := withSystem(t, "2")
	ctx, e := context.Background(), f.env()
	if err := Update(ctx, e, nil); err != nil || len(f.records(t)) != 1 {
		t.Fatalf("update: %v, records = %v", err, f.records(t))
	}
	if err := Remove(ctx, e, []string{"tool"}); err != nil {
		t.Fatal(err)
	}
	for name, run := range map[string]func() error{
		"list":   func() error { return List(ctx, e, nil) },
		"update": func() error { return Update(ctx, e, nil) },
	} {
		if err := run(); err != nil || len(f.records(t)) != 0 {
			t.Errorf("%s: err = %v, records = %v", name, err, f.records(t))
		}
	}
	if err := Update(ctx, e, []string{"tool"}); err != nil || len(f.records(t)) != 1 {
		t.Errorf("by name: err = %v, records = %v", err, f.records(t))
	}
}

func TestUpdateAll_AsksAboutARevokedPackage(t *testing.T) {
	t.Parallel()
	f := withSystem(t, "3-1")
	bad := f.svc.Catalog["tool"].Versions["2"]
	bad.Revoked = true
	f.svc.Catalog["tool"].Versions["3"] = bad
	e, asked := f.env(), false
	e.Confirm = func(context.Context, string) error { asked = true; return mbkit.ErrDeclined }
	if err := Update(context.Background(), e, nil); err != nil || !asked || len(f.records(t)) != 0 {
		t.Errorf("err = %v, asked = %v, records = %v", err, asked, f.records(t))
	}
}
