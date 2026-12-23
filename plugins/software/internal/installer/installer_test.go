package installer

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"software/internal/catalog"
	"software/internal/store"
	"software/internal/verify"
)

const testPlat catalog.Platform = "linux/amd64"

var routeSeq atomic.Int64

type route struct {
	body []byte
	// track makes the handler wait until the download file shows up under
	// /tmp, report its folder and only then send the body (or hang).
	track, hang bool
}

type fakeRunner struct {
	mu    sync.Mutex
	out   string
	calls []verify.Cmd
	// hook, when set, stands in for tools that are not on every machine
	// (dpkg-deb, hdiutil, ditto, defaults); handled=false falls through to out.
	hook func(c verify.Cmd) (out string, handled bool, err error)
}

func (r *fakeRunner) Run(_ context.Context, c verify.Cmd) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, c)
	if r.hook != nil {
		if out, ok, err := r.hook(c); ok {
			return out, err
		}
	}
	return r.out, nil
}

func (r *fakeRunner) set(out string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.out = out
}

func (r *fakeRunner) last() verify.Cmd {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.calls) == 0 {
		return verify.Cmd{}
	}
	return r.calls[len(r.calls)-1]
}

type fixture struct {
	t       *testing.T
	srv     *httptest.Server
	hits    atomic.Int32
	mu      sync.Mutex
	routes  map[string]route
	workdir chan string
	layout  store.Layout
	runner  *fakeRunner
	sw      catalog.Software
	svc     *Service
	// attached is the version the fake hdiutil last mounted.
	attached, plistVer string
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{t: t, routes: map[string]route{}, workdir: make(chan string, 1), runner: &fakeRunner{}}
	f.srv = httptest.NewTLSServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	home := t.TempDir()
	env := map[string]string{"HOME": home, "MB_PLUGIN_DATA": filepath.Join(home, "data")}
	l, err := store.NewLayout(func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	f.layout = l
	f.sw = catalog.Software{Name: "tool", Kind: "cli", Recommended: "1.0.0", Versions: map[string]catalog.Version{}}
	f.svc = &Service{
		Catalog:  map[string]catalog.Software{},
		Layout:   l,
		HTTP:     f.srv.Client(),
		Runner:   f.runner,
		Platform: testPlat,
	}
	return f
}

func (f *fixture) serve(w http.ResponseWriter, r *http.Request) {
	f.hits.Add(1)
	f.mu.Lock()
	rt, ok := f.routes[r.URL.Path]
	f.mu.Unlock()
	if !ok {
		http.NotFound(w, r)
		return
	}
	if rt.track {
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		f.workdir <- waitForDownload(path.Base(r.URL.Path))
	}
	if rt.hang {
		select {
		case <-r.Context().Done():
		case <-time.After(10 * time.Second):
		}
		return
	}
	_, _ = w.Write(rt.body)
}

// waitForDownload returns the /tmp work folder that holds the file named base.
func waitForDownload(base string) string {
	for range 500 {
		if m, _ := filepath.Glob("/tmp/mb-software-*/" + base); len(m) == 1 {
			return filepath.Dir(m[0])
		}
		time.Sleep(10 * time.Millisecond)
	}
	return ""
}

// awaitWorkdir returns the folder reported by a tracked route, or "" when no
// request arrived in time, so a broken Install fails the test instead of
// hanging it.
func (f *fixture) awaitWorkdir() string {
	select {
	case d := <-f.workdir:
		return d
	case <-time.After(10 * time.Second):
		return ""
	}
}

// serveFile registers body under a unique path and returns its URL.
func (f *fixture) serveFile(name string, rt route) string {
	p := "/" + strconv.FormatInt(routeSeq.Add(1), 10) + "-" + name
	f.mu.Lock()
	f.routes[p] = rt
	f.mu.Unlock()
	return f.srv.URL + p
}

// addVersion adds a tar.gz version whose bin/tool prints the version. Every
// download carries its sha256; with shaOnly false the version also has a
// command verify, which runs after the hash check.
func (f *fixture) addVersion(version string, shaOnly bool) {
	body := tarGz(f.t, map[string]string{"bin/tool": "#!/bin/sh\necho tool " + version + "\n"})
	a := catalog.Artifact{URL: f.serveFile("tool-"+version+".tar.gz", route{body: body}), Format: "tar.gz", Bin: []string{"bin/tool"}, SHA256: sum(body)}
	v := catalog.Version{Source: "github", Artifacts: map[catalog.Platform]catalog.Artifact{testPlat: a}}
	if !shaOnly {
		v.Verify = &catalog.Verify{Type: "command", Bin: "tool"}
	}
	f.sw.Versions[version] = v
	f.svc.Catalog["tool"] = f.sw
}

func (f *fixture) artifact(version string) catalog.Artifact {
	return f.sw.Versions[version].Artifacts[testPlat]
}

func (f *fixture) setArtifact(version string, a catalog.Artifact) {
	f.sw.Versions[version].Artifacts[testPlat] = a
	f.svc.Catalog["tool"] = f.sw
}

func (f *fixture) install(req Request) (Result, error) {
	f.t.Helper()
	return f.svc.Install(context.Background(), req)
}

func (f *fixture) mustInstall(req Request) Result {
	f.t.Helper()
	res, err := f.install(req)
	if err != nil {
		f.t.Fatal(err)
	}
	return res
}

func (f *fixture) link(name string) string { return filepath.Join(f.layout.Bin, name) }

func (f *fixture) versionDir(v string) string { return filepath.Join(f.layout.Opt, "tool", v) }

// assertLinked checks that Bin/name points at rel inside version and that the
// file there is the one that version shipped.
func (f *fixture) assertLinked(name, version, rel string) {
	f.t.Helper()
	got, err := os.Readlink(f.link(name))
	if err != nil {
		f.t.Fatalf("link %s: %v", name, err)
	}
	if want := filepath.Join(f.versionDir(version), rel); got != want {
		f.t.Fatalf("link %s -> %s, want %s", name, got, want)
	}
	b, err := os.ReadFile(f.link(name))
	if err != nil || !strings.Contains(string(b), version) {
		f.t.Fatalf("linked content = %q, %v", b, err)
	}
}

func (f *fixture) record() (store.Record, bool) {
	f.t.Helper()
	st, err := f.layout.LoadState()
	if err != nil {
		f.t.Fatal(err)
	}
	r, ok := st.Records["tool"]
	return r, ok
}

// optEntries lists Opt/tool, nil when the folder does not exist.
func (f *fixture) optEntries() []string {
	f.t.Helper()
	es, err := os.ReadDir(filepath.Join(f.layout.Opt, "tool"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		f.t.Fatal(err)
	}
	var out []string
	for _, e := range es {
		out = append(out, e.Name())
	}
	return out
}

func sum(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func tarGz(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	dirs := map[string]bool{}
	for name, content := range files {
		if d := path.Dir(name); d != "." && !dirs[d] {
			dirs[d] = true
			if err := tw.WriteHeader(&tar.Header{Name: d + "/", Typeflag: tar.TypeDir, Mode: 0o755}); err != nil {
				t.Fatal(err)
			}
		}
		if err := tw.WriteHeader(&tar.Header{Name: name, Typeflag: tar.TypeReg, Mode: 0o755, Size: int64(len(content))}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func zipFile(t *testing.T, name, content string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	h := &zip.FileHeader{Name: name, Method: zip.Deflate}
	h.SetMode(0o755)
	w, err := zw.CreateHeader(h)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte(content)); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestInstall_Recommended_LinksBinary(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.addVersion("1.0.0", true)

	res := f.mustInstall(Request{Name: "tool"})
	if res != (Result{Name: "tool", Version: "1.0.0", Changed: true}) {
		t.Fatalf("result = %+v", res)
	}
	f.assertLinked("tool", "1.0.0", "bin/tool")
	rec, ok := f.record()
	if !ok {
		t.Fatal("no state record")
	}
	want := store.Record{Name: "tool", Version: "1.0.0", Scope: "user", Source: "github", Links: []string{f.link("tool")}}
	if rec.Name != want.Name || rec.Version != want.Version || rec.Previous != "" || rec.Scope != want.Scope ||
		rec.Source != want.Source || rec.Pinned || len(rec.Links) != 1 || rec.Links[0] != want.Links[0] {
		t.Fatalf("record = %+v", rec)
	}
	if got := f.optEntries(); len(got) != 1 || got[0] != "1.0.0" {
		t.Fatalf("opt entries = %v (staging must be gone)", got)
	}
}

func TestInstall_BinaryAndZipFormats_LinkExecutable(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, format, bin, rel string
		body                   func(t *testing.T) []byte
	}{
		{"binary", "binary", "dist/tool", "tool", func(*testing.T) []byte { return []byte("#!/bin/sh\necho 1.0.0\n") }},
		{"zip", "zip", "pkg/tool", "pkg/tool", func(t *testing.T) []byte { return zipFile(t, "pkg/tool", "#!/bin/sh\necho 1.0.0\n") }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			f.addVersion("1.0.0", true)
			body := tt.body(t)
			f.setArtifact("1.0.0", catalog.Artifact{
				URL: f.serveFile("tool."+tt.format, route{body: body}), SHA256: sum(body), Format: tt.format, Bin: []string{tt.bin},
			})
			f.mustInstall(Request{Name: "tool"})
			f.assertLinked("tool", "1.0.0", tt.rel)
			fi, err := os.Stat(f.link("tool"))
			if err != nil || fi.Mode().Perm()&0o111 == 0 {
				t.Fatalf("linked file not executable: %v %v", fi, err)
			}
		})
	}
}

func TestInstall_HashMismatch_NothingInstalledAndTmpEmpty(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.addVersion("1.0.0", true)
	a := f.artifact("1.0.0")
	a.URL = f.serveFile("tool.tar.gz", route{body: []byte("tampered"), track: true})
	f.setArtifact("1.0.0", a)

	_, err := f.install(Request{Name: "tool"})
	if err == nil || !strings.Contains(err.Error(), "sha256 mismatch") {
		t.Fatalf("err = %v, want sha256 mismatch", err)
	}
	dir := f.awaitWorkdir()
	if dir == "" {
		t.Fatal("download never reached /tmp")
	}
	if _, err := os.Stat(dir); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("work dir %s survived: %v", dir, err)
	}
	if _, err := os.Lstat(f.link("tool")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("link created: %v", err)
	}
	if _, ok := f.record(); ok {
		t.Fatal("state recorded a failed install")
	}
	if got := f.optEntries(); got != nil {
		t.Fatalf("opt entries = %v, want none", got)
	}
}

func TestInstall_NoHash_VerifyMismatch_KeepsPreviousVersionActive(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.addVersion("1.0.0", false)
	f.addVersion("2.0.0", false)
	f.runner.set("tool version 1.0.0\n")
	f.mustInstall(Request{Name: "tool", Version: "1.0.0"})

	// The 2.0.0 download still reports 1.0.0: a wrong upstream build.
	_, err := f.install(Request{Name: "tool", Version: "2.0.0"})
	if err == nil || !strings.Contains(err.Error(), "version mismatch") {
		t.Fatalf("err = %v, want version mismatch", err)
	}
	ran := f.runner.last().Name
	if !strings.Contains(ran, string(filepath.Separator)+".staging-") || !strings.HasSuffix(ran, filepath.Join("bin", "tool")) {
		t.Fatalf("verify ran %q, want the staged bin/tool", ran)
	}
	f.assertLinked("tool", "1.0.0", "bin/tool")
	if rec, _ := f.record(); rec.Version != "1.0.0" {
		t.Fatalf("state version = %q, want 1.0.0", rec.Version)
	}
	if got := f.optEntries(); len(got) != 1 || got[0] != "1.0.0" {
		t.Fatalf("opt entries = %v, want only 1.0.0", got)
	}
}

func TestInstall_SameVersion_NoOp(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.addVersion("1.0.0", true)
	f.mustInstall(Request{Name: "tool"})

	res := f.mustInstall(Request{Name: "tool", Version: "1.0.0", Pin: true})
	if res.Changed {
		t.Fatal("second install changed something")
	}
	if n := f.hits.Load(); n != 1 {
		t.Fatalf("downloads = %d, want 1", n)
	}
	if rec, _ := f.record(); !rec.Pinned {
		t.Fatal("explicit version on a no-op did not pin")
	}
}

func TestInstall_Force_Reinstalls(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.addVersion("1.0.0", true)
	f.mustInstall(Request{Name: "tool"})

	res := f.mustInstall(Request{Name: "tool", Force: true})
	if !res.Changed {
		t.Fatal("force did not reinstall")
	}
	if n := f.hits.Load(); n != 2 {
		t.Fatalf("downloads = %d, want 2", n)
	}
	f.assertLinked("tool", "1.0.0", "bin/tool")
	if rec, _ := f.record(); rec.Previous != "" {
		t.Fatalf("previous = %q, a reinstall must not name itself", rec.Previous)
	}
	if got := f.optEntries(); len(got) != 1 || got[0] != "1.0.0" {
		t.Fatalf("opt entries = %v, want only 1.0.0", got)
	}
}

func TestInstall_StateDrift_MissingDirReinstalls(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		drift func(f *fixture) error
	}{
		{"version dir deleted", func(f *fixture) error { return os.RemoveAll(f.versionDir("1.0.0")) }},
		{"link deleted", func(f *fixture) error { return os.Remove(f.link("tool")) }},
		{"link repointed", func(f *fixture) error {
			if err := os.Remove(f.link("tool")); err != nil {
				return err
			}
			return os.Symlink(filepath.Join(f.versionDir("1.0.0"), "gone"), f.link("tool"))
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			f.addVersion("1.0.0", true)
			f.mustInstall(Request{Name: "tool"})
			if err := tt.drift(f); err != nil {
				t.Fatal(err)
			}
			if res := f.mustInstall(Request{Name: "tool"}); !res.Changed {
				t.Fatal("drift not repaired")
			}
			f.assertLinked("tool", "1.0.0", "bin/tool")
		})
	}
}

func TestInstall_RevokedVersionRefused(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.addVersion("1.0.0", true)
	f.addVersion("0.9.0", true)
	v := f.sw.Versions["0.9.0"]
	v.Revoked = true
	f.sw.Versions["0.9.0"] = v

	_, err := f.install(Request{Name: "tool", Version: "0.9.0", Pin: true})
	if err == nil || !strings.Contains(err.Error(), "revoked") {
		t.Fatalf("err = %v, want revoked", err)
	}
	if n := f.hits.Load(); n != 0 {
		t.Fatalf("downloads = %d, want 0", n)
	}
}

func TestInstall_ExplicitVersionSetsPinned(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.addVersion("1.0.0", true)
	f.addVersion("0.9.0", true)

	res := f.mustInstall(Request{Name: "tool", Version: "0.9.0", Pin: true})
	if res.Version != "0.9.0" {
		t.Fatalf("version = %q", res.Version)
	}
	rec, _ := f.record()
	if !rec.Pinned || rec.Version != "0.9.0" {
		t.Fatalf("record = %+v, want pinned 0.9.0", rec)
	}
}

func TestInstall_ForeignBinaryConflict_RefusedWithOwnerHint(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		place func(f *fixture, dest string) error
		want  []string
	}{
		{"regular file", func(_ *fixture, dest string) error {
			return os.WriteFile(dest, []byte("mine"), 0o755)
		}, []string{"not installed by this plugin"}},
		{"symlink outside opt", func(_ *fixture, dest string) error {
			return os.Symlink("/usr/local/Cellar/tool/bin/tool", dest)
		}, []string{"not installed by this plugin", "/usr/local/Cellar/tool/bin/tool"}},
		{"another software", func(f *fixture, dest string) error {
			return os.Symlink(filepath.Join(f.layout.Opt, "other", "2.0.0", "tool"), dest)
		}, []string{"software other", "mb software remove other"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			f.addVersion("1.0.0", true)
			dest := f.link("tool")
			if err := os.MkdirAll(f.layout.Bin, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := tt.place(f, dest); err != nil {
				t.Fatal(err)
			}
			before, _ := os.Readlink(dest)

			_, err := f.install(Request{Name: "tool"})
			if err == nil {
				t.Fatal("install took over a foreign bin")
			}
			for _, w := range append(tt.want, dest) {
				if !strings.Contains(err.Error(), w) {
					t.Fatalf("err = %v, want it to contain %q", err, w)
				}
			}
			if after, _ := os.Readlink(dest); after != before {
				t.Fatalf("dest changed: %q -> %q", before, after)
			}
			if n := f.hits.Load(); n != 0 {
				t.Fatalf("downloads = %d, want 0", n)
			}
			if _, ok := f.record(); ok {
				t.Fatal("state recorded a refused install")
			}
		})
	}
}

func TestInstall_OptDirSymlinkRefused(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.addVersion("1.0.0", true)
	elsewhere := t.TempDir()
	if err := os.MkdirAll(f.layout.Opt, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere, filepath.Join(f.layout.Opt, "tool")); err != nil {
		t.Fatal(err)
	}
	if _, err := f.install(Request{Name: "tool"}); err == nil || !strings.Contains(err.Error(), "not a plain directory") {
		t.Fatalf("err = %v, want not a plain directory", err)
	}
	if es, _ := os.ReadDir(elsewhere); len(es) != 0 {
		t.Fatalf("wrote through the symlink: %v", es)
	}
}

func TestInstall_PathLikeNameOrVersionRefused(t *testing.T) {
	t.Parallel()
	tests := []Request{
		{Name: "../tool"}, {Name: "tool/x"}, {Name: ""}, {Name: "Tool"},
		{Name: "tool", Version: "../1.0.0"}, {Name: "tool", Version: "1.0.0/x"},
		{Name: "tool", Version: ".."}, {Name: "tool", Version: "/1.0.0"},
	}
	for _, req := range tests {
		t.Run(req.Name+"@"+req.Version, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			f.addVersion("1.0.0", true)
			if _, err := f.install(req); err == nil || !strings.Contains(err.Error(), "invalid") {
				t.Fatalf("err = %v, want invalid", err)
			}
			if _, err := os.Stat(f.layout.Data); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("data dir touched: %v", err)
			}
			if n := f.hits.Load(); n != 0 {
				t.Fatalf("downloads = %d, want 0", n)
			}
		})
	}
}

