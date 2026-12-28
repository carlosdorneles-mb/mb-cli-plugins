package installer

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"software/internal/catalog"
	"software/internal/verify"
)

// addEnvLinks makes the package ship a helper the tool expects in TOOL_DIR.
func (f *fixture) addEnvLinks(version string) {
	f.t.Helper()
	top := "tool-" + version
	body := tarGz(f.t, map[string]string{top + "/tool.sh": "TOOL_LOADED=" + version + "\n", top + "/helper": version})
	a := catalog.Artifact{
		URL: f.serveFile(top+".tar.gz", route{body: body}), Format: "tar.gz", Init: top + "/tool.sh", SHA256: sum(body),
		EnvLinks: map[string][]string{"TOOL_DIR": {top + "/helper"}},
	}
	f.sw.Kind, f.sw.Recommended = "cli", version
	f.sw.Versions[version] = catalog.Version{Source: "github", Env: map[string]string{"TOOL_DIR": "~/.tool"}, Artifacts: map[catalog.Platform]catalog.Artifact{testPlat: a}}
	f.svc.Catalog["tool"] = f.sw
}

func TestInstall_Shell_EnvLinksFollowVersionAndKeepOwnFile(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	helper := filepath.Join(filepath.Dir(filepath.Dir(f.layout.Opt)), ".tool", "helper")
	for _, version := range []string{"1.0.0", "2.0.0"} {
		f.addEnvLinks(version)
		f.mustInstall(Request{Name: "tool"})
		f.sourceInit()
		if b, err := os.ReadFile(helper); err != nil || string(b) != version {
			t.Fatalf("helper = %q, %v, want %s", b, err, version)
		}
	}

	if err := os.Remove(helper); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(helper, []byte("mine"), 0o644); err != nil {
		t.Fatal(err)
	}
	f.sourceInit()
	if b, _ := os.ReadFile(helper); string(b) != "mine" {
		t.Fatalf("the person's own file became %q", b)
	}
}

func TestInstall_Shell_MissingInitScriptIsRepaired(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.addShell("1.0.0")
	f.mustInstall(Request{Name: "tool"})
	if err := os.Remove(f.svc.InitScript()); err != nil {
		t.Fatal(err)
	}
	if res := f.mustInstall(Request{Name: "tool"}); !res.Changed {
		t.Fatal("install left init.sh missing")
	}
	if got := f.sourceInit(); !strings.HasPrefix(got, "1.0.0 ") {
		t.Fatalf("loaded %q, want 1.0.0", got)
	}
}

// failSave makes the state unwritable once the version is being verified,
// after the lock and the first read.
func (f *fixture) failSave() {
	f.runner.hook = func(c verify.Cmd) (string, bool, error) {
		if strings.HasSuffix(c.Name, "/bin/tool") {
			if err := os.Chmod(f.layout.Data, 0o500); err != nil {
				f.t.Error(err)
			}
		}
		return "", false, nil
	}
	f.t.Cleanup(func() { _ = os.Chmod(f.layout.Data, 0o700) })
}

func TestInstall_SaveStateFails_TakesEverythingBack(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root ignores the folder mode")
	}
	t.Parallel()
	f := newFixture(t)
	link := filepath.Join(f.layout.Bin, "tool")

	f.addVersion("1.0.0", false)
	f.runner.set("tool 1.0.0")
	f.failSave()
	if _, err := f.install(Request{Name: "tool"}); err == nil || !strings.Contains(err.Error(), "save state") {
		t.Fatalf("err = %v, want save state", err)
	}
	if _, err := os.Lstat(link); !os.IsNotExist(err) {
		t.Fatalf("link left behind: %v", err)
	}

	// The folder is writable again: the same install must now go through.
	f.runner.hook = nil
	if err := os.Chmod(f.layout.Data, 0o700); err != nil {
		t.Fatal(err)
	}
	f.mustInstall(Request{Name: "tool"})
	before, err := os.Readlink(link)
	if err != nil {
		t.Fatal(err)
	}

	f.addVersion("2.0.0", false)
	f.runner.set("tool 2.0.0")
	f.failSave()
	if _, err := f.install(Request{Name: "tool", Version: "2.0.0"}); err == nil {
		t.Fatal("upgrade did not fail")
	}
	if got, _ := os.Readlink(link); got != before {
		t.Fatalf("link = %q, want it back at %q", got, before)
	}
	if _, err := os.Stat(link); err != nil {
		t.Fatalf("the old version is gone: %v", err)
	}
}

