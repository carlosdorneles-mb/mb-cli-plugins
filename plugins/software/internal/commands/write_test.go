package commands

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"software/internal/catalog"
	"software/internal/installer"
	"software/internal/mbkit"
	"software/internal/store"
)

// served is a catalog entry named tool whose versions are loose binaries on a
// fake HTTPS server, so the write commands run a real install.
func served(t *testing.T, recommended string, versions ...string) *fixture {
	t.Helper()
	bodies := map[string][]byte{}
	for _, v := range versions {
		bodies["/"+v] = []byte("#!/bin/sh\necho tool " + v + "\n")
	}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, ok := bodies[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(b)
	}))
	t.Cleanup(srv.Close)
	vs := map[string]catalog.Version{}
	for _, v := range versions {
		h := sha256.Sum256(bodies["/"+v])
		vs[v] = catalog.Version{Source: "github", Artifacts: map[catalog.Platform]catalog.Artifact{
			plat: {URL: srv.URL + "/" + v, Format: "binary", Bin: []string{"tool"}, SHA256: hex.EncodeToString(h[:])},
		}}
	}
	f := newFixture(t, map[string]catalog.Software{"tool": sw("tool", "cli", "user", recommended, vs)})
	f.svc.HTTP = srv.Client()
	f.svc.CanSudo = nil
	return f
}

func (f *fixture) withEnv(vars map[string]string) Env {
	e := f.env()
	e.Getenv = func(k string) string { return vars[k] }
	return e
}

func (f *fixture) record(t *testing.T) (store.Record, bool) {
	t.Helper()
	st, err := f.svc.Layout.LoadState()
	if err != nil {
		t.Fatal(err)
	}
	r, ok := st.Records["tool"]
	return r, ok
}

func (f *fixture) takeOut() string {
	s := f.out.String()
	f.out.Reset()
	return s
}

func TestInstallCmd_ReadsVersionFlagAsPin(t *testing.T) {
	t.Parallel()
	f := served(t, "2.0", "1.0", "2.0")
	ctx := context.Background()

	if err := Install(ctx, f.withEnv(map[string]string{"MB_FLAG_VERSION": "1.0"}), []string{"tool"}); err != nil {
		t.Fatal(err)
	}
	if got := f.takeOut(); got != "installed tool 1.0\n" {
		t.Fatalf("stdout = %q", got)
	}
	if rec, _ := f.record(t); !rec.Pinned || rec.Version != "1.0" {
		t.Fatalf("record = %+v", rec)
	}

	// Without --version the recommended one goes in, unpinned.
	if err := Install(ctx, f.withEnv(nil), []string{"tool"}); err != nil {
		t.Fatal(err)
	}
	if got := f.takeOut(); got != "installed tool 2.0 (unpinned)\n" {
		t.Fatalf("stdout = %q", got)
	}
	if rec, _ := f.record(t); rec.Pinned || rec.Version != "2.0" {
		t.Fatalf("record = %+v", rec)
	}

	if err := Install(ctx, f.withEnv(nil), []string{"tool"}); err != nil {
		t.Fatal(err)
	}
	if got := f.takeOut(); got != "tool is already at 2.0\n" {
		t.Fatalf("stdout = %q", got)
	}
	if err := Install(ctx, f.withEnv(map[string]string{"MB_FLAG_VERSION": "2.0"}), []string{"tool"}); err != nil {
		t.Fatal(err)
	}
	if got := f.takeOut(); got != "tool is already at 2.0 (now pinned)\n" {
		t.Fatalf("stdout = %q", got)
	}
}

func TestUpdateCmd_ReadsForceFlag(t *testing.T) {
	t.Parallel()
	f := served(t, "2.0", "1.0", "2.0")
	ctx := context.Background()
	if err := Install(ctx, f.withEnv(map[string]string{"MB_FLAG_VERSION": "1.0"}), []string{"tool"}); err != nil {
		t.Fatal(err)
	}
	f.takeOut()

	if err := Update(ctx, f.withEnv(map[string]string{"MB_FLAG_FORCE": "0"}), nil); err != nil {
		t.Fatal(err)
	}
	if got := f.takeOut(); got != "skipped tool (pinned to 1.0)\n\n1 skipped\n" {
		t.Fatalf("stdout = %q", got)
	}

	if err := Update(ctx, f.withEnv(map[string]string{"MB_FLAG_FORCE": "1"}), []string{"tool"}); err != nil {
		t.Fatal(err)
	}
	if got := f.takeOut(); got != "updated tool 1.0 -> 2.0 (unpinned)\n" {
		t.Fatalf("stdout = %q", got)
	}
	if rec, _ := f.record(t); rec.Pinned || rec.Version != "2.0" {
		t.Fatalf("record = %+v", rec)
	}

	if err := Update(ctx, f.withEnv(nil), nil); err != nil {
		t.Fatal(err)
	}
	if got := f.takeOut(); got != "1 already up to date\n" {
		t.Fatalf("stdout = %q", got)
	}
	if err := Update(ctx, f.withEnv(map[string]string{"MB_FLAG_FORCE": "1"}), nil); err != nil {
		t.Fatal(err)
	}
	if got := f.takeOut(); got != "reinstalled tool 2.0\n\n1 reinstalled\n" {
		t.Fatalf("stdout = %q", got)
	}
}

