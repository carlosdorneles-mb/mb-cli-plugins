package installer

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"software/internal/catalog"
	"software/internal/verify"
)

const aptPkg = "tool-pkg"

// addApt adds an apt version. The fake apt-get writes a .deb whose bytes name
// the version, as the dpkg-deb fakes do; sha "" leaves the hash out.
func (f *fixture) addApt(version, sha string) {
	f.sw.Versions[version] = catalog.Version{Source: "apt", Package: aptPkg, Bin: []string{"usr/bin/tool"}, SHA256: sha}
	f.svc.Catalog["tool"] = f.sw
	f.runner.hook = func(c verify.Cmd) (string, bool, error) {
		switch {
		case c.Name == "apt-get":
			body := "deb bytes " + strings.SplitN(c.Args[1], "=", 2)[1]
			return "", true, os.WriteFile(filepath.Join(c.Dir, "tool_amd64.deb"), []byte(body), 0o644)
		case c.Name == "dpkg-deb" && c.Args[0] == "-f":
			got, _ := os.ReadFile(c.Args[1])
			return strings.TrimPrefix(string(got), "deb bytes ") + "\n", true, nil
		case c.Name == "dpkg-deb" && c.Args[0] == "-x":
			dst := filepath.Join(c.Args[2], "usr/bin")
			got, _ := os.ReadFile(c.Args[1])
			ver := strings.TrimPrefix(string(got), "deb bytes ")
			if err := os.MkdirAll(dst, 0o755); err != nil {
				return "", true, err
			}
			return "", true, os.WriteFile(filepath.Join(dst, "tool"), []byte("#!/bin/sh\necho tool "+ver+"\n"), 0o755)
		}
		return "", false, nil
	}
}

func (f *fixture) aptCall() verify.Cmd {
	f.t.Helper()
	for _, c := range f.runner.calls {
		if c.Name == "apt-get" {
			return c
		}
	}
	f.t.Fatal("apt-get was not run")
	return verify.Cmd{}
}

func (f *fixture) assertNothingInstalled() {
	f.t.Helper()
	if _, ok := f.record(); ok {
		f.t.Error("state has a record")
	}
	if _, err := os.Lstat(f.link("tool")); err == nil {
		f.t.Error("link exists")
	}
	if got := f.optEntries(); len(got) != 0 {
		f.t.Errorf("opt entries = %v", got)
	}
}

func TestInstallApt_DownloadsPinnedVersionWithoutSudo(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.addApt("1.0.0", "")

	res := f.mustInstall(Request{Name: "tool"})
	if !res.Changed {
		t.Fatalf("result = %+v", res)
	}
	c := f.aptCall()
	if len(c.Args) != 2 || c.Args[0] != "download" || c.Args[1] != aptPkg+"=1.0.0" {
		t.Fatalf("apt-get args = %v", c.Args)
	}
	if !strings.HasPrefix(c.Dir, "/tmp/mb-software-") {
		t.Fatalf("apt-get ran in %q, want the /tmp work dir", c.Dir)
	}
	if _, err := os.Stat(c.Dir); !os.IsNotExist(err) {
		t.Errorf("work dir %s was left behind", c.Dir)
	}
	for _, call := range f.runner.calls {
		if call.Name == "sudo" || len(call.Args) > 0 && call.Args[0] == "sudo" {
			t.Fatalf("sudo was used: %v", call)
		}
	}
	f.assertLinked("tool", "1.0.0", "usr/bin/tool")
	rec, _ := f.record()
	if rec.Source != "apt" || rec.Version != "1.0.0" {
		t.Fatalf("record = %+v", rec)
	}
	last := f.runner.last()
	if last.Name != "dpkg-deb" || last.Args[0] != "-f" {
		t.Fatalf("implicit dpkg verify did not run last: %v", last)
	}
}

func TestInstallApt_VersionUnavailable_IsError(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.addApt("1.0.0", "")
	f.runner.hook = func(c verify.Cmd) (string, bool, error) {
		if c.Name == "apt-get" {
			return "", true, errors.New("apt-get: exit status 100: E: Version '1.0.0' for 'tool-pkg' was not found")
		}
		return "", false, nil
	}

	_, err := f.install(Request{Name: "tool"})
	if err == nil || !strings.Contains(err.Error(), "package tool-pkg=1.0.0 is not available from apt") {
		t.Fatalf("err = %v", err)
	}
	f.assertNothingInstalled()
	if d := f.aptCall().Dir; func() bool { _, e := os.Stat(d); return e == nil }() {
		t.Errorf("work dir %s was left behind", d)
	}
}