func TestInstall_PlatformWithoutArtifact_NamesPlatform(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.addVersion("1.0.0", true)
	f.svc.Platform = "linux/riscv64"
	_, err := f.install(Request{Name: "tool"})
	if err == nil || !strings.Contains(err.Error(), "linux/riscv64") {
		t.Fatalf("err = %v, want the platform named", err)
	}
	if n := f.hits.Load(); n != 0 {
		t.Fatalf("downloads = %d, want 0", n)
	}
}

func TestInstall_UnsupportedOrUnsafeCatalog_RefusedBeforeDownload(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		change func(sw *catalog.Software, v *catalog.Version, a *catalog.Artifact)
		want   string
	}{
		{"system scope with tar.gz", func(sw *catalog.Software, _ *catalog.Version, _ *catalog.Artifact) { sw.Scope = "system" }, "format tar.gz is not supported with scope system"},
		{"apt source", func(_ *catalog.Software, v *catalog.Version, _ *catalog.Artifact) { v.Source = "apt" }, "invalid apt package name"},
		{"brew source", func(_ *catalog.Software, v *catalog.Version, _ *catalog.Artifact) { v.Source = "brew" }, "invalid brew formula"},
		{"pkg format", func(_ *catalog.Software, _ *catalog.Version, a *catalog.Artifact) { a.Format = "pkg" }, "format pkg is not supported yet"},
		{"no sha256 and no verify", func(_ *catalog.Software, _ *catalog.Version, a *catalog.Artifact) { a.SHA256 = "" }, "has no sha256"},
		{"bin escapes", func(_ *catalog.Software, _ *catalog.Version, a *catalog.Artifact) { a.Bin = []string{"../tool"} }, "invalid bin path"},
		{"bin empty", func(_ *catalog.Software, _ *catalog.Version, a *catalog.Artifact) { a.Bin = []string{""} }, "invalid bin path"},
		{"bin absolute", func(_ *catalog.Software, _ *catalog.Version, a *catalog.Artifact) { a.Bin = []string{"/bin/tool"} }, "invalid bin path"},
		{"bin duplicate name", func(_ *catalog.Software, _ *catalog.Version, a *catalog.Artifact) {
			a.Bin = []string{"bin/tool", "sbin/tool"}
		}, "duplicate bin name"},
		{"binary without one bin", func(_ *catalog.Software, _ *catalog.Version, a *catalog.Artifact) {
			a.Format, a.Bin = "binary", nil
		}, "exactly one bin"},
		{"verify bin not linked", func(_ *catalog.Software, v *catalog.Version, _ *catalog.Artifact) {
			v.Verify = &catalog.Verify{Type: "command", Bin: "other"}
		}, `verify bin "other"`},
		{"verify type for packages", func(_ *catalog.Software, v *catalog.Version, _ *catalog.Artifact) {
			v.Verify = &catalog.Verify{Type: "dpkg"}
		}, "verify dpkg is not supported"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			f.addVersion("1.0.0", true)
			v := f.sw.Versions["1.0.0"]
			a := v.Artifacts[testPlat]
			tt.change(&f.sw, &v, &a)
			v.Artifacts = map[catalog.Platform]catalog.Artifact{testPlat: a}
			f.sw.Versions["1.0.0"] = v
			f.svc.Catalog["tool"] = f.sw

			_, err := f.install(Request{Name: "tool"})
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err = %v, want %q", err, tt.want)
			}
			if n := f.hits.Load(); n != 0 {
				t.Fatalf("downloads = %d, want 0", n)
			}
			if _, err := os.Stat(f.layout.Data); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("data dir touched: %v", err)
			}
		})
	}
}