func TestInstallSystem_SameVersion_DoesNotAskForSudo(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.addSystem("deb", "1.0.0", false)
	f.mustInstall(Request{Name: "tool"})
	f.svc.CanSudo = func(context.Context) bool {
		t.Error("asked for sudo with nothing to install")
		return false
	}
	if res := f.mustInstall(Request{Name: "tool"}); res.Changed {
		t.Fatal("no-op changed something")
	}
}

func TestInstallSystem_SudoLostDuringDownload_InstallsNothing(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.addSystem("deb", "1.0.0", false)
	asked := 0
	f.svc.CanSudo = func(context.Context) bool { asked++; return asked == 1 }
	if _, err := f.install(Request{Name: "tool"}); !errors.Is(err, ErrNeedsAdmin) {
		t.Fatalf("err = %v, want ErrNeedsAdmin", err)
	}
	f.assertNoSystemInstall()
}

func TestInstallSystem_NewerOnTheSystem(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, have string
		req        Request
		wantSudo   bool
	}{
		{"update keeps what apt installed", "9.0.0", Request{Name: "tool"}, false},
		{"explicit version downgrades", "9.0.0", Request{Name: "tool", Version: "2.0.0"}, true},
		{"force downgrades", "9.0.0", Request{Name: "tool", Force: true}, true},
		{"catalog went back", "3.0.0-1", Request{Name: "tool"}, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			f.sw.Recommended = "3.0.0"
			f.addSystem("deb", "3.0.0", false)
			f.mustInstall(Request{Name: "tool"})
			f.sw.Recommended = "2.0.0"
			f.addSystem("deb", "2.0.0", false)
			base := f.runner.hook
			f.runner.hook = func(c verify.Cmd) (string, bool, error) {
				switch c.Name {
				case "dpkg-query":
					return "installed " + tc.have, true, nil
				case "dpkg":
					return "", true, nil // have is newer
				}
				return base(c)
			}

			res := f.mustInstall(tc.req)
			calls := f.sudoCalls()[1:]
			if res.Changed != tc.wantSudo || (len(calls) == 1) != tc.wantSudo {
				t.Fatalf("result = %+v, sudo = %v", res, calls)
			}
			if tc.wantSudo && !strings.Contains(strings.Join(calls[0].Args, " "), "--allow-downgrades") {
				t.Fatalf("args = %v, want --allow-downgrades", calls[0].Args)
			}
			if rec, _ := f.record(); rec.Version != "2.0.0" {
				t.Fatalf("recorded %q, want 2.0.0", rec.Version)
			}
		})
	}
}

// Docker's packages are 5:29.10.2, and the catalog says 29.11.0: with the
// epoch dpkg would call the installed one newer and no update would go in.
func TestNewerInstalled_LeavesTheEpochOut(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ version, want string }{
		{"29.11.0", "29.10.2-1"},
		{"5:29.11.0", "5:29.10.2-1"},
	} {
		f := newFixture(t)
		var compared string
		f.runner.hook = func(c verify.Cmd) (string, bool, error) {
			if c.Name == "dpkg-query" {
				return "installed 5:29.10.2-1", true, nil
			}
			compared = c.Args[1]
			return "", true, nil
		}
		if have := f.svc.newerInstalled(context.Background(), sysPkgName, tc.version); have != "5:29.10.2-1" || compared != tc.want {
			t.Errorf("%s: have = %q, compared = %q, want %q", tc.version, have, compared, tc.want)
		}
	}
}
