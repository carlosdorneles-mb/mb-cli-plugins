package installer

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"software/internal/catalog"
	"software/internal/store"
	"software/internal/verify"
)

// addShell adds a version whose init script exports the version,
// loaded with TOOL_DIR under the home.
func (f *fixture) addShell(version string) {
	f.t.Helper()
	body := tarGz(f.t, map[string]string{"tool-" + version + "/tool.sh": "TOOL_LOADED=" + version + "\n"})
	a := catalog.Artifact{URL: f.serveFile("tool-"+version+".tar.gz", route{body: body}), Format: "tar.gz", Init: "tool-" + version + "/tool.sh", SHA256: sum(body)}
	f.sw.Kind = "cli"
	f.sw.Versions[version] = catalog.Version{Source: "github", Env: map[string]string{"TOOL_DIR": "~/.tool"}, Artifacts: map[catalog.Platform]catalog.Artifact{testPlat: a}}
	f.svc.Catalog["tool"] = f.sw
}

// sourceInit runs a POSIX shell that loads init.sh the way the rc line does.
func (f *fixture) sourceInit() string {
	f.t.Helper()
	home := filepath.Dir(filepath.Dir(f.layout.Opt))
	// A shell on purpose: what is under test is the script the rc line sources.
	cmd := exec.Command("sh", "-c", f.svc.InitLine()+`; echo "$TOOL_LOADED $TOOL_DIR"`)
	cmd.Env = []string{"HOME=" + home, "PATH=" + os.Getenv("PATH")}
	out, err := cmd.Output()
	if err != nil {
		f.t.Fatalf("sh: %v", err)
	}
	return strings.TrimSpace(string(out))
}

func TestInstall_Shell_LoadsCurrentVersionAndRemoveUnloads(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.addShell("1.0.0")
	f.mustInstall(Request{Name: "tool"})
	home := filepath.Dir(filepath.Dir(f.layout.Opt))
	if got, want := f.sourceInit(), "1.0.0 "+home+"/.tool"; got != want {
		t.Fatalf("loaded %q, want %q", got, want)
	}

	f.addShell("2.0.0")
	f.sw.Recommended = "2.0.0"
	f.svc.Catalog["tool"] = f.sw
	f.mustInstall(Request{Name: "tool"})
	if got := f.sourceInit(); !strings.HasPrefix(got, "2.0.0 ") {
		t.Fatalf("after update loaded %q, want 2.0.0", got)
	}

	if _, err := f.remove("tool"); err != nil {
		t.Fatal(err)
	}
	if got := f.sourceInit(); got != "" {
		t.Fatalf("after remove loaded %q, want nothing", got)
	}
}

func TestInstall_Shell_DeletedScriptIsRepaired(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.addShell("1.0.0")
	f.mustInstall(Request{Name: "tool"})
	rec, _ := f.record()
	if err := os.Remove(rec.Init); err != nil {
		t.Fatal(err)
	}

	if res := f.mustInstall(Request{Name: "tool"}); !res.Changed {
		t.Fatal("install of a broken shell setup changed nothing")
	}
	if got := f.sourceInit(); !strings.HasPrefix(got, "1.0.0 ") {
		t.Fatalf("loaded %q, want 1.0.0", got)
	}
}

// addUV adds a uv version; the fake uv writes venv/bin/tool and the fake
// verify reports the version.
func (f *fixture) addUV(version string) {
	f.sw.Versions[version] = catalog.Version{Source: "uv", Package: "tool-pkg", Bin: []string{"tool"}, Verify: &catalog.Verify{Type: "command", Bin: "tool"}}
	f.svc.Catalog["tool"] = f.sw
	f.svc.LookPath = func(string) (string, error) { return "/fake/uv", nil }
	f.runner.hook = func(c verify.Cmd) (string, bool, error) {
		switch {
		case c.Name == "/fake/uv" && c.Args[0] == "pip":
			bin := filepath.Join(c.Args[len(c.Args)-2], "bin")
			if err := os.MkdirAll(bin, 0o755); err != nil {
				return "", true, err
			}
			return "", true, os.WriteFile(filepath.Join(bin, "tool"), []byte("#!/bin/sh\n"), 0o755)
		case c.Name == "/fake/uv":
			return "", true, nil
		case strings.HasSuffix(c.Name, "/venv/bin/tool"):
			return "tool " + version + "\n", true, nil
		}
		return "", false, nil
	}
}

func TestInstall_UV_BuildsEnvironmentAndLinksBin(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.addUV("1.0.0")

	f.mustInstall(Request{Name: "tool"})

	var uvArgs []string
	for _, c := range f.runner.calls {
		if c.Name == "/fake/uv" {
			uvArgs = append(uvArgs, strings.Join(c.Args, " "))
		}
	}
	if len(uvArgs) != 2 || !strings.Contains(uvArgs[0], "--relocatable") || !strings.HasSuffix(uvArgs[1], "tool-pkg==1.0.0") ||
		!strings.Contains(uvArgs[0], "--no-config") || !strings.Contains(uvArgs[1], "--no-config") {
		t.Fatalf("uv calls = %q", uvArgs)
	}
	link := filepath.Join(f.layout.Bin, "tool")
	if got, err := os.Readlink(link); err != nil || got != filepath.Join(f.layout.Opt, "tool", "1.0.0", "venv", "bin", "tool") {
		t.Fatalf("link = %q, %v", got, err)
	}
}

// Right after uv is installed as a companion, ~/.local/bin may not be on PATH.
func TestInstall_UV_UsesTheLinkedUV(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.addUV("1.0.0")
	f.svc.LookPath = func(string) (string, error) { return "", exec.ErrNotFound }
	st, err := f.layout.LoadState()
	if err != nil {
		t.Fatal(err)
	}
	st.Records["uv"] = store.Record{Name: "uv", Version: "1", Links: []string{"/fake/uv"}}
	if err := f.layout.SaveState(st); err != nil {
		t.Fatal(err)
	}
	f.mustInstall(Request{Name: "tool"})
}

func TestInstall_UV_MissingUVInstallsNothing(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.addUV("1.0.0")
	f.svc.LookPath = func(string) (string, error) { return "", exec.ErrNotFound }

	if _, err := f.install(Request{Name: "tool"}); err == nil || !strings.Contains(err.Error(), "mb software install uv") {
		t.Fatalf("err = %v, want the hint to install uv", err)
	}
	if _, ok := f.record(); ok {
		t.Fatal("state recorded a failed install")
	}
}
