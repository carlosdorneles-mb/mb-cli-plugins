package installer

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"software/internal/catalog"
	"software/internal/store"
	"software/internal/verify"
)

const sysPkgName = "tool-pkg"

// addSystem adds a scope system version served from the fake server. The
// runner fakes dpkg-deb for the package name and the version.
func (f *fixture) addSystem(format, version string, withVerify bool) []byte {
	body := []byte("system " + format + " " + version)
	a := catalog.Artifact{URL: f.serveFile("tool-"+version+"."+format, route{body: body}), Format: format}
	a.SHA256 = sum(body)
	v := catalog.Version{Source: "url", Artifacts: map[catalog.Platform]catalog.Artifact{testPlat: a}}
	if withVerify {
		v.Verify = &catalog.Verify{Type: "dpkg"}
	}
	f.sw.Scope = "system"
	f.sw.Versions[version] = v
	f.svc.Catalog["tool"] = f.sw
	f.svc.CanSudo = func(context.Context) bool { return true }
	f.runner.hook = func(c verify.Cmd) (string, bool, error) {
		if c.Name == "dpkg-deb" && c.Args[0] == "-f" {
			if c.Args[2] == "Package" {
				return sysPkgName + "\n", true, nil
			}
			return version + "\n", true, nil
		}
		return "", false, nil
	}
	return body
}

func (f *fixture) sudoCalls() []verify.Cmd {
	f.runner.mu.Lock()
	defer f.runner.mu.Unlock()
	var out []verify.Cmd
	for _, c := range f.runner.calls {
		if c.Name == "sudo" {
			out = append(out, c)
		}
	}
	return out
}

func (f *fixture) assertNoSystemInstall() {
	f.t.Helper()
	if n := len(f.sudoCalls()); n != 0 {
		f.t.Errorf("sudo calls = %d, want 0", n)
	}
	if _, ok := f.record(); ok {
		f.t.Error("state has a record")
	}
}

func TestInstallSystem_NoSudo_RefusedBeforeAnyDownload(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.addSystem("deb", "1.0.0", false)
	f.svc.CanSudo = func(context.Context) bool { return false }

	_, err := f.install(Request{Name: "tool"})
	if !errors.Is(err, ErrNeedsAdmin) {
		t.Fatalf("err = %v, want ErrNeedsAdmin", err)
	}
	if want := "tool requires admin rights (sudo) and this account has none"; err.Error() != want {
		t.Fatalf("err = %q, want %q", err, want)
	}
	if n := f.hits.Load(); n != 0 {
		t.Fatalf("downloads = %d, want 0", n)
	}
	if _, err := os.Stat(f.layout.Data); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("data dir touched: %v", err)
	}
	if len(f.runner.calls) != 0 {
		t.Fatalf("commands ran: %v", f.runner.calls)
	}
}

func TestInstallSystem_NilCanSudo_CountsAsNoSudo(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.addSystem("deb", "1.0.0", false)
	f.svc.CanSudo = nil

	_, err := f.install(Request{Name: "tool"})
	if !errors.Is(err, ErrNeedsAdmin) || f.hits.Load() != 0 {
		t.Fatalf("err = %v, downloads = %d", err, f.hits.Load())
	}
}

func TestInstallSystem_Deb_RunsAptGetInstall(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.addSystem("deb", "1.0.0", false)

	res := f.mustInstall(Request{Name: "tool", Pin: true})
	if !res.Changed || res.Version != "1.0.0" {
		t.Fatalf("result = %+v", res)
	}
	calls := f.sudoCalls()
	if len(calls) != 1 {
		t.Fatalf("sudo calls = %v", calls)
	}
	c := calls[0]
	if len(c.Args) != 5 || strings.Join(c.Args[:3], " ") != "-n apt-get install" || c.Args[3] != "-y" {
		t.Fatalf("args = %v", c.Args)
	}
	deb := c.Args[4]
	if !filepath.IsAbs(deb) || !strings.HasPrefix(deb, "/tmp/mb-software-") || strings.HasPrefix(deb, "-") {
		t.Fatalf("deb arg = %q, want an absolute /tmp path", deb)
	}
	if _, err := os.Stat(filepath.Dir(deb)); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("work dir %s was left behind", filepath.Dir(deb))
	}
	rec, ok := f.record()
	want := store.Record{Name: "tool", Version: "1.0.0", Scope: "system", Source: "url", Pinned: true, Package: sysPkgName, Format: "deb"}
	if !ok || rec.Name != want.Name || rec.Version != want.Version || rec.Scope != want.Scope || rec.Source != want.Source ||
		rec.Pinned != want.Pinned || rec.Package != want.Package || rec.Format != want.Format ||
		len(rec.Links) != 0 || len(rec.Desktop) != 0 || rec.App != "" {
		t.Fatalf("record = %+v, want %+v", rec, want)
	}
	if got := f.optEntries(); len(got) != 0 {
		t.Errorf("opt entries = %v", got)
	}
	if _, err := os.Lstat(f.layout.Bin); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("bin dir touched: %v", err)
	}
}