func TestInstall_StagedBinMissing_NothingInstalled(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.addVersion("1.0.0", true)
	a := f.artifact("1.0.0")
	a.Bin = []string{"bin/missing"}
	f.setArtifact("1.0.0", a)

	if _, err := f.install(Request{Name: "tool"}); err == nil || !strings.Contains(err.Error(), "bin/missing") {
		t.Fatalf("err = %v, want the missing bin named", err)
	}
	if got := f.optEntries(); len(got) != 0 {
		t.Fatalf("opt entries = %v, want none (staging removed)", got)
	}
	if _, ok := f.record(); ok {
		t.Fatal("state recorded a failed install")
	}
}

func TestInstall_ContextCancelLeavesNoTmp(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.addVersion("1.0.0", true)
	a := f.artifact("1.0.0")
	a.URL = f.serveFile("tool.tar.gz", route{track: true, hang: true})
	f.setArtifact("1.0.0", a)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	errc := make(chan error, 1)
	go func() {
		_, err := f.svc.Install(ctx, Request{Name: "tool"})
		errc <- err
	}()
	dir := f.awaitWorkdir()
	if dir == "" {
		t.Fatal("download never reached /tmp")
	}
	cancel()
	select {
	case err := <-errc:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("install did not stop on cancel")
	}
	if _, err := os.Stat(dir); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("work dir %s survived the cancel: %v", dir, err)
	}
	if got := f.optEntries(); got != nil {
		t.Fatalf("opt entries = %v, want none", got)
	}
	// The lock must be released so the next command can run.
	unlock, err := f.layout.Lock()
	if err != nil {
		t.Fatalf("lock still held: %v", err)
	}
	unlock()
}

