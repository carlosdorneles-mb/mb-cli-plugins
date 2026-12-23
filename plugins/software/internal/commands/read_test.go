package commands

import (
	"bytes"
	"context"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"software/internal/catalog"
	"software/internal/installer"
	"software/internal/store"
	"software/internal/verify"
)

const plat = catalog.Platform("linux/amd64")

type fakeRunner struct {
	mu    sync.Mutex
	calls []verify.Cmd
	out   string
}

func (r *fakeRunner) Run(_ context.Context, c verify.Cmd) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, c)
	return r.out, nil
}

type fixture struct {
	svc    *installer.Service
	runner *fakeRunner
	out    bytes.Buffer
	errb   bytes.Buffer

	runSetup func(context.Context, string, []string) error
}

func ver(artifacts ...catalog.Platform) catalog.Version {
	v := catalog.Version{Source: "github", Artifacts: map[catalog.Platform]catalog.Artifact{}}
	for _, p := range artifacts {
		v.Artifacts[p] = catalog.Artifact{URL: "https://example.com/x", Format: "binary"}
	}
	return v
}

func newFixture(t *testing.T, cat map[string]catalog.Software, recs ...store.Record) *fixture {
	t.Helper()
	home := t.TempDir()
	env := map[string]string{"HOME": home, "MB_PLUGIN_DATA": filepath.Join(home, "data")}
	l, err := store.NewLayout(func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	st := store.State{Records: map[string]store.Record{}}
	for _, r := range recs {
		st.Records[r.Name] = r
	}
	if len(recs) > 0 {
		if err := l.SaveState(st); err != nil {
			t.Fatal(err)
		}
	}
	f := &fixture{runner: &fakeRunner{}}
	f.svc = &installer.Service{
		Catalog: cat, Layout: l, Runner: f.runner, Platform: plat,
		LookPath: func(string) (string, error) { return "", exec.ErrNotFound },
		CanSudo: func(context.Context) bool {
			t.Error("CanSudo (may prompt) called by a read-only command")
			return false
		},
	}
	return f
}

func (f *fixture) env() Env {
	return Env{Svc: f.svc, Out: &f.out, Err: &f.errb, Getenv: func(string) string { return "" }, RunSetup: f.runSetup}
}

func sw(name, kind, scope, rec string, versions map[string]catalog.Version) catalog.Software {
	return catalog.Software{Name: name, Description: name + " tool", Kind: kind, Scope: scope, Recommended: rec, Versions: versions}
}

func TestList_ShowsStatusColumns(t *testing.T) {
	t.Parallel()
	cat := map[string]catalog.Software{
		"alpha": sw("alpha", "cli", "user", "2.0", map[string]catalog.Version{"1.0": ver(plat), "2.0": ver(plat)}),
		"beta":  sw("beta", "app", "user", "1.0", map[string]catalog.Version{"1.0": ver(plat)}),
		"gamma": sw("gamma", "cli", "user", "1.0", map[string]catalog.Version{"1.0": ver(plat)}),
	}
	f := newFixture(t, cat,
		store.Record{Name: "alpha", Version: "1.0"},
		store.Record{Name: "gamma", Version: "1.0"})

	if err := List(context.Background(), f.env(), nil); err != nil {
		t.Fatal(err)
	}
	got := f.out.String()
	for _, want := range []string{
		"NAME", "KIND", "RECOMMENDED", "INSTALLED", "STATUS",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing header %q in:\n%s", want, got)
		}
	}
	rows := rowsByName(got)
	if !reflect.DeepEqual(rows["alpha"], []string{"alpha", "cli", "2.0", "1.0", "update", "available"}) {
		t.Errorf("alpha = %v", rows["alpha"])
	}
	if !reflect.DeepEqual(rows["beta"], []string{"beta", "app", "1.0", "-", "not", "installed"}) {
		t.Errorf("beta = %v", rows["beta"])
	}
	if !reflect.DeepEqual(rows["gamma"], []string{"gamma", "cli", "1.0", "1.0", "ok"}) {
		t.Errorf("gamma = %v", rows["gamma"])
	}
}