func TestInstallSystem_DebInsideZip(t *testing.T) {
	t.Parallel()
	for _, inner := range []string{"dist/tool.deb", "missing.deb"} {
		f := newFixture(t)
		f.addSystem("deb", "1.0.0", false)
		var buf bytes.Buffer
		w := zip.NewWriter(&buf)
		for _, n := range []string{"tool.deb.sha256sum", "dist/tool.deb"} {
			m, err := w.Create(n)
			if err != nil {
				t.Fatal(err)
			}
			_, _ = m.Write([]byte("content of " + n))
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		a := f.sw.Versions["1.0.0"].Artifacts[testPlat]
		a.URL, a.SHA256, a.Inner = f.serveFile("tool.zip", route{body: buf.Bytes()}), sum(buf.Bytes()), inner
		f.sw.Versions["1.0.0"].Artifacts[testPlat] = a

		hook, installed := f.runner.hook, ""
		f.runner.hook = func(c verify.Cmd) (string, bool, error) {
			if c.Name == "sudo" {
				b, err := os.ReadFile(c.Args[len(c.Args)-1])
				installed = string(b)
				return "", true, err
			}
			return hook(c)
		}
		_, err := f.install(Request{Name: "tool"})
		if inner == "missing.deb" {
			if err == nil || !strings.Contains(err.Error(), `no file "missing.deb"`) {
				t.Errorf("err = %v", err)
			}
			f.assertNoSystemInstall()
			continue
		}
		if err != nil || installed != "content of dist/tool.deb" {
			t.Errorf("err = %v, installed = %q", err, installed)
		}
	}
}

func TestInstallSystem_Deb_PackageNameRead_BeforeInstall(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.addSystem("deb", "1.0.0", false)
	f.mustInstall(Request{Name: "tool"})

	pkgAt, sudoAt := -1, -1
	for i, c := range f.runner.calls {
		switch {
		case c.Name == "dpkg-deb" && c.Args[2] == "Package":
			pkgAt = i
		case c.Name == "sudo":
			sudoAt = i
		}
	}
	if pkgAt < 0 || sudoAt < 0 || pkgAt > sudoAt {
		t.Fatalf("dpkg-deb -f Package at %d, sudo at %d", pkgAt, sudoAt)
	}
}

func TestInstallSystem_Deb_BadPackageName_RefusedBeforeSudo(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"", "-oops", "Bad Name", "a;b", "UPPER"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			f.addSystem("deb", "1.0.0", false)
			f.runner.hook = func(c verify.Cmd) (string, bool, error) {
				if c.Name == "dpkg-deb" && c.Args[2] == "Package" {
					return name + "\n", true, nil
				}
				return "", false, nil
			}
			_, err := f.install(Request{Name: "tool"})
			if err == nil || !strings.Contains(err.Error(), "invalid package name") {
				t.Fatalf("err = %v", err)
			}
			f.assertNoSystemInstall()
		})
	}
}

