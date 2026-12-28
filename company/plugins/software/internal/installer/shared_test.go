package installer

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"software/internal/catalog"
	"software/internal/store"
	"software/internal/verify"
)

// sharedFixture has 1.0.0 (recommended), 0.9.0, 1.1.0 and 1.2.0 in the catalog
// and the files of native in the shared folder, with the command linked to the
// last one, as the software's own installer leaves them.
func sharedFixture(t *testing.T, native ...string) (f *fixture, dir string) {
	t.Helper()
	f = newFixture(t)
	f.svc.Runner = verify.ExecRunner{}
	f.sw.VersionsDir = "~/.local/share/tool/versions"
	dir = filepath.Join(f.layout.Share, "tool", "versions")
	for _, v := range []string{"0.9.0", "1.0.0", "1.1.0", "1.2.0"} {
		f.addVersion(v, false)
		body := []byte(script(v))
		f.setArtifact(v, catalog.Artifact{URL: f.serveFile("tool", route{body: body}), Format: "binary", Bin: []string{"tool"}, SHA256: sum(body)})
	}
	for _, v := range native {
		f.nativeUpdate(dir, v)
	}
	return f, dir
}

func script(v string) string { return "#!/bin/sh\necho tool " + v + "\n" }

func (f *fixture) nativeUpdate(dir, v string) {
	f.t.Helper()
	for _, d := range []string{dir, f.layout.Bin} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			f.t.Fatal(err)
		}
	}
	file := filepath.Join(dir, v)
	if err := os.WriteFile(file, []byte(script(v)), 0o755); err != nil {
		f.t.Fatal(err)
	}
	_ = os.Remove(f.link("tool"))
	if err := os.Symlink(file, f.link("tool")); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) adoptShared(have string) {
	f.t.Helper()
	if res, err := f.svc.AdoptFiles("tool", have); err != nil || !res.Adopted {
		f.t.Fatalf("adopt = %+v, %v", res, err)
	}
}

// assertShared checks the active version, the files in the folder and that
// nothing else was left around.
func (f *fixture) assertShared(dir, active string, files ...string) {
	f.t.Helper()
	if got, err := os.Readlink(f.link("tool")); err != nil || got != filepath.Join(dir, active) {
		f.t.Errorf("link = %s, %v, want %s", got, err, active)
	}
	if got := names(dir); !slices.Equal(got, files) {
		f.t.Errorf("versions = %v, want %v", got, files)
	}
	if got := names(filepath.Dir(dir)); !slices.Equal(got, []string{"versions"}) {
		f.t.Errorf("next to the versions: %v", got)
	}
	if got := names(f.layout.Bin); !slices.Equal(got, []string{"tool"}) {
		f.t.Errorf("left in Bin: %v", got)
	}
	if got := f.optEntries(); got != nil {
		f.t.Errorf("Opt = %v", got)
	}
}

func names(dir string) []string {
	var out []string
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out
}

func TestShared_InstallUpdateRemove(t *testing.T) {
	t.Parallel()
	f, dir := sharedFixture(t)
	f.mustInstall(Request{Name: "tool"})
	f.assertShared(dir, "1.0.0", "1.0.0")
	if res := f.mustInstall(Request{Name: "tool"}); res.Changed {
		t.Errorf("second install = %+v", res)
	}
	for _, v := range []string{"1.1.0", "1.2.0"} {
		f.recommend(v)
		if _, err := f.update("tool", false); err != nil {
			t.Fatal(err)
		}
	}
	f.assertShared(dir, "1.2.0", "1.1.0", "1.2.0")
	if res, err := f.update("tool", true); err != nil || !res[0].Changed {
		t.Errorf("forced = %+v, %v", res, err)
	}
	f.assertShared(dir, "1.2.0", "1.1.0", "1.2.0")
	rec, _ := f.record()
	if got := f.svc.NotOurs(rec); len(got) != 0 {
		t.Errorf("NotOurs = %v", got)
	}
	if _, err := f.remove("tool"); err != nil {
		t.Fatal(err)
	}
	if exists(t, f.link("tool")) || exists(t, filepath.Dir(dir)) {
		t.Error("remove left files")
	}
}