func TestInstall_KeepsOnlyCurrentAndPrevious(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	for _, v := range []string{"1.0.0", "2.0.0", "3.0.0"} {
		f.addVersion(v, true)
		f.mustInstall(Request{Name: "tool", Version: v})
	}
	got := f.optEntries()
	if len(got) != 2 || got[0] != "2.0.0" || got[1] != "3.0.0" {
		t.Fatalf("opt entries = %v, want [2.0.0 3.0.0]", got)
	}
	rec, _ := f.record()
	if rec.Version != "3.0.0" || rec.Previous != "2.0.0" {
		t.Fatalf("record = %+v", rec)
	}
	f.assertLinked("tool", "3.0.0", "bin/tool")
}

func TestInstall_RemovesLinksTheNewVersionDropped(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.addVersion("1.0.0", true)
	body := tarGz(t, map[string]string{"bin/tool": "1.0.0", "bin/toolctl": "1.0.0"})
	a := f.artifact("1.0.0")
	a.URL, a.SHA256, a.Bin = f.serveFile("both.tar.gz", route{body: body}), sum(body), []string{"bin/tool", "bin/toolctl"}
	f.setArtifact("1.0.0", a)
	f.mustInstall(Request{Name: "tool"})
	f.assertLinked("toolctl", "1.0.0", "bin/toolctl")

	f.addVersion("2.0.0", true)
	f.mustInstall(Request{Name: "tool", Version: "2.0.0"})
	f.assertLinked("tool", "2.0.0", "bin/tool")
	if _, err := os.Lstat(f.link("toolctl")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("stale link kept: %v", err)
	}
	if rec, _ := f.record(); len(rec.Links) != 1 {
		t.Fatalf("links = %v", rec.Links)
	}
}