func TestUpdateCmd_NothingInstalled(t *testing.T) {
	t.Parallel()
	f := served(t, "1.0", "1.0")
	if err := Update(context.Background(), f.withEnv(nil), nil); err != nil {
		t.Fatal(err)
	}
	if got := f.takeOut(); got != "No software installed.\n" {
		t.Fatalf("stdout = %q", got)
	}
}

func TestUpdateCmd_PrintsResultsBeforeFailing(t *testing.T) {
	t.Parallel()
	f := served(t, "2.0", "1.0", "2.0")
	ctx := context.Background()
	if err := Install(ctx, f.withEnv(map[string]string{"MB_FLAG_VERSION": "1.0"}), []string{"tool"}); err != nil {
		t.Fatal(err)
	}
	f.takeOut()
	st, _ := f.svc.Layout.LoadState()
	st.Records["aaa"] = store.Record{Name: "aaa", Version: "1", Scope: "user", Source: "github"}
	if err := f.svc.Layout.SaveState(st); err != nil {
		t.Fatal(err)
	}
	f.svc.Catalog["aaa"] = sw("aaa", "cli", "user", "2", map[string]catalog.Version{"2": {Source: "github",
		Artifacts: map[catalog.Platform]catalog.Artifact{plat: {URL: "https://127.0.0.1:1/x", Format: "binary", Bin: []string{"aaa"}, SHA256: strings.Repeat("a", 64)}}}})

	var logged []string
	f.svc.Log = func(level, msg string, _ ...string) {
		if level == "error" {
			logged = append(logged, msg)
		}
	}
	err := Update(ctx, f.withEnv(nil), nil)
	if len(logged) != 1 || !strings.HasPrefix(logged[0], "aaa ") {
		t.Fatalf("logged = %q", logged)
	}
	if !errors.As(err, new(Reported)) {
		t.Fatalf("err = %v", err)
	}
	if got := f.takeOut(); got != "skipped tool (pinned to 1.0)\n\n1 failed, 1 skipped\n" {
		t.Fatalf("stdout = %q", got)
	}
}

func TestRemoveCmd_RemovesAndSaysSo(t *testing.T) {
	t.Parallel()
	f := served(t, "1.0", "1.0")
	ctx := context.Background()
	if err := Install(ctx, f.withEnv(nil), []string{"tool"}); err != nil {
		t.Fatal(err)
	}
	f.takeOut()
	if err := Remove(ctx, f.withEnv(map[string]string{"MB_YES": "1"}), []string{"tool"}); err != nil {
		t.Fatal(err)
	}
	if got := f.takeOut(); got != "removed tool\n" {
		t.Fatalf("stdout = %q", got)
	}
	if _, ok := f.record(t); ok {
		t.Fatal("record kept")
	}
	if _, err := os.Lstat(filepath.Join(f.svc.Layout.Bin, "tool")); !os.IsNotExist(err) {
		t.Fatalf("link left: %v", err)
	}
	if err := Remove(ctx, f.withEnv(nil), []string{"tool"}); err == nil || err.Error() != "tool is not installed" {
		t.Fatalf("second remove: %v", err)
	}
}

func TestRemoveCmd_BrewPreexisting_SaysForgot(t *testing.T) {
	t.Parallel()
	f := newFixture(t, map[string]catalog.Software{}, store.Record{
		Name: "tool", Version: "1.0", Scope: "user", Source: "brew", Formula: "tool", Preexisting: true,
	})
	if err := Remove(context.Background(), f.env(), []string{"tool"}); err != nil {
		t.Fatal(err)
	}
	if got := f.takeOut(); got != "tool is no longer managed by mb, formula left in place\n" {
		t.Fatalf("stdout = %q", got)
	}
	if len(f.runner.calls) != 0 {
		t.Fatalf("ran %v", f.runner.calls)
	}
}

func TestWriteCmds_WrongArgCount_IsUsageError(t *testing.T) {
	t.Parallel()
	f := served(t, "1.0", "1.0")
	ctx := context.Background()
	tests := []struct {
		name string
		run  func() error
		want string
	}{
		{"install two", func() error { return Install(ctx, f.withEnv(nil), []string{"a", "b"}) }, "usage: install <software>"},
		{"update two", func() error { return Update(ctx, f.withEnv(nil), []string{"a", "b"}) }, "usage: update [<software>]"},
		{"remove two", func() error { return Remove(ctx, f.withEnv(nil), []string{"a", "b"}) }, "usage: remove <software>"},
	}
	for _, tt := range tests {
		if err := tt.run(); err == nil || !strings.HasPrefix(err.Error(), tt.want) {
			t.Errorf("%s: err = %v, want %q", tt.name, err, tt.want)
		}
	}
	if f.out.Len() != 0 {
		t.Fatalf("stdout = %q", f.out.String())
	}
}