func rowsByName(out string) map[string][]string {
	m := map[string][]string{}
	for _, l := range strings.Split(out, "\n") {
		f := strings.Fields(l)
		if len(f) > 0 {
			m[f[0]] = f
		}
	}
	return m
}

func TestList_SortedOutput(t *testing.T) {
	t.Parallel()
	cat := map[string]catalog.Software{}
	for _, n := range []string{"zed", "alpha", "mid", "beta"} {
		cat[n] = sw(n, "cli", "user", "1", map[string]catalog.Version{"1": ver(plat)})
	}
	f := newFixture(t, cat)
	if err := List(context.Background(), f.env(), nil); err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, l := range strings.Split(strings.TrimSpace(f.out.String()), "\n")[1:] {
		names = append(names, strings.Fields(l)[0])
	}
	if want := []string{"alpha", "beta", "mid", "zed"}; !reflect.DeepEqual(names, want) {
		t.Fatalf("order = %v, want %v", names, want)
	}
}

func TestList_NeverRunsSudo(t *testing.T) {
	t.Parallel()
	cat := map[string]catalog.Software{
		"pkg": sw("pkg", "app", "system", "1", map[string]catalog.Version{"1": ver(plat)}),
	}
	f := newFixture(t, cat) // its CanSudo fails the test if called
	if err := List(context.Background(), f.env(), nil); err != nil {
		t.Fatal(err)
	}
	for _, c := range f.runner.calls {
		if c.Name == "sudo" {
			t.Fatalf("ran %v: a sudo probe can take seconds", c)
		}
	}
}