func TestInstallApt_SHA256MismatchAborts(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.addApt("1.0.0", strings.Repeat("0", 64))

	_, err := f.install(Request{Name: "tool"})
	if err == nil || !strings.Contains(err.Error(), "sha256 mismatch") {
		t.Fatalf("err = %v", err)
	}
	f.assertNothingInstalled()
	for _, c := range f.runner.calls {
		if c.Name == "dpkg-deb" {
			t.Fatalf("%v ran after the hash failed", c)
		}
	}
}

func TestInstallApt_SHA256Match_Installs(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.addApt("1.0.0", strings.ToUpper(sum([]byte("deb bytes 1.0.0")))+" ")

	f.mustInstall(Request{Name: "tool"})
	f.assertLinked("tool", "1.0.0", "usr/bin/tool")
}

func TestInstallApt_MalformedSHA256_RefusedBeforeRunning(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.addApt("1.0.0", "abc")

	_, err := f.install(Request{Name: "tool"})
	if err == nil || !strings.Contains(err.Error(), "64 hex") {
		t.Fatalf("err = %v", err)
	}
	if len(f.runner.calls) != 0 {
		t.Fatalf("ran %v", f.runner.calls)
	}
}

func TestInstallApt_UnsafePackage_RefusedBeforeRunning(t *testing.T) {
	t.Parallel()
	for _, pkg := range []string{"-oFoo", "a b", "a;b", "a=b", "A", "", "a\nb"} {
		t.Run(pkg, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			f.addApt("1.0.0", "")
			v := f.sw.Versions["1.0.0"]
			v.Package = pkg
			f.sw.Versions["1.0.0"] = v
			f.svc.Catalog["tool"] = f.sw

			_, err := f.install(Request{Name: "tool"})
			if err == nil || !strings.Contains(err.Error(), "invalid apt package name") {
				t.Fatalf("err = %v", err)
			}
			if len(f.runner.calls) != 0 {
				t.Fatalf("ran %v", f.runner.calls)
			}
		})
	}
}

func TestInstallApt_UnsafeVersion_RefusedBeforeRunning(t *testing.T) {
	t.Parallel()
	for _, ver := range []string{"-oFoo", "1.0 0", "1.0;x", "1.0=2"} {
		t.Run(ver, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			f.addApt("1.0.0", "")
			f.sw.Versions[ver] = f.sw.Versions["1.0.0"]
			f.svc.Catalog["tool"] = f.sw

			if _, err := f.install(Request{Name: "tool", Version: ver}); err == nil {
				t.Fatal("want error")
			}
			if len(f.runner.calls) != 0 {
				t.Fatalf("ran %v", f.runner.calls)
			}
		})
	}
}

func TestInstallApt_NoDebOrManyDebs_IsError(t *testing.T) {
	t.Parallel()
	for name, names := range map[string][]string{"none": nil, "many": {"a.deb", "b.deb"}} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			f.addApt("1.0.0", "")
			f.runner.hook = func(c verify.Cmd) (string, bool, error) {
				if c.Name != "apt-get" {
					return "", false, nil
				}
				for _, n := range names {
					if err := os.WriteFile(filepath.Join(c.Dir, n), []byte("x"), 0o644); err != nil {
						return "", true, err
					}
				}
				return "", true, nil
			}
			_, err := f.install(Request{Name: "tool"})
			if err == nil || !strings.Contains(err.Error(), "want 1") {
				t.Fatalf("err = %v", err)
			}
			f.assertNothingInstalled()
		})
	}
}

func TestInstallApt_Revoked_Refused(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.addApt("1.0.0", "")
	v := f.sw.Versions["1.0.0"]
	v.Revoked = true
	f.sw.Versions["1.0.0"] = v
	f.svc.Catalog["tool"] = f.sw

	if _, err := f.install(Request{Name: "tool", Version: "1.0.0"}); err == nil || !strings.Contains(err.Error(), "revoked") {
		t.Fatalf("err = %v", err)
	}
	if len(f.runner.calls) != 0 {
		t.Fatalf("ran %v", f.runner.calls)
	}
}