func TestInstall_BlankSHA256WithoutVerifyRefused(t *testing.T) {
	t.Parallel()
	for _, blank := range []string{" ", "\t\n"} {
		t.Run(strconv.Quote(blank), func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			f.addVersion("1.0.0", true)
			a := f.artifact("1.0.0")
			a.SHA256 = blank
			f.setArtifact("1.0.0", a)

			_, err := f.install(Request{Name: "tool"})
			if err == nil || !strings.Contains(err.Error(), "has no sha256") {
				t.Fatalf("err = %v, want has no sha256", err)
			}
			if n := f.hits.Load(); n != 0 {
				t.Fatalf("downloads = %d, want 0", n)
			}
			if _, err := os.Stat(f.layout.Data); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("data dir touched: %v", err)
			}
			if _, err := os.Lstat(filepath.Join(f.layout.Opt, "tool")); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("opt dir touched: %v", err)
			}
		})
	}
}

func TestInstall_MalformedSHA256Refused(t *testing.T) {
	t.Parallel()
	tests := map[string]string{
		"short":        "abc",
		"63 hex":       strings.Repeat("a", 63),
		"64 with g":    strings.Repeat("a", 63) + "g",
		"65 hex":       strings.Repeat("a", 65),
		"inner spaces": strings.Repeat("a", 32) + " " + strings.Repeat("a", 32),
	}
	for name, sha := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			f.addVersion("1.0.0", true)
			a := f.artifact("1.0.0")
			a.SHA256 = sha
			f.setArtifact("1.0.0", a)

			_, err := f.install(Request{Name: "tool"})
			if err == nil || !strings.Contains(err.Error(), "tool 1.0.0") || !strings.Contains(err.Error(), "sha256") {
				t.Fatalf("err = %v, want a sha256 error naming tool 1.0.0", err)
			}
			if n := f.hits.Load(); n != 0 {
				t.Fatalf("downloads = %d, want 0", n)
			}
			if _, err := os.Stat(f.layout.Data); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("data dir touched: %v", err)
			}
		})
	}
}