func TestList_HidesWhatHasNoDownloadHere(t *testing.T) {
	t.Parallel()
	revoked := ver(plat)
	revoked.Revoked = true
	cat := map[string]catalog.Software{
		"here":      sw("here", "cli", "user", "1", map[string]catalog.Version{"1": ver(plat)}),
		"mac":       sw("mac", "cli", "user", "1", map[string]catalog.Version{"1": ver("darwin/arm64")}),
		"installed": sw("installed", "cli", "user", "2", map[string]catalog.Version{"2": ver("darwin/arm64")}),
		"older":     sw("older", "cli", "user", "2", map[string]catalog.Version{"1": ver(plat), "2": ver("darwin/arm64")}),
		"withdrawn": sw("withdrawn", "cli", "user", "2", map[string]catalog.Version{"1": revoked, "2": ver("darwin/arm64")}),
	}
	tests := []struct {
		name, flag string
		want       map[string]string
	}{
		{"default", "", map[string]string{"here": "not installed", "installed": "unavailable", "older": "not installed"}},
		{"all", "1", map[string]string{"here": "not installed", "installed": "unavailable", "older": "not installed", "mac": "unavailable", "withdrawn": "unavailable"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t, cat, store.Record{Name: "installed", Version: "1"})
			e := f.env()
			e.Getenv = func(k string) string {
				if k == "MB_FLAG_ALL" {
					return tt.flag
				}
				return ""
			}
			if err := List(context.Background(), e, nil); err != nil {
				t.Fatal(err)
			}
			got := map[string]string{}
			for name, row := range rowsByName(f.out.String()) {
				if name != "NAME" {
					got[name] = strings.Join(row[4:], " ")
				}
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("rows = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestListAndInfo_FollowTheSystemRelease(t *testing.T) {
	t.Parallel()
	limited := ver(plat)
	limited.OS = map[string]string{"ubuntu": ">=24.04"}
	f := newFixture(t, map[string]catalog.Software{
		"both": sw("both", "cli", "user", "2", map[string]catalog.Version{"1": ver(plat), "2": limited}),
		"only": sw("only", "cli", "user", "2", map[string]catalog.Version{"2": limited}),
	})
	f.svc.OS, f.svc.OSVersion = "ubuntu", "22.04"
	if err := List(context.Background(), f.env(), nil); err != nil {
		t.Fatal(err)
	}
	rows := rowsByName(f.out.String())
	if !reflect.DeepEqual(rows["both"], []string{"both", "cli", "1", "-", "not", "installed"}) || rows["only"] != nil {
		t.Fatalf("rows = %v, want both at 1 and no only", rows)
	}
	f.out.Reset()
	if err := Info(context.Background(), f.env(), []string{"both"}); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(rowsByName(f.out.String())["2"], " "); got != "2 github requires ubuntu >=24.04" {
		t.Fatalf("info row = %q", got)
	}
}

func TestInfo_MarksRecommendedAndRevoked(t *testing.T) {
	t.Parallel()
	old := ver(plat)
	old.Revoked = true
	cat := map[string]catalog.Software{
		"tool": sw("tool", "cli", "", "2.0", map[string]catalog.Version{"1.0": old, "2.0": ver(plat)}),
	}
	f := newFixture(t, cat)
	if err := Info(context.Background(), f.env(), []string{"tool"}); err != nil {
		t.Fatal(err)
	}
	got := f.out.String()
	for _, want := range []string{"tool tool", "cli", "user", "github"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	rows := rowsByName(got)
	if !strings.Contains(strings.Join(rows["2.0"], " "), "recommended") {
		t.Errorf("2.0 row = %v", rows["2.0"])
	}
	if !strings.Contains(strings.Join(rows["1.0"], " "), "revoked") {
		t.Errorf("1.0 row = %v", rows["1.0"])
	}
}

func TestInfo_UnknownSoftwareIsError(t *testing.T) {
	t.Parallel()
	f := newFixture(t, map[string]catalog.Software{})
	err := Info(context.Background(), f.env(), []string{"nope"})
	if err == nil || !strings.Contains(err.Error(), "nope") {
		t.Fatalf("err = %v, want one naming nope", err)
	}
	if f.out.Len() != 0 {
		t.Fatalf("stdout = %q, want empty", f.out.String())
	}
}

func TestInfo_RejectsPathLikeName(t *testing.T) {
	t.Parallel()
	f := newFixture(t, map[string]catalog.Software{})
	for _, name := range []string{"../x", "a/b", ""} {
		err := Info(context.Background(), f.env(), []string{name})
		if err == nil || !strings.Contains(err.Error(), "invalid software name") {
			t.Errorf("Info(%q) = %v, want invalid software name", name, err)
		}
	}
	if err := Info(context.Background(), f.env(), nil); err == nil {
		t.Error("Info with no argument = nil, want usage error")
	}
	if err := Info(context.Background(), f.env(), []string{"a", "b"}); err == nil {
		t.Error("Info with two arguments = nil, want usage error")
	}
}

func TestInstalled_WarnsRevoked(t *testing.T) {
	t.Parallel()
	bad := ver(plat)
	bad.Revoked = true
	cat := map[string]catalog.Software{
		"tool": sw("tool", "cli", "user", "2.0", map[string]catalog.Version{"1.0": bad, "2.0": ver(plat)}),
	}
	f := newFixture(t, cat,
		store.Record{Name: "tool", Version: "1.0", Scope: "user", Source: "github"},
		store.Record{Name: "gone", Version: "3", Scope: "user", Source: "url"})
	if err := Installed(context.Background(), f.env(), nil); err != nil {
		t.Fatal(err)
	}
	rows := rowsByName(f.out.String())
	if !strings.Contains(strings.Join(rows["tool"], " "), "revoked") {
		t.Errorf("tool row = %v, want revoked", rows["tool"])
	}
	if !strings.Contains(strings.Join(rows["gone"], " "), "not in catalog") {
		t.Errorf("gone row = %v, want not in catalog", rows["gone"])
	}
}

func TestInstalled_WarnsVersionNotInCatalog(t *testing.T) {
	t.Parallel()
	cat := map[string]catalog.Software{
		"tool": sw("tool", "cli", "user", "2.0", map[string]catalog.Version{"2.0": ver(plat)}),
	}
	f := newFixture(t, cat,
		store.Record{Name: "tool", Version: "1.0", Scope: "user", Source: "github", Pinned: true})
	if err := Installed(context.Background(), f.env(), nil); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(rowsByName(f.out.String())["tool"], " "); !strings.HasSuffix(got, "pinned, version not in catalog") {
		t.Errorf("row = %q", got)
	}
}

func TestInstalled_ShowsPinned(t *testing.T) {
	t.Parallel()
	cat := map[string]catalog.Software{
		"tool": sw("tool", "cli", "user", "2.0", map[string]catalog.Version{"1.0": ver(plat), "2.0": ver(plat)}),
	}
	f := newFixture(t, cat, store.Record{Name: "tool", Version: "1.0", Scope: "user", Source: "github", Pinned: true})
	if err := Installed(context.Background(), f.env(), nil); err != nil {
		t.Fatal(err)
	}
	if got := rowsByName(f.out.String())["tool"]; !reflect.DeepEqual(got, []string{"tool", "1.0", "user", "github", "pinned"}) {
		t.Errorf("row = %v", got)
	}
	// A pinned record behind the recommendation is not "update available".
	f2 := newFixture(t, cat, store.Record{Name: "tool", Version: "1.0", Pinned: true})
	if err := List(context.Background(), f2.env(), nil); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(f2.out.String(), "update available") {
		t.Errorf("pinned shows update available:\n%s", f2.out.String())
	}
}

func TestInstalled_Empty(t *testing.T) {
	t.Parallel()
	f := newFixture(t, map[string]catalog.Software{})
	if err := Installed(context.Background(), f.env(), nil); err != nil {
		t.Fatal(err)
	}
	if got := f.out.String(); got != "No software installed.\n" {
		t.Fatalf("stdout = %q", got)
	}
}

func TestComplete_SoftwareNames(t *testing.T) {
	t.Parallel()
	cat := map[string]catalog.Software{"b": {}, "a": {}, "c": {}}
	f := newFixture(t, cat)
	if got := Complete(f.env(), "info", "software"); !reflect.DeepEqual(got, []string{"a", "b", "c"}) {
		t.Fatalf("got %v", got)
	}
	if got := Complete(f.env(), "info", "other"); len(got) != 0 {
		t.Fatalf("unknown target = %v, want none", got)
	}
}

func TestCompleteInstalled_Names(t *testing.T) {
	t.Parallel()
	f := newFixture(t, map[string]catalog.Software{"a": {}, "b": {}},
		store.Record{Name: "b", Version: "1"})
	if got := CompleteInstalled(f.env()); !reflect.DeepEqual(got, []string{"b"}) {
		t.Fatalf("got %v", got)
	}
}

func statusOf(t *testing.T, f *fixture, name string) string {
	t.Helper()
	if err := List(context.Background(), f.env(), nil); err != nil {
		t.Fatal(err)
	}
	row := rowsByName(f.out.String())[name]
	if len(row) < 5 {
		t.Fatalf("row %s = %v", name, row)
	}
	return strings.Join(row[4:], " ")
}

func systemCat() map[string]catalog.Software {
	return map[string]catalog.Software{
		"pkg": sw("pkg", "app", "system", "2", map[string]catalog.Version{"1": ver(plat), "2": ver(plat)}),
	}
}

func TestList_SudoOnlyWhenARowNeedsChange(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		rec  *store.Record
		want string
	}{
		{"installed and current", &store.Record{Name: "pkg", Version: "2"}, "ok"},
		{"pinned behind", &store.Record{Name: "pkg", Version: "1", Pinned: true}, "ok"},
		{"not installed", nil, "needs sudo"},
		{"outdated and unpinned", &store.Record{Name: "pkg", Version: "1"}, "update available, needs sudo"},
	}
	for _, c := range cases {
		var recs []store.Record
		if c.rec != nil {
			recs = append(recs, *c.rec)
		}
		f := newFixture(t, systemCat(), recs...)
		if got := statusOf(t, f, "pkg"); got != c.want {
			t.Errorf("%s: status = %q, want %q", c.name, got, c.want)
		}
	}
}

func TestList_InstalledVersionWithdrawn(t *testing.T) {
	t.Parallel()
	bad := ver(plat)
	bad.Revoked = true
	removed := map[string]catalog.Version{"2": ver(plat)}
	revoked := map[string]catalog.Version{"1": bad, "2": ver(plat)}
	cases := []struct {
		name     string
		versions map[string]catalog.Version
		pinned   bool
		want     string
	}{
		{"removed", removed, false, "update available"},
		{"removed and pinned", removed, true, "pinned, not in catalog"},
		{"revoked and pinned", revoked, true, "update available"},
	}
	for _, c := range cases {
		cat := map[string]catalog.Software{"tool": sw("tool", "cli", "user", "2", c.versions)}
		f := newFixture(t, cat, store.Record{Name: "tool", Version: "1", Pinned: c.pinned})
		if got := statusOf(t, f, "tool"); got != c.want {
			t.Errorf("%s: status = %q, want %q", c.name, got, c.want)
		}
	}
}

func TestList_AptAndBrewNeverUnavailable(t *testing.T) {
	t.Parallel()
	cat := map[string]catalog.Software{
		"a": sw("a", "cli", "user", "1", map[string]catalog.Version{"1": {Source: "apt", Package: "a"}}),
		"b": sw("b", "cli", "user", "1", map[string]catalog.Version{"1": {Source: "brew", Formula: "b"}}),
	}
	f := newFixture(t, cat)
	if err := List(context.Background(), f.env(), nil); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(f.out.String(), "unavailable") {
		t.Fatalf("apt/brew unavailable:\n%s", f.out.String())
	}
}

func TestInfo_VersionsSortNumerically(t *testing.T) {
	t.Parallel()
	cat := map[string]catalog.Software{
		"tool": sw("tool", "cli", "user", "10.0", map[string]catalog.Version{
			"10.0": ver(plat), "9.0": ver(plat), "9.10": ver(plat), "9.2": ver(plat)}),
	}
	f := newFixture(t, cat)
	if err := Info(context.Background(), f.env(), []string{"tool"}); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, l := range strings.Split(f.out.String(), "\n") {
		if f := strings.Fields(l); len(f) > 1 && f[1] == "github" && !strings.HasSuffix(f[0], ":") {
			got = append(got, f[0])
		}
	}
	if want := []string{"9.0", "9.2", "9.10", "10.0"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("order = %v, want %v", got, want)
	}
}

func TestListAndInfo_ScopeOfThisPlatform(t *testing.T) {
	t.Parallel()
	const other = catalog.Platform("darwin/arm64")
	for _, c := range []struct {
		system              catalog.Platform
		wantStatus, wantRow string
	}{
		{plat, "needs sudo", "Scope:        system"},
		{other, "not installed", "Scope:        user"},
	} {
		v := ver(plat, other)
		a := v.Artifacts[c.system]
		a.Scope = "system"
		v.Artifacts[c.system] = a
		f := newFixture(t, map[string]catalog.Software{"tool": sw("tool", "app", "", "1", map[string]catalog.Version{"1": v})})
		if got := statusOf(t, f, "tool"); got != c.wantStatus {
			t.Errorf("system on %s: status = %q, want %q", c.system, got, c.wantStatus)
		}
		f.out.Reset()
		if err := Info(context.Background(), f.env(), []string{"tool"}); err != nil {
			t.Fatal(err)
		}
		if got := f.out.String(); !strings.Contains(got, c.wantRow) {
			t.Errorf("system on %s: want %q in:\n%s", c.system, c.wantRow, got)
		}
	}
}
