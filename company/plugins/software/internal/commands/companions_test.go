package commands

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"software/internal/catalog"
	"software/internal/mbkit"
	"software/internal/store"
)

// withHelper adds helper, a companion of tool that installs for real.
func withHelper(t *testing.T) *fixture {
	t.Helper()
	f := served(t, "2.0", "1.0", "2.0")
	helper := f.svc.Catalog["tool"]
	helper.Name, helper.Versions = "helper", map[string]catalog.Version{}
	for n, v := range f.svc.Catalog["tool"].Versions {
		art := v.Artifacts[plat]
		art.Bin = []string{"helper"}
		v.Artifacts = map[catalog.Platform]catalog.Artifact{plat: art}
		helper.Versions[n] = v
	}
	tool := f.svc.Catalog["tool"]
	tool.Companions = []string{"helper"}
	f.svc.Catalog["tool"], f.svc.Catalog["helper"] = tool, helper
	return f
}

func (f *fixture) records(t *testing.T) map[string]store.Record {
	t.Helper()
	st, err := f.svc.Layout.LoadState()
	if err != nil {
		t.Fatal(err)
	}
	return st.Records
}

func TestInstall_OffersCompanions(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, flag   string
		answer       error
		asks, warns  bool
		tool, helper bool
	}{
		{name: "accepted", asks: true, tool: true, helper: true},
		{name: "declined", answer: mbkit.ErrDeclined, asks: true, tool: true},
		{name: "canceled", answer: mbkit.ErrCanceled, asks: true},
		{name: "no terminal", answer: mbkit.ErrNoTerminal, asks: true, warns: true, tool: true},
		{name: "yes", flag: "MB_FLAG_YES", warns: true, tool: true},
		{name: "with companions", flag: "MB_FLAG_WITH_COMPANIONS", tool: true, helper: true},
	} {
		f := withHelper(t)
		asked, warned := "", false
		f.svc.Log = func(level, _ string, _ ...string) { warned = warned || level == "warn" }
		e := f.withEnv(map[string]string{c.flag: "1"})
		e.Confirm = func(_ context.Context, q string) error { asked = q; return c.answer }
		if err := Install(context.Background(), e, []string{"tool"}); (err != nil) != (c.name == "canceled") {
			t.Errorf("%s: err = %v", c.name, err)
		}
		if c.asks != (asked == "tool works with helper. Install it too?") || warned != c.warns {
			t.Errorf("%s: asked = %q, warned = %v", c.name, asked, warned)
		}
		recs := f.records(t)
		if _, ok := recs["tool"]; ok != c.tool {
			t.Errorf("%s: tool installed = %v", c.name, ok)
		}
		if rec, ok := recs["helper"]; ok != c.helper || rec.Companion != c.helper {
			t.Errorf("%s: helper = %+v", c.name, rec)
		}
	}
}

func TestUpdate_TakesCompanionsAlong(t *testing.T) {
	t.Parallel()
	for _, pinned := range []bool{false, true} {
		f := withHelper(t)
		ctx := context.Background()
		for _, n := range []string{"tool", "helper"} {
			if err := Install(ctx, f.withEnv(map[string]string{"MB_FLAG_VERSION": "1.0", "MB_FLAG_YES": "1"}), []string{n}); err != nil {
				t.Fatal(err)
			}
		}
		st, _ := f.svc.Layout.LoadState()
		for n, r := range st.Records {
			r.Pinned, r.Companion = pinned, n == "helper"
			st.Records[n] = r
		}
		if err := f.svc.Layout.SaveState(st); err != nil {
			t.Fatal(err)
		}
		// --force is about tool alone, so it leaves a pinned companion.
		if err := Update(ctx, f.withEnv(map[string]string{"MB_FLAG_FORCE": "1"}), []string{"tool"}); err != nil {
			t.Fatal(err)
		}
		want := map[bool]string{false: "2.0", true: "1.0"}[pinned]
		recs := f.records(t)
		if recs["tool"].Version != "2.0" || recs["helper"].Version != want || !recs["helper"].Companion {
			t.Errorf("pinned %v: records = %+v", pinned, recs)
		}
	}
}

func TestRemove_OffersOnlyWhatCameAlong(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name       string
		env        map[string]string
		rec        store.Record
		needed     bool
		answer     error
		asks, kept bool
	}{
		{name: "accepted", rec: store.Record{Companion: true}, asks: true},
		{name: "declined", rec: store.Record{Companion: true}, answer: mbkit.ErrDeclined, asks: true, kept: true},
		{name: "yes keeps it", rec: store.Record{Companion: true}, env: map[string]string{"MB_YES": "1"}, kept: true},
		{name: "with companions", rec: store.Record{Companion: true}, env: map[string]string{"MB_YES": "1", "MB_FLAG_WITH_COMPANIONS": "1"}},
		{name: "asked for by name", env: map[string]string{"MB_FLAG_WITH_COMPANIONS": "1"}, kept: true},
		{name: "needed by another", rec: store.Record{Companion: true}, needed: true, kept: true},
		{name: "pkg", rec: store.Record{Companion: true, Scope: "system", Format: "pkg"}, kept: true},
	} {
		one := map[string]catalog.Version{"1": ver(plat)}
		cat := map[string]catalog.Software{"helper": sw("helper", "cli", "user", "1", one)}
		for _, n := range []string{"tool", "other"} {
			main := sw(n, "cli", "user", "1", one)
			main.Companions = []string{"helper"}
			cat[n] = main
		}
		c.rec.Name, c.rec.Version = "helper", "1"
		recs := []store.Record{{Name: "tool", Version: "1"}, c.rec}
		if c.needed {
			recs = append(recs, store.Record{Name: "other", Version: "1"})
		}
		f := newFixture(t, cat, recs...)
		e, asked := f.withEnv(c.env), false
		e.Confirm = func(context.Context, string) error { asked = true; return c.answer }
		if err := Remove(context.Background(), e, []string{"tool"}); err != nil {
			t.Errorf("%s: %v", c.name, err)
		}
		left := f.records(t)
		_, kept := left["helper"]
		if _, tool := left["tool"]; tool || kept != c.kept || asked != c.asks {
			t.Errorf("%s: tool = %v, helper kept = %v, asked = %v", c.name, tool, kept, asked)
		}
	}
}