func TestInstallApt_VerifyMismatch_KeepsPreviousAndLeavesNoTmp(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.addApt("1.0.0", "")
	f.mustInstall(Request{Name: "tool"})
	f.addApt("2.0.0", "")
	f.sw.Versions["1.0.0"] = catalog.Version{Source: "apt", Package: aptPkg, Bin: []string{"usr/bin/tool"}}
	inner := f.runner.hook
	f.runner.hook = func(c verify.Cmd) (string, bool, error) {
		if c.Name == "dpkg-deb" && c.Args[0] == "-f" {
			return "9.9.9\n", true, nil
		}
		return inner(c)
	}
	f.svc.Catalog["tool"] = f.sw

	_, err := f.install(Request{Name: "tool", Version: "2.0.0"})
	if err == nil || !strings.Contains(err.Error(), "version mismatch") {
		t.Fatalf("err = %v", err)
	}
	f.assertLinked("tool", "1.0.0", "usr/bin/tool")
	if rec, _ := f.record(); rec.Version != "1.0.0" {
		t.Fatalf("record = %+v", rec)
	}
}

func TestInstallApt_CancelDuringDownload_LeavesNothing(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.addApt("1.0.0", "")
	ctx, cancel := context.WithCancel(context.Background())
	f.runner.hook = func(c verify.Cmd) (string, bool, error) {
		if c.Name == "apt-get" {
			cancel()
			return "", true, errors.New("signal: killed")
		}
		return "", false, nil
	}

	_, err := f.svc.Install(ctx, Request{Name: "tool"})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	f.assertNothingInstalled()
	if _, err := os.Stat(f.aptCall().Dir); !os.IsNotExist(err) {
		t.Errorf("work dir left behind")
	}
}

// realDpkgRunner runs everything for real except apt-get, which has no
// network here: it drops a prebuilt .deb into the work dir instead.
type realDpkgRunner struct{ deb string }

func (r realDpkgRunner) Run(ctx context.Context, c verify.Cmd) (string, error) {
	if c.Name == "apt-get" {
		b, err := os.ReadFile(r.deb)
		if err != nil {
			return "", err
		}
		return "", os.WriteFile(filepath.Join(c.Dir, "tool_1.0.0_amd64.deb"), b, 0o644)
	}
	return verify.ExecRunner{}.Run(ctx, c)
}

func TestInstallApt_RealDeb_ExtractsLinksAndWritesDesktopEntry(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("dpkg-deb"); err != nil {
		t.Skip("dpkg-deb not installed")
	}
	root := filepath.Join(t.TempDir(), "pkg")
	files := map[string]struct {
		body string
		mode os.FileMode
	}{
		"DEBIAN/control":                      {"Package: " + aptPkg + "\nVersion: 1.0.0\nArchitecture: amd64\nMaintainer: t <t@example.com>\nDescription: t\n", 0o644},
		"usr/bin/tool":                        {"#!/bin/sh\necho tool 1.0.0\n", 0o755},
		"usr/share/applications/tool.desktop": {debDesktop, 0o644},
	}
	for rel, fl := range files {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(fl.body), fl.mode); err != nil {
			t.Fatal(err)
		}
	}
	deb := filepath.Join(t.TempDir(), "tool.deb")
	if out, err := exec.Command("dpkg-deb", "--build", root, deb).CombinedOutput(); err != nil {
		t.Fatalf("dpkg-deb --build: %v: %s", err, out)
	}

	f := newFixture(t)
	f.addApt("1.0.0", "")
	f.svc.Runner = realDpkgRunner{deb: deb}

	f.mustInstall(Request{Name: "tool"})
	f.assertLinked("tool", "1.0.0", "usr/bin/tool")
	b, err := os.ReadFile(filepath.Join(f.layout.Desktop, "tool-tool.desktop"))
	if err != nil || !strings.Contains(string(b), "Exec="+f.versionDir("1.0.0")+"/usr/bin/tool") {
		t.Fatalf("desktop entry = %q, %v", b, err)
	}
}
