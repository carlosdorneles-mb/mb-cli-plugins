package commands

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"software/internal/catalog"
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
	if got := f.takeOut(); got != "skipped tool (pinned to 1.0)\n" {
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
	if got := f.takeOut(); got != "tool is already at 2.0\n" {
		t.Fatalf("stdout = %q", got)
	}
	if err := Update(ctx, f.withEnv(map[string]string{"MB_FLAG_FORCE": "1"}), nil); err != nil {
		t.Fatal(err)
	}
	if got := f.takeOut(); got != "reinstalled tool 2.0\n" {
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

	err := Update(ctx, f.withEnv(nil), nil)
	if err == nil || !strings.Contains(err.Error(), "aaa") {
		t.Fatalf("err = %v", err)
	}
	if got := f.takeOut(); got != "skipped tool (pinned to 1.0)\n" {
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
	if got := f.takeOut(); got != "forgot tool (formula left in place)\n" {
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
		{"install none", func() error { return Install(ctx, f.withEnv(nil), nil) }, "usage: install <software>"},
		{"install two", func() error { return Install(ctx, f.withEnv(nil), []string{"a", "b"}) }, "usage: install <software>"},
		{"update two", func() error { return Update(ctx, f.withEnv(nil), []string{"a", "b"}) }, "usage: update [<software>]"},
		{"remove none", func() error { return Remove(ctx, f.withEnv(nil), nil) }, "usage: remove <software>"},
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