func TestInstallSystem_Pkg_RunsInstaller(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.addSystem("pkg", "1.0.0", false)

	res := f.mustInstall(Request{Name: "tool"})
	if !res.Changed {
		t.Fatalf("result = %+v", res)
	}
	calls := f.sudoCalls()
	if len(calls) != 1 {
		t.Fatalf("sudo calls = %v", calls)
	}
	a := calls[0].Args
	if len(a) != 6 || a[0] != "-n" || a[1] != "installer" || a[2] != "-pkg" || a[4] != "-target" || a[5] != "/" {
		t.Fatalf("args = %v", a)
	}
	if !filepath.IsAbs(a[3]) || !strings.HasPrefix(a[3], "/tmp/mb-software-") {
		t.Fatalf("pkg arg = %q", a[3])
	}
	for _, c := range f.runner.calls {
		if c.Name == "dpkg-deb" {
			t.Errorf("dpkg-deb ran for a pkg: %v", c)
		}
	}
	rec, ok := f.record()
	if !ok || rec.Scope != "system" || rec.Format != "pkg" || rec.Package != "" || rec.Version != "1.0.0" {
		t.Fatalf("record = %+v", rec)
	}
}

func TestInstallSystem_ShaMismatch_NoSudo(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.addSystem("deb", "1.0.0", false)
	a := f.artifact("1.0.0")
	a.SHA256 = strings.Repeat("a", 64)
	f.setArtifact("1.0.0", a)

	_, err := f.install(Request{Name: "tool"})
	if err == nil || !strings.Contains(err.Error(), "sha256") {
		t.Fatalf("err = %v", err)
	}
	f.assertNoSystemInstall()
}

func TestInstallSystem_VerifyMismatch_NoSudo(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.addSystem("deb", "1.0.0", true)
	f.runner.hook = func(c verify.Cmd) (string, bool, error) {
		if c.Name == "dpkg-deb" {
			return "9.9.9\n", true, nil
		}
		return "", false, nil
	}
	_, err := f.install(Request{Name: "tool"})
	if err == nil || !strings.Contains(err.Error(), "version mismatch") {
		t.Fatalf("err = %v", err)
	}
	f.assertNoSystemInstall()
}

func TestInstallSystem_BlankOrMissingHash_Refused(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct{ sha, want string }{
		"blank":     {"   ", "sha256"},
		"malformed": {"xyz", "not 64 hex"},
		"missing":   {"", "has no sha256"},
	} {
		sha := c.sha
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			f.addSystem("deb", "1.0.0", false)
			v := f.sw.Versions["1.0.0"]
			a := f.artifact("1.0.0")
			a.SHA256 = sha
			v.Artifacts[testPlat] = a
			f.svc.Catalog["tool"] = f.sw

			_, err := f.install(Request{Name: "tool"})
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err = %v, want %q", err, c.want)
			}
			if n := f.hits.Load(); n != 0 {
				t.Fatalf("downloads = %d, want 0", n)
			}
			f.assertNoSystemInstall()
		})
	}
}

func TestInstallSystem_PrivilegedFailure_NoRecordNoWorkdir(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.addSystem("deb", "1.0.0", false)
	base := f.runner.hook
	f.runner.hook = func(c verify.Cmd) (string, bool, error) {
		if c.Name == "sudo" {
			return "", true, errors.New("sudo: exit status 100")
		}
		return base(c)
	}
	_, err := f.install(Request{Name: "tool"})
	if err == nil || !strings.Contains(err.Error(), "apt-get install") {
		t.Fatalf("err = %v", err)
	}
	if _, ok := f.record(); ok {
		t.Error("state has a record")
	}
	deb := f.sudoCalls()[0].Args[4]
	if _, err := os.Stat(filepath.Dir(deb)); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("work dir %s was left behind", filepath.Dir(deb))
	}
}

func TestInstallSystem_CancelledBeforePrivilegedStep_NoSudo(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.addSystem("deb", "1.0.0", false)
	ctx, cancel := context.WithCancel(context.Background())
	base := f.runner.hook
	f.runner.hook = func(c verify.Cmd) (string, bool, error) {
		if c.Name == "dpkg-deb" && c.Args[2] == "Package" {
			cancel()
		}
		return base(c)
	}
	_, err := f.svc.Install(ctx, Request{Name: "tool"})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
	f.assertNoSystemInstall()
}