func TestInstall_AsksBeforeASecondCopy(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name          string
		inBin, yes    bool
		answer        error
		asks, install bool
		want          string
	}{
		{name: "accepted", asks: true, install: true},
		{name: "declined", answer: mbkit.ErrDeclined, asks: true, want: "declined"},
		{name: "no terminal", answer: mbkit.ErrNoTerminal, asks: true, want: "pass --yes to install another copy"},
		{name: "yes flag", yes: true, install: true},
		{name: "in the folder of the links", inBin: true, want: "move it away first"},
	} {
		f := served(t, "1.0", "1.0")
		where := filepath.Join(t.TempDir(), "tool")
		if c.inBin {
			where = filepath.Join(f.svc.Layout.Bin, "tool")
		}
		if err := os.MkdirAll(filepath.Dir(where), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(where, nil, 0o755); err != nil {
			t.Fatal(err)
		}
		f.svc.LookPath = func(string) (string, error) { return where, nil }
		e, asked := f.env(), ""
		if c.yes {
			e = f.withEnv(map[string]string{"MB_FLAG_YES": "1"})
		}
		e.Confirm = func(_ context.Context, q string) error { asked = q; return c.answer }
		err := Install(context.Background(), e, []string{"tool"})
		if c.want == "" && err != nil || c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)) {
			t.Errorf("%s: err = %v, want %q", c.name, err, c.want)
		}
		question := "tool is already installed outside mb (" + where + "). Install another copy?"
		if c.asks && asked != question || !c.asks && asked != "" {
			t.Errorf("%s: asked %q", c.name, asked)
		}
		if _, installed := f.record(t); installed != c.install {
			t.Errorf("%s: installed = %v, want %v", c.name, installed, c.install)
		}
	}
}

// apt works on the same package, so only a copy from elsewhere is a second one.
func TestInstall_SystemPackageIsNotASecondCopy(t *testing.T) {
	t.Parallel()
	tool := sw("tool", "app", "system", "1", map[string]catalog.Version{"1": ver(plat)})
	tool.Flatpak = "org.example.Tool"
	f := newFixture(t, map[string]catalog.Software{"tool": tool})
	for out, asks := range map[string]bool{"installed 0.9": false, "org.example.Tool\t0.9": true} {
		f.runner.out = out
		e, asked := f.env(), false
		e.Confirm = func(context.Context, string) error { asked = true; return mbkit.ErrDeclined }
		if err := confirmSecondCopy(context.Background(), e, "tool", ""); asked != asks || asks != (err != nil) {
			t.Errorf("%q: asked = %v, err = %v", out, asked, err)
		}
	}
}

func TestPrintResult_ColorOnlyAddsStyle(t *testing.T) {
	t.Parallel()
	styles := regexp.MustCompile("\x1b\\[[0-9]+m|✔ ")
	for _, r := range []installer.Result{
		{Name: "tool", Version: "2", Changed: true},
		{Name: "tool", Version: "2", From: "1", Changed: true, Reason: "unpinned"},
		{Name: "tool", Version: "2", From: "2", Changed: true},
		{Name: "tool", Version: "2"},
		{Name: "tool", Version: "1", Skipped: true, Reason: "pinned to 1"},
	} {
		var plain, colored bytes.Buffer
		printResult(Env{Out: &plain}, r)
		printResult(Env{Out: &colored, Color: true}, r)
		if got := styles.ReplaceAllString(colored.String(), ""); got != plain.String() || colored.String() == got {
			t.Errorf("plain = %q, colored = %q", plain.String(), colored.String())
		}
		if strings.Contains(colored.String(), "✔") != r.Changed {
			t.Errorf("mark in %q, changed = %v", colored.String(), r.Changed)
		}
	}
}

func TestTally_AlignsRowsAndCounts(t *testing.T) {
	t.Parallel()
	var out bytes.Buffer
	ta := tally{e: Env{Out: &out, Color: true, Svc: &installer.Service{}, Getenv: func(string) string { return "" }}, width: 5, seen: map[string]outcome{}}
	for _, r := range []installer.Result{
		{Name: "jq", Version: "2", From: "1", Changed: true},
		{Name: "tools", Version: "2", From: "2", Changed: true},
		{Name: "uv", Version: "1", Skipped: true, Reason: "pinned to 1"},
		{Name: "vim", Version: "3"},
		{Name: "jq", Version: "2"}, // a companion that comes up again
	} {
		ta.add(r.Name, r, nil)
	}
	ta.add("vim", installer.Result{}, errors.New("vim: no"))
	ta.add("vim", installer.Result{}, mbkit.ErrCanceled)
	got := regexp.MustCompile("\x1b\\[[0-9]+m").ReplaceAllString(out.String()+ta.summary(), "")
	want := "✔ jq     1 -> 2\n✔ tools  2 (reinstalled)\n- uv     skipped, pinned to 1\n" +
		"1 updated, 1 reinstalled, 1 failed, 1 skipped, 1 already up to date"
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}