func TestInstall_UppercaseOrPaddedSHA256Accepted(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.addVersion("1.0.0", true)
	a := f.artifact("1.0.0")
	a.SHA256 = " " + strings.ToUpper(a.SHA256) + "\n"
	f.setArtifact("1.0.0", a)

	f.mustInstall(Request{Name: "tool"})
	f.assertLinked("tool", "1.0.0", "bin/tool")
}

// A verify reads what the download says about itself, and a command verify
// runs it, so it can never stand in for the hash of a github/url download.
func TestInstall_NoSHA256WithVerify_RefusedBeforeDownload(t *testing.T) {
	t.Parallel()
	for name, sha := range map[string]string{"empty": "", "blank": " \t"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			f.addVersion("1.0.0", false)
			a := f.artifact("1.0.0")
			a.SHA256 = sha
			f.setArtifact("1.0.0", a)

			_, err := f.install(Request{Name: "tool"})
			if err == nil || !strings.Contains(err.Error(), "has no sha256") {
				t.Fatalf("err = %v, want has no sha256", err)
			}
			if n := f.hits.Load(); n != 0 {
				t.Fatalf("downloads = %d, want 0", n)
			}
			if len(f.runner.calls) != 0 {
				t.Fatalf("ran %v", f.runner.calls)
			}
			if _, err := os.Stat(f.layout.Data); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("data dir touched: %v", err)
			}
		})
	}
}