func TestInstallSystem_SaveStateFails_SaysInstalledButNotRecorded(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.addSystem("deb", "1.0.0", false)
	base := f.runner.hook
	f.runner.hook = func(c verify.Cmd) (string, bool, error) {
		if c.Name == "sudo" {
			// Make the state write fail only after the install ran.
			_ = os.Remove(filepath.Join(f.layout.Data, "state.json"))
			if err := os.Chmod(f.layout.Data, 0o500); err != nil {
				t.Error(err)
			}
			return "", true, nil
		}
		return base(c)
	}
	t.Cleanup(func() { _ = os.Chmod(f.layout.Data, 0o700) })
	_, err := f.install(Request{Name: "tool"})
	if err == nil || !strings.Contains(err.Error(), "IS installed on the system but was not recorded") {
		t.Fatalf("err = %v", err)
	}
}

func TestInstallSystem_UnsupportedCombinations_Refused(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		change func(v *catalog.Version, a *catalog.Artifact)
		want   string
	}{
		{"tar.gz", func(_ *catalog.Version, a *catalog.Artifact) { a.Format = "tar.gz" }, "format tar.gz is not supported with scope system"},
		{"zip", func(_ *catalog.Version, a *catalog.Artifact) { a.Format = "zip" }, "format zip is not supported with scope system"},
		{"binary", func(_ *catalog.Version, a *catalog.Artifact) { a.Format = "binary" }, "format binary is not supported with scope system"},
		{"dmg", func(_ *catalog.Version, a *catalog.Artifact) { a.Format = "dmg" }, "format dmg is not supported with scope system"},
		{"apt", func(v *catalog.Version, _ *catalog.Artifact) { v.Source, v.Package = "apt", "tool-pkg" }, "source apt is not supported with scope system"},
		{"brew", func(v *catalog.Version, _ *catalog.Artifact) { v.Source, v.Formula = "brew", "tool" }, "source brew is not supported with scope system"},
		{"command verify", func(v *catalog.Version, _ *catalog.Artifact) {
			v.Verify = &catalog.Verify{Type: "command", Bin: "tool"}
		}, "verify command is not supported"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			f.addSystem("deb", "1.0.0", false)
			v := f.sw.Versions["1.0.0"]
			a := v.Artifacts[testPlat]
			tt.change(&v, &a)
			v.Artifacts = map[catalog.Platform]catalog.Artifact{testPlat: a}
			f.sw.Versions["1.0.0"] = v
			f.svc.Catalog["tool"] = f.sw

			_, err := f.install(Request{Name: "tool"})
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err = %v, want %q", err, tt.want)
			}
			if f.hits.Load() != 0 || len(f.runner.calls) != 0 {
				t.Fatalf("downloads = %d, calls = %v", f.hits.Load(), f.runner.calls)
			}
			if _, err := os.Stat(f.layout.Data); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("data dir touched: %v", err)
			}
		})
	}
}

func TestInstallSystem_SameVersionRecorded_IsNoop(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.addSystem("deb", "1.0.0", false)
	f.mustInstall(Request{Name: "tool"})
	res := f.mustInstall(Request{Name: "tool"})
	if res.Changed || len(f.sudoCalls()) != 1 || f.hits.Load() != 1 {
		t.Fatalf("result = %+v, sudo = %d, hits = %d", res, len(f.sudoCalls()), f.hits.Load())
	}
	res = f.mustInstall(Request{Name: "tool", Force: true})
	if !res.Changed || len(f.sudoCalls()) != 2 {
		t.Fatalf("forced result = %+v, sudo = %d", res, len(f.sudoCalls()))
	}
}

func TestRemoveSystem_Deb_RunsDpkgRemove(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.svc.CanSudo = func(context.Context) bool { return true }
	err := f.svc.removeSystem(context.Background(), "tool", store.Record{Scope: "system", Format: "deb", Package: "tool-pkg"})
	if err != nil {
		t.Fatal(err)
	}
	calls := f.sudoCalls()
	if len(calls) != 1 || strings.Join(calls[0].Args, " ") != "-n dpkg -r tool-pkg" {
		t.Fatalf("calls = %v", calls)
	}
}

func TestRemoveSystem_Deb_BadOrEmptyPackage_Refused(t *testing.T) {
	t.Parallel()
	for _, p := range []string{"", "-y", "a b", "X"} {
		f := newFixture(t)
		f.svc.CanSudo = func(context.Context) bool { return true }
		err := f.svc.removeSystem(context.Background(), "tool", store.Record{Scope: "system", Format: "deb", Package: p})
		if err == nil || len(f.runner.calls) != 0 {
			t.Fatalf("package %q: err = %v, calls = %v", p, err, f.runner.calls)
		}
	}
}