func TestShared_TakesOverTheNativeCopy(t *testing.T) {
	t.Parallel()
	f, dir := sharedFixture(t, "0.8.0", "0.9.0")
	f.adoptShared("0.9.0")
	f.assertShared(dir, "0.9.0", "0.8.0", "0.9.0")
	if _, err := f.update("tool", false); err != nil {
		t.Fatal(err)
	}
	// The versions of the other installer stay for its running sessions.
	f.assertShared(dir, "1.0.0", "0.8.0", "0.9.0", "1.0.0")
	rec, _ := f.record()
	want := []string{filepath.Join(dir, "0.8.0"), filepath.Join(dir, "0.9.0")}
	if got := f.svc.NotOurs(rec); !slices.Equal(got, want) {
		t.Errorf("NotOurs = %v, want %v", got, want)
	}
	notes := filepath.Join(dir, "notes")
	if err := os.WriteFile(notes, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := f.remove("tool"); err != nil {
		t.Fatal(err)
	}
	if got := names(dir); !slices.Equal(got, []string{"notes"}) {
		t.Errorf("after remove = %v", got)
	}
}

func TestShared_OwnUpdaterMovedIt(t *testing.T) {
	t.Parallel()
	for name, start := range map[string]func(*fixture){
		"installed by mb": func(f *fixture) { f.mustInstall(Request{Name: "tool"}) },
		"adopted":         func(f *fixture) { f.adoptShared("1.0.0") },
	} {
		var native []string
		if name == "adopted" {
			native = []string{"1.0.0"}
		}
		f, dir := sharedFixture(t, native...)
		start(f)
		f.nativeUpdate(dir, "1.1.0")
		res, err := f.update("tool", false)
		if err != nil || res[0].Changed || res[0].Reason != "the system has 1.1.0" {
			t.Errorf("%s: update = %+v, %v", name, res, err)
		}
		f.assertShared(dir, "1.1.0", "1.0.0", "1.1.0")
		// The catalog caught up with the updater: nothing to download.
		f.recommend("1.1.0")
		if res, err := f.update("tool", false); err != nil || res[0].Changed {
			t.Errorf("%s: caught up = %+v, %v", name, res, err)
		}
		if res := f.mustInstall(Request{Name: "tool", Version: "1.1.0", Pin: true}); res.Changed {
			t.Errorf("%s: pin = %+v", name, res)
		}
		if rec, _ := f.record(); !rec.Pinned || rec.Version != "1.1.0" {
			t.Errorf("%s: record = %+v", name, rec)
		}
		if res := f.mustInstall(Request{Name: "tool", Version: "0.9.0", Pin: true}); !res.Changed {
			t.Errorf("%s: older = %+v", name, res)
		}
		if got, _ := os.Readlink(f.link("tool")); got != filepath.Join(dir, "0.9.0") {
			t.Errorf("%s: link = %s", name, got)
		}
	}
}

func TestShared_FailureChangesNothing(t *testing.T) {
	t.Parallel()
	for name, native := range map[string][]string{"over a native copy": {"0.9.0"}, "first install": nil} {
		f, dir := sharedFixture(t, native...)
		if native != nil {
			f.adoptShared("0.9.0")
		}
		// The state file cannot be written once the download was checked.
		f.svc.Runner = hookRunner{func(c verify.Cmd) {
			if strings.Contains(c.Name, ".staging-") {
				_ = os.Chmod(f.layout.Data, 0o500)
			}
		}}
		t.Cleanup(func() { _ = os.Chmod(f.layout.Data, 0o700) })
		if _, err := f.install(Request{Name: "tool"}); err == nil {
			t.Fatalf("%s: no error", name)
		}
		if native != nil {
			f.assertShared(dir, "0.9.0", "0.9.0")
		} else if exists(t, f.link("tool")) || exists(t, filepath.Dir(dir)) {
			t.Errorf("%s: left files", name)
		}
	}
}

func TestShared_MovesTheCopyUnderOpt(t *testing.T) {
	t.Parallel()
	f, dir := sharedFixture(t)
	f.sw.VersionsDir = ""
	f.svc.Catalog["tool"] = f.sw
	f.mustInstall(Request{Name: "tool"})
	f.assertLinked("tool", "1.0.0", "tool")
	f.sw.VersionsDir = "~/.local/share/tool/versions"
	f.svc.Catalog["tool"] = f.sw
	if _, err := f.update("tool", false); err != nil {
		t.Fatal(err)
	}
	f.assertShared(dir, "1.0.0", "1.0.0")
}

func TestShared_OtherLinksStay(t *testing.T) {
	t.Parallel()
	f, dir := sharedFixture(t, "0.9.0")
	elsewhere := filepath.Join(f.layout.Share, "0.9.0")
	if err := os.Rename(filepath.Join(dir, "0.9.0"), elsewhere); err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(f.link("tool"))
	if err := os.Symlink(elsewhere, f.link("tool")); err != nil {
		t.Fatal(err)
	}
	if got := f.svc.LooseFiles("tool"); got != nil {
		t.Errorf("LooseFiles = %v", got)
	}
	if _, err := f.install(Request{Name: "tool"}); err == nil {
		t.Error("install went over the link")
	}
}

// The state file is plain JSON: it must not turn remove into a way to delete
// files of another folder.
func TestShared_RemoveRefusesAnotherFolder(t *testing.T) {
	t.Parallel()
	for _, gone := range []bool{false, true} {
		f, _ := sharedFixture(t, "1.0.0")
		f.adoptShared("1.0.0")
		if gone {
			delete(f.svc.Catalog, "tool")
		}
		other := filepath.Join(f.layout.Share, "2.0.0")
		if err := os.WriteFile(other, nil, 0o644); err != nil {
			t.Fatal(err)
		}
		dirs := []string{f.layout.Share, "/", "tool/versions", f.layout.Share + "/tool/../../x/y"}
		if !gone {
			dirs = append(dirs, filepath.Join(f.layout.Share, "other", "versions"))
		}
		for _, d := range dirs {
			f.editRecord("tool", func(r *store.Record) { r.VersionsDir = d })
			if _, err := f.remove("tool"); err == nil || !strings.Contains(err.Error(), "refusing") {
				t.Errorf("%s: err = %v", d, err)
			}
		}
		if !exists(t, other) || !exists(t, f.link("tool")) {
			t.Error("something was deleted")
		}
	}
}