func TestRemove_CancelingTheCompanionQuestionRemovesNothing(t *testing.T) {
	t.Parallel()
	f := withHelper(t)
	ctx := context.Background()
	if err := Install(ctx, f.withEnv(map[string]string{"MB_FLAG_WITH_COMPANIONS": "1"}), []string{"tool"}); err != nil {
		t.Fatal(err)
	}
	e := f.env()
	e.Confirm = func(context.Context, string) error { return mbkit.ErrCanceled }
	if err := Remove(ctx, e, []string{"tool"}); !errors.Is(err, mbkit.ErrCanceled) || len(f.records(t)) != 2 {
		t.Errorf("err = %v, records = %v", err, f.records(t))
	}
}

func TestInfoAndList_ShowCompanions(t *testing.T) {
	t.Parallel()
	f := withHelper(t)
	ctx := context.Background()
	if err := Install(ctx, f.withEnv(map[string]string{"MB_FLAG_YES": "1"}), []string{"tool"}); err != nil {
		t.Fatal(err)
	}
	show := func(run func(context.Context, Env, []string) error, args ...string) string {
		f.out.Reset()
		if err := run(ctx, f.env(), args); err != nil {
			t.Fatal(err)
		}
		return f.out.String()
	}
	info := show(Info, "tool")
	for _, want := range []string{"ok, missing helper", "Companions:   helper 2.0 (not installed)", "mb software install helper"} {
		if !strings.Contains(info, want) {
			t.Errorf("info misses %q:\n%s", want, info)
		}
	}
	if got := show(Info, "helper"); !strings.Contains(got, "Companion of: tool") {
		t.Errorf("info helper:\n%s", got)
	}
	if got := show(List); !strings.Contains(got, "ok, missing helper") {
		t.Errorf("list:\n%s", got)
	}
}

// On remove, what counts is what the installed version declares.
func TestRemove_CompanionsOfTheInstalledVersion(t *testing.T) {
	t.Parallel()
	for version, asks := range map[string]bool{"1": true, "2": false} {
		two := ver(plat)
		two.Companions = []string{}
		tool := sw("tool", "cli", "user", "2", map[string]catalog.Version{"1": ver(plat), "2": two})
		tool.Companions = []string{"helper"}
		f := newFixture(t, map[string]catalog.Software{
			"tool": tool, "helper": sw("helper", "cli", "user", "1", map[string]catalog.Version{"1": ver(plat)}),
		}, store.Record{Name: "tool", Version: version}, store.Record{Name: "helper", Version: "1", Companion: true})
		e, asked := f.env(), false
		e.Confirm = func(context.Context, string) error { asked = true; return mbkit.ErrDeclined }
		if err := Remove(context.Background(), e, []string{"tool"}); err != nil || asked != asks {
			t.Errorf("version %s: asked = %v, err = %v", version, asked, err)
		}
	}
}

func TestHidden_ShowsUpOnceInstalled(t *testing.T) {
	t.Parallel()
	secret := sw("secret", "cli", "user", "1", map[string]catalog.Version{"1": ver(plat)})
	secret.Hidden = true
	cat := map[string]catalog.Software{"secret": secret}

	f := newFixture(t, cat)
	if out, err := listWith(t, f); err != nil || strings.Contains(out, "secret") {
		t.Errorf("list = %q, %v", out, err)
	}
	if out, err := listWith(t, f, "MB_FLAG_ALL=1"); err != nil || !strings.Contains(out, "not installed, hidden") {
		t.Errorf("list --all = %q, %v", out, err)
	}
	if got := slices.Concat(Complete(f.env(), "info", "software"), offered(context.Background(), f.env(), store.State{}, true)); len(got) != 0 {
		t.Errorf("offered %v", got)
	}
	f.out.Reset()
	if err := Info(context.Background(), f.env(), []string{"secret"}); err != nil || f.out.Len() == 0 {
		t.Errorf("info by name: %v", err)
	}

	f = newFixture(t, cat, store.Record{Name: "secret", Version: "1"})
	if out, err := listWith(t, f); err != nil || !strings.Contains(out, "secret") {
		t.Errorf("installed: list = %q, %v", out, err)
	}
	if got := Complete(f.env(), "info", "software"); !reflect.DeepEqual(got, []string{"secret"}) {
		t.Errorf("installed: complete = %v", got)
	}
}