func TestRemoveSystem_Pkg_RefusedWithHint(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.svc.CanSudo = func(context.Context) bool { return true }
	err := f.svc.removeSystem(context.Background(), "tool", store.Record{Scope: "system", Format: "pkg"})
	if err == nil || err.Error() != "tool was installed from a .pkg and must be removed manually" {
		t.Fatalf("err = %v", err)
	}
	if len(f.runner.calls) != 0 {
		t.Fatalf("commands ran: %v", f.runner.calls)
	}
}

func TestRemoveSystem_UnknownFormat_Refused(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.svc.CanSudo = func(context.Context) bool { return true }
	if err := f.svc.removeSystem(context.Background(), "tool", store.Record{Scope: "system"}); err == nil || len(f.runner.calls) != 0 {
		t.Fatalf("err = %v, calls = %v", err, f.runner.calls)
	}
}

func TestRemoveSystem_NoSudo_Refused(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.svc.CanSudo = func(context.Context) bool { return false }
	err := f.svc.removeSystem(context.Background(), "tool", store.Record{Scope: "system", Format: "deb", Package: "tool-pkg"})
	if !errors.Is(err, ErrNeedsAdmin) || len(f.runner.calls) != 0 {
		t.Fatalf("err = %v, calls = %v", err, f.runner.calls)
	}
}

func TestIsTerminalFile_RegularFileAndDevNullAreNot(t *testing.T) {
	t.Parallel()
	reg, err := os.Create(filepath.Join(t.TempDir(), "f"))
	if err != nil {
		t.Fatal(err)
	}
	defer reg.Close()
	null, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer null.Close()
	if isTerminalFile(reg) || isTerminalFile(null) {
		t.Fatal("a regular file or /dev/null counted as a terminal")
	}
}

func TestInstallSystem_VerifyWithoutSHA256_RefusedBeforeAnything(t *testing.T) {
	t.Parallel()
	// A pkg cannot carry a verify at all, so only the deb can hit this gap.
	for _, format := range []string{"deb"} {
		t.Run(format, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			f.addSystem(format, "1.0.0", true)
			a := f.artifact("1.0.0")
			a.SHA256 = ""
			f.setArtifact("1.0.0", a)
			v := f.sw.Versions["1.0.0"]
			v.Verify = &catalog.Verify{Type: "dpkg"}
			f.sw.Versions["1.0.0"] = v
			f.svc.Catalog["tool"] = f.sw

			_, err := f.install(Request{Name: "tool"})
			if err == nil || !strings.Contains(err.Error(), "has no sha256") {
				t.Fatalf("err = %v", err)
			}
			if f.hits.Load() != 0 || len(f.runner.calls) != 0 {
				t.Fatalf("downloads = %d, calls = %v", f.hits.Load(), f.runner.calls)
			}
			if _, err := os.Stat(f.layout.Data); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("data dir touched: %v", err)
			}
		})
	}
}

// ctxRunner cancels the install from inside the sudo call and reports whether
// the context it was given had been cancelled.
type ctxRunner struct {
	*fakeRunner
	cancel    context.CancelFunc
	mu        sync.Mutex
	sudoCtxOK bool
}

func (r *ctxRunner) Run(ctx context.Context, c verify.Cmd) (string, error) {
	if c.Name == "sudo" {
		r.cancel()
		r.mu.Lock()
		r.sudoCtxOK = ctx.Err() == nil
		r.mu.Unlock()
	}
	return r.fakeRunner.Run(ctx, c)
}

func TestInstallSystem_CancelledDuringSudo_CallFinishesAndIsRecorded(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.addSystem("deb", "1.0.0", false)
	ctx, cancel := context.WithCancel(context.Background())
	r := &ctxRunner{fakeRunner: f.runner, cancel: cancel}
	f.svc.Runner = r

	if _, err := f.svc.Install(ctx, Request{Name: "tool"}); err != nil {
		t.Fatal(err)
	}
	if !r.sudoCtxOK {
		t.Fatal("the privileged call got a cancelled context")
	}
	if _, ok := f.record(); !ok {
		t.Fatal("no record after a completed install")
	}
}

