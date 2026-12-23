package commands

import (
	"context"
	"errors"
	"strings"
	"testing"

	"software/internal/catalog"
	"software/internal/installer"
	"software/internal/mbkit"
	"software/internal/store"
)

// withSudo has tool, a user install behind the catalog, and pkg, a system
// package behind it too. granted is the answer of sudo, and passwords counts
// how often it was asked for.
func withSudo(t *testing.T, granted bool) (f *fixture, passwords *int) {
	t.Helper()
	f = served(t, "2.0", "1.0", "2.0")
	v := catalog.Version{Source: "url", Artifacts: map[catalog.Platform]catalog.Artifact{
		plat: {URL: "https://example.com/pkg_2_amd64.deb", Format: "deb", SHA256: strings.Repeat("0", 64)},
	}}
	f.svc.Catalog["pkg"] = sw("pkg", "app", "system", "2", map[string]catalog.Version{"2": v})
	if err := Install(context.Background(), f.withEnv(map[string]string{"MB_FLAG_VERSION": "1.0"}), []string{"tool"}); err != nil {
		t.Fatal(err)
	}
	f.takeOut()
	st, err := f.svc.Layout.LoadState()
	if err != nil {
		t.Fatal(err)
	}
	tool := st.Records["tool"]
	tool.Pinned = false
	st.Records["tool"] = tool
	st.Records["pkg"] = store.Record{Name: "pkg", Version: "1", Scope: "system", Source: "url", Package: "pkg", Format: "deb"}
	if err := f.svc.Layout.SaveState(st); err != nil {
		t.Fatal(err)
	}
	f.runner.out = "installed 1"
	passwords = new(int)
	f.svc.CanSudo = func(context.Context) bool { *passwords++; return granted }
	return f, passwords
}

func TestUpdateAll_SettlesSudoFirst(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name      string
		answer    error
		granted   bool
		passwords int
		tool, out string
		admin     bool
	}{
		{name: "no skips only those", answer: mbkit.ErrDeclined, tool: "2.0", out: "skipped pkg (needs sudo)\nupdated tool 1.0 -> 2.0\n\n1 updated, 1 skipped\n"},
		{name: "escape changes nothing", answer: mbkit.ErrCanceled, tool: "1.0"},
		{name: "a refused password is asked for once", passwords: 1, tool: "2.0", out: "updated tool 1.0 -> 2.0\n\n1 updated, 1 failed\n", admin: true},
		{name: "no terminal goes on", answer: mbkit.ErrNoTerminal, passwords: 1, tool: "2.0", out: "updated tool 1.0 -> 2.0\n\n1 updated, 1 failed\n", admin: true},
	} {
		f, passwords := withSudo(t, c.granted)
		e, question := f.env(), ""
		e.ConfirmYes = func(_ context.Context, q string) error {
			question = q
			if rec, _ := f.record(t); rec.Version != "1.0" || *passwords != 0 {
				t.Errorf("%s: asked too late: %+v, %d passwords", c.name, rec, *passwords)
			}
			return c.answer
		}
		err := Update(context.Background(), e, nil)
		if errors.Is(err, installer.ErrNeedsAdmin) != c.admin || errors.Is(err, mbkit.ErrCanceled) != errors.Is(c.answer, mbkit.ErrCanceled) {
			t.Errorf("%s: err = %v", c.name, err)
		}
		if question != "Update it too?" || !strings.Contains(f.errb.String(), "These need sudo:\n  pkg  1 -> 2\n") {
			t.Errorf("%s: asked %q after %q", c.name, question, f.errb.String())
		}
		if rec, _ := f.record(t); rec.Version != c.tool || f.out.String() != c.out || *passwords != c.passwords {
			t.Errorf("%s: tool at %s, %d passwords, out = %q", c.name, rec.Version, *passwords, f.out.String())
		}
	}
}

func TestUpdateAll_NoSudoNoQuestion(t *testing.T) {
	t.Parallel()
	f, passwords := withSudo(t, true)
	f.runner.out = "installed 2" // apt took it there already
	if err := Update(context.Background(), f.env(), nil); err != nil || *passwords != 0 || f.errb.Len() != 0 {
		t.Errorf("err = %v, %d passwords, stderr = %q", err, *passwords, f.errb.String())
	}
}

func TestInstall_SeveralCanLeaveOutSudo(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		answer    error
		passwords int
		out       string
		fails     bool
	}{
		"no":      {answer: mbkit.ErrDeclined, out: "skipped pkg (needs sudo)\ninstalled tool 2.0\n\n1 installed, 1 skipped\n"},
		"refused": {passwords: 1, out: "installed tool 2.0\n\n1 installed, 1 failed\n", fails: true},
	} {
		f, passwords := withSudo(t, false)
		if _, err := f.svc.Remove(context.Background(), "tool"); err != nil {
			t.Fatal(err)
		}
		if err := f.svc.Layout.SaveState(store.State{Records: map[string]store.Record{}}); err != nil {
			t.Fatal(err)
		}
		f.runner.out = ""
		e, _ := f.picking(nil, nil, "pkg", "tool")
		e.ConfirmYes = func(context.Context, string) error { return c.answer }
		err := Install(context.Background(), e, nil)
		if (err != nil) != c.fails || f.out.String() != c.out || *passwords != c.passwords {
			t.Errorf("%s: err = %v, %d passwords, out = %q", name, err, *passwords, f.out.String())
		}
	}
}

func TestRemove_SeveralCanLeaveOutSudo(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		answer    error
		passwords int
		out       string
		left      int
	}{
		"no":  {answer: mbkit.ErrDeclined, out: "skipped pkg (needs sudo)\nremoved tool\n\n1 removed, 1 skipped\n", left: 1},
		"yes": {passwords: 2, out: "removed pkg\nremoved tool\n\n2 removed\n"},
	} {
		f, passwords := withSudo(t, true)
		e, _ := f.picking(nil, nil, "pkg", "tool")
		e.ConfirmYes = func(context.Context, string) error { return c.answer }
		if err := Remove(context.Background(), e, nil); err != nil || f.out.String() != c.out || *passwords != c.passwords || len(f.records(t)) != c.left {
			t.Errorf("%s: err = %v, %d passwords, out = %q, left = %v", name, err, *passwords, f.out.String(), f.records(t))
		}
	}
}