func TestRemoveSystem_CancelledDuringSudo_CallFinishes(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.svc.CanSudo = func(context.Context) bool { return true }
	ctx, cancel := context.WithCancel(context.Background())
	r := &ctxRunner{fakeRunner: f.runner, cancel: cancel}
	f.svc.Runner = r
	if err := f.svc.removeSystem(ctx, "tool", store.Record{Scope: "system", Format: "deb", Package: "tool-pkg"}); err != nil {
		t.Fatal(err)
	}
	if !r.sudoCtxOK {
		t.Fatal("the privileged call got a cancelled context")
	}
}

func TestInstallSystem_ExtensionlessURL_ArgIsPackageDeb(t *testing.T) {
	t.Parallel()
	for format, last := range map[string]string{"deb": "package.deb", "pkg": "package.pkg"} {
		t.Run(format, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			body := f.addSystem(format, "1.0.0", false)
			a := f.artifact("1.0.0")
			a.URL = f.serveFile("download", route{body: body})
			f.setArtifact("1.0.0", a)

			f.mustInstall(Request{Name: "tool"})
			c := f.sudoCalls()[0]
			arg := c.Args[len(c.Args)-1]
			if format == "pkg" {
				arg = c.Args[3]
			}
			if !filepath.IsAbs(arg) || filepath.Base(arg) != last || !strings.HasPrefix(arg, "/tmp/mb-software-") {
				t.Fatalf("argv = %v, want an absolute .../%s", c.Args, last)
			}
		})
	}
}

func TestInstallSystem_UserRecordExists_RefusedBeforeDownload(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.addSystem("deb", "1.0.0", false)
	err := f.layout.SaveState(store.State{Records: map[string]store.Record{
		"tool": {Name: "tool", Version: "0.9.0", Scope: "user", Source: "github"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.install(Request{Name: "tool"})
	if err == nil || !strings.Contains(err.Error(), "remove it first") {
		t.Fatalf("err = %v", err)
	}
	if f.hits.Load() != 0 || len(f.sudoCalls()) != 0 {
		t.Fatalf("downloads = %d, sudo = %d", f.hits.Load(), len(f.sudoCalls()))
	}
	if rec, _ := f.record(); rec.Scope != "user" {
		t.Fatalf("record changed: %+v", rec)
	}
}

// apt-get remove -y would also remove, as root, every package that depends on
// this one. dpkg -r refuses instead, and that refusal reaches the person with
// a hint, while the record stays for a later try.
func TestRemove_SystemDeb_DependentsRefusalKeepsRecord(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.svc.CanSudo = func(context.Context) bool { return true }
	f.runner.hook = func(c verify.Cmd) (string, bool, error) {
		if c.Name == "sudo" {
			return "", true, errors.New("dpkg: dependency problems prevent removal of tool-pkg")
		}
		return "", false, nil
	}
	f.putRecord(store.Record{Name: "tool", Version: "1.0.0", Scope: "system", Source: "url", Format: "deb", Package: "tool-pkg"})

	_, err := f.remove("tool")
	if err == nil || !strings.Contains(err.Error(), "dpkg -r") || !strings.Contains(err.Error(), "depend") {
		t.Fatalf("err = %v, want the dpkg refusal with a dependents hint", err)
	}
	for _, c := range f.runner.calls {
		if strings.Contains(strings.Join(c.Args, " "), "apt-get") {
			t.Fatalf("ran apt-get: %v", c)
		}
	}
	if _, ok := f.record(); !ok {
		t.Fatal("record dropped after a refused remove")
	}
}

func TestInstallSystem_ScopeFromTheArtifact(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.addSystem("deb", "1.0.0", false)
	f.sw.Scope = ""
	a := f.sw.Versions["1.0.0"].Artifacts[testPlat]
	a.Scope = "system"
	f.sw.Versions["1.0.0"].Artifacts[testPlat] = a
	f.svc.Catalog["tool"] = f.sw

	f.mustInstall(Request{Name: "tool"})
	if rec, _ := f.record(); rec.Scope != "system" || len(f.sudoCalls()) != 1 {
		t.Fatalf("record = %+v, sudo calls = %v", rec, f.sudoCalls())
	}
}
