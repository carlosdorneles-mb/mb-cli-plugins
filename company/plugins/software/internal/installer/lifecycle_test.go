package installer

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"software/internal/catalog"
	"software/internal/store"
	"software/internal/verify"
)

func (f *fixture) update(name string, force bool) ([]Result, error) {
	f.t.Helper()
	return f.svc.Update(context.Background(), name, force, UpdateHooks{})
}

func (f *fixture) remove(name string) (Result, error) {
	f.t.Helper()
	return f.svc.Remove(context.Background(), name)
}

// editRecord rewrites the state file, as a person or a script could.
func (f *fixture) editRecord(name string, edit func(*store.Record)) {
	f.t.Helper()
	st, err := f.layout.LoadState()
	if err != nil {
		f.t.Fatal(err)
	}
	r := st.Records[name]
	edit(&r)
	st.Records[name] = r
	if err := f.layout.SaveState(st); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) putRecord(r store.Record) {
	f.t.Helper()
	f.editRecord(r.Name, func(old *store.Record) { *old = r })
}

func exists(t *testing.T, p string) bool {
	t.Helper()
	_, err := os.Lstat(p)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	return err == nil
}

// twoVersions sets up 0.9.0 and the recommended 1.0.0.
func twoVersions(t *testing.T) *fixture {
	f := newFixture(t)
	f.addVersion("1.0.0", true)
	f.addVersion("0.9.0", true)
	return f
}

func TestUpdate_UpToDate_IsNoop(t *testing.T) {
	t.Parallel()
	f := twoVersions(t)
	f.mustInstall(Request{Name: "tool"})

	for _, name := range []string{"tool", ""} {
		res, err := f.update(name, false)
		if err != nil {
			t.Fatal(err)
		}
		if len(res) != 1 || res[0].Changed || res[0].Skipped || res[0].Version != "1.0.0" || res[0].Name != "tool" {
			t.Fatalf("update(%q) = %+v", name, res)
		}
	}
	if n := f.hits.Load(); n != 1 {
		t.Fatalf("downloads = %d, want 1", n)
	}
}

func TestUpdate_UpToDate_RepairsDrift(t *testing.T) {
	t.Parallel()
	f := twoVersions(t)
	f.mustInstall(Request{Name: "tool"})
	if err := os.Remove(f.link("tool")); err != nil {
		t.Fatal(err)
	}
	res, err := f.update("tool", false)
	if err != nil || len(res) != 1 || !res[0].Changed {
		t.Fatalf("update = %+v, %v; want the deleted link repaired", res, err)
	}
	f.assertLinked("tool", "1.0.0", "bin/tool")
}

func TestUpdate_SkipsPinnedAndSaysSo(t *testing.T) {
	t.Parallel()
	f := twoVersions(t)
	f.mustInstall(Request{Name: "tool", Version: "0.9.0", Pin: true})

	res, err := f.update("", false)
	if err != nil {
		t.Fatal(err)
	}
	if len(res) != 1 || !res[0].Skipped || res[0].Changed || res[0].Reason != "pinned to 0.9.0" || res[0].Version != "0.9.0" {
		t.Fatalf("update = %+v", res)
	}
	f.assertLinked("tool", "0.9.0", "bin/tool")
	if rec, _ := f.record(); !rec.Pinned || rec.Version != "0.9.0" {
		t.Fatalf("record = %+v", rec)
	}
	if n := f.hits.Load(); n != 1 {
		t.Fatalf("downloads = %d, want 1", n)
	}
}

func TestUpdate_MovesToRecommended_ClearsNothingElse(t *testing.T) {
	t.Parallel()
	f := twoVersions(t)
	f.mustInstall(Request{Name: "tool", Version: "0.9.0"})
	before, _ := f.record()

	res, err := f.update("tool", false)
	if err != nil {
		t.Fatal(err)
	}
	if len(res) != 1 || !res[0].Changed || res[0].From != "0.9.0" || res[0].Version != "1.0.0" || res[0].Reason != "" {
		t.Fatalf("update = %+v", res)
	}
	f.assertLinked("tool", "1.0.0", "bin/tool")
	after, _ := f.record()
	want := before
	want.Version, want.Previous = "1.0.0", "0.9.0"
	if !slices.Equal(after.Links, want.Links) || after.Version != want.Version || after.Previous != want.Previous ||
		after.Pinned || after.Scope != want.Scope || after.Source != want.Source || after.App != want.App {
		t.Fatalf("record = %+v, want %+v", after, want)
	}
}

func TestUpdateForce_ReinstallsPinnedAtRecommended(t *testing.T) {
	t.Parallel()
	f := twoVersions(t)
	f.mustInstall(Request{Name: "tool", Version: "0.9.0", Pin: true})

	res, err := f.update("", true)
	if err != nil {
		t.Fatal(err)
	}
	if len(res) != 1 || !res[0].Changed || res[0].Version != "1.0.0" || res[0].From != "0.9.0" || res[0].Reason != "unpinned" {
		t.Fatalf("update = %+v", res)
	}
	f.assertLinked("tool", "1.0.0", "bin/tool")
	if rec, _ := f.record(); rec.Pinned {
		t.Fatal("force left the record pinned")
	}

	// At the recommended version, --force still downloads again.
	res, err = f.update("tool", true)
	if err != nil || len(res) != 1 || !res[0].Changed || res[0].From != "1.0.0" {
		t.Fatalf("second forced update = %+v, %v", res, err)
	}
	if n := f.hits.Load(); n != 3 {
		t.Fatalf("downloads = %d, want 3", n)
	}
}

func TestUpdate_NamedButNotInstalled_IsError(t *testing.T) {
	t.Parallel()
	f := twoVersions(t)
	res, err := f.update("tool", false)
	if err == nil || err.Error() != "tool is not installed" || len(res) != 0 {
		t.Fatalf("update = %+v, %v", res, err)
	}
	if _, err := f.update("../x", false); err == nil || !strings.Contains(err.Error(), "invalid software name") {
		t.Fatalf("path-like name: err = %v", err)
	}
	if n := f.hits.Load(); n != 0 {
		t.Fatalf("downloads = %d", n)
	}
}

func TestUpdate_NothingInstalled_NoResults(t *testing.T) {
	t.Parallel()
	f := twoVersions(t)
	res, err := f.update("", false)
	if err != nil || len(res) != 0 {
		t.Fatalf("update = %+v, %v", res, err)
	}
}

func TestUpdate_AllContinuesAfterOneFailure(t *testing.T) {
	t.Parallel()
	f := twoVersions(t)
	f.mustInstall(Request{Name: "tool", Version: "0.9.0"})
	// "aaa" sorts first and its download is gone, so it fails before tool.
	broken := catalog.Version{Source: "github", Artifacts: map[catalog.Platform]catalog.Artifact{
		testPlat: {URL: f.srv.URL + "/missing.tar.gz", Format: "tar.gz", Bin: []string{"bin/aaa"}, SHA256: strings.Repeat("0", 64)},
	}}
	f.svc.Catalog["aaa"] = catalog.Software{Name: "aaa", Kind: "cli", Recommended: "2.0", Versions: map[string]catalog.Version{"2.0": broken}}
	f.putRecord(store.Record{Name: "aaa", Version: "1.0", Scope: "user", Source: "github"})

	res, err := f.update("", false)
	if err == nil || !strings.Contains(err.Error(), "aaa") {
		t.Fatalf("err = %v, want the aaa failure", err)
	}
	if len(res) != 1 || res[0].Name != "tool" || !res[0].Changed || res[0].Version != "1.0.0" {
		t.Fatalf("results = %+v, want tool updated after aaa failed", res)
	}
	f.assertLinked("tool", "1.0.0", "bin/tool")
}

func TestUpdate_PinnedButRevoked_MovesToRecommended(t *testing.T) {
	t.Parallel()
	f := twoVersions(t)
	f.mustInstall(Request{Name: "tool", Version: "0.9.0", Pin: true})
	v := f.sw.Versions["0.9.0"]
	v.Revoked = true
	f.sw.Versions["0.9.0"] = v

	res, err := f.update("", false)
	if err != nil {
		t.Fatal(err)
	}
	if len(res) != 1 || !res[0].Changed || res[0].Version != "1.0.0" || !strings.Contains(res[0].Reason, "0.9.0 was revoked") {
		t.Fatalf("update = %+v", res)
	}
	if rec, _ := f.record(); rec.Pinned || rec.Version != "1.0.0" {
		t.Fatalf("record = %+v", rec)
	}
}

func TestUpdate_NotInCatalog_SkippedOrNamedError(t *testing.T) {
	t.Parallel()
	f := twoVersions(t)
	f.mustInstall(Request{Name: "tool"})
	f.putRecord(store.Record{Name: "ghost", Version: "1.0", Scope: "user", Source: "github"})

	res, err := f.update("", false)
	if err != nil {
		t.Fatal(err)
	}
	if len(res) != 2 || res[0].Name != "ghost" || !res[0].Skipped || res[0].Reason != "not in catalog" || res[1].Name != "tool" {
		t.Fatalf("update = %+v", res)
	}
	if _, err := f.update("ghost", false); err == nil || err.Error() != "ghost is not in the catalog" {
		t.Fatalf("named: err = %v", err)
	}
}

func TestInstall_SameVersion_KeepsPinAndReportsNewPin(t *testing.T) {
	t.Parallel()
	f := twoVersions(t)
	f.mustInstall(Request{Name: "tool", Version: "1.0.0", Pin: true})

	// A plain install of the version already installed leaves the pin alone.
	res := f.mustInstall(Request{Name: "tool"})
	if res.Changed || res.Reason != "" {
		t.Fatalf("plain repeat = %+v", res)
	}
	if rec, _ := f.record(); !rec.Pinned {
		t.Fatal("plain install at the installed version unpinned it")
	}

	g := twoVersions(t)
	g.mustInstall(Request{Name: "tool"})
	res = g.mustInstall(Request{Name: "tool", Version: "1.0.0", Pin: true})
	if res.Changed || res.Reason != "now pinned" {
		t.Fatalf("pinning repeat = %+v", res)
	}
	if rec, _ := g.record(); !rec.Pinned {
		t.Fatal("explicit version did not pin")
	}
}

func TestInstall_PlainOverPinned_ReportsUnpinned(t *testing.T) {
	t.Parallel()
	f := twoVersions(t)
	f.mustInstall(Request{Name: "tool", Version: "0.9.0", Pin: true})
	res := f.mustInstall(Request{Name: "tool"})
	if !res.Changed || res.Version != "1.0.0" || res.Reason != "unpinned" {
		t.Fatalf("result = %+v", res)
	}
}

func TestInstallBrew_SameVersion_KeepsPin(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.addBrew("1.0.0", brewFormula+" 1.0.0\n")
	f.mustInstall(Request{Name: "tool", Version: "1.0.0", Pin: true})
	if res := f.mustInstall(Request{Name: "tool"}); res.Changed || res.Reason != "" {
		t.Fatalf("plain repeat = %+v", res)
	}
	if rec, _ := f.record(); !rec.Pinned {
		t.Fatal("plain brew install unpinned")
	}
}

func TestInstallSystem_SameVersion_KeepsPin(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.addSystem("deb", "1.0.0", false)
	f.mustInstall(Request{Name: "tool"})
	if res := f.mustInstall(Request{Name: "tool", Version: "1.0.0", Pin: true}); res.Changed || res.Reason != "now pinned" {
		t.Fatalf("pinning repeat = %+v", res)
	}
	if res := f.mustInstall(Request{Name: "tool"}); res.Changed || res.Reason != "" {
		t.Fatalf("plain repeat = %+v", res)
	}
	if rec, _ := f.record(); !rec.Pinned {
		t.Fatal("plain system install unpinned")
	}
}

func TestInstall_UserOverSystemRecord_Refused(t *testing.T) {
	t.Parallel()
	f := twoVersions(t)
	f.putRecord(store.Record{Name: "tool", Version: "0.5", Scope: "system", Source: "url", Format: "deb", Package: "tool-pkg"})

	_, err := f.install(Request{Name: "tool"})
	if err == nil || !strings.Contains(err.Error(), "remove it first") {
		t.Fatalf("err = %v", err)
	}
	if rec, _ := f.record(); rec.Scope != "system" || rec.Package != "tool-pkg" {
		t.Fatalf("system record overwritten: %+v", rec)
	}
	if n := f.hits.Load(); n != 0 {
		t.Fatalf("downloads = %d", n)
	}
}

func TestRemove_DeletesLinksDirsDesktopAndRecord(t *testing.T) {
	t.Parallel()
	t.Run("deb with desktop entry", func(t *testing.T) {
		t.Parallel()
		f := newFixture(t)
		f.addDeb("1.0.0", "tool.desktop", true)
		f.mustInstall(Request{Name: "tool"})
		desk := filepath.Join(f.layout.Desktop, "tool-tool.desktop")
		if !exists(t, desk) || !exists(t, f.link("tool")) {
			t.Fatal("install did not create the entry and link")
		}

		res, err := f.remove("tool")
		if err != nil {
			t.Fatal(err)
		}
		if !res.Changed || res.Name != "tool" || res.Version != "1.0.0" {
			t.Fatalf("result = %+v", res)
		}
		for _, p := range []string{desk, f.link("tool"), filepath.Join(f.layout.Opt, "tool")} {
			if exists(t, p) {
				t.Errorf("%s still exists", p)
			}
		}
		if _, ok := f.record(); ok {
			t.Fatal("record kept")
		}
	})
	t.Run("dmg app", func(t *testing.T) {
		t.Parallel()
		f := newFixture(t)
		f.addDmg("1.0.0", "1.0.0")
		f.mustInstall(Request{Name: "tool"})
		app := filepath.Join(f.layout.Apps, "Tool.app")
		if !exists(t, app) {
			t.Fatal("install did not place the app")
		}
		if _, err := f.remove("tool"); err != nil {
			t.Fatal(err)
		}
		if exists(t, app) || exists(t, filepath.Join(f.layout.Opt, "tool")) {
			t.Fatal("app or opt folder left behind")
		}
		if !exists(t, f.layout.Apps) {
			t.Fatal("the Applications folder itself was removed")
		}
		if _, ok := f.record(); ok {
			t.Fatal("record kept")
		}
	})
	t.Run("apt", func(t *testing.T) {
		t.Parallel()
		f := newFixture(t)
		f.addApt("1.0.0", "")
		f.mustInstall(Request{Name: "tool"})
		if _, err := f.remove("tool"); err != nil {
			t.Fatal(err)
		}
		if exists(t, f.link("tool")) || exists(t, filepath.Join(f.layout.Opt, "tool")) {
			t.Fatal("link or opt folder left behind")
		}
		for _, c := range f.runner.calls {
			if c.Name == "sudo" || c.Name == "apt-get" && c.Args[0] != "download" {
				t.Fatalf("user-scope apt remove ran %v", c)
			}
		}
	})
}

func TestRemove_NotInstalled_IsError(t *testing.T) {
	t.Parallel()
	f := twoVersions(t)
	for _, bad := range []string{"../x", "a/b", ""} {
		if _, err := f.remove(bad); err == nil || !strings.Contains(err.Error(), "invalid software name") {
			t.Fatalf("remove(%q): err = %v", bad, err)
		}
	}
	if exists(t, f.layout.Data) {
		t.Fatal("a refused name reached the data folder")
	}
	if _, err := f.remove("tool"); err == nil || err.Error() != "tool is not installed" {
		t.Fatalf("err = %v", err)
	}
}

func TestRemove_NeverDeletesForeignFileInBin(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		place func(f *fixture, dest string) error
	}{
		{"regular file", func(_ *fixture, dest string) error { return os.WriteFile(dest, []byte("mine"), 0o755) }},
		{"symlink elsewhere", func(f *fixture, dest string) error {
			target := filepath.Join(f.t.TempDir(), "mine")
			if err := os.WriteFile(target, []byte("mine"), 0o755); err != nil {
				return err
			}
			return os.Symlink(target, dest)
		}},
		{"symlink into another software", func(f *fixture, dest string) error {
			return os.Symlink(filepath.Join(f.layout.Opt, "other", "1", "tool"), dest)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := twoVersions(t)
			f.mustInstall(Request{Name: "tool"})
			dest := f.link("tool")
			if err := os.Remove(dest); err != nil {
				t.Fatal(err)
			}
			if err := tt.place(f, dest); err != nil {
				t.Fatal(err)
			}
			before, _ := os.Readlink(dest)

			if _, err := f.remove("tool"); err != nil {
				t.Fatal(err)
			}
			if !exists(t, dest) {
				t.Fatal("foreign file in Bin deleted")
			}
			if after, _ := os.Readlink(dest); after != before {
				t.Fatalf("foreign link changed: %q -> %q", before, after)
			}
			if _, ok := f.record(); ok {
				t.Fatal("record kept")
			}
		})
	}
}

func TestRemove_TamperedRecordPaths_Refused(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		edit func(f *fixture, victim string) func(*store.Record)
	}{
		{"app outside Applications", func(_ *fixture, victim string) func(*store.Record) {
			return func(r *store.Record) { r.App = victim }
		}},
		{"app escaping with ..", func(f *fixture, victim string) func(*store.Record) {
			return func(r *store.Record) { r.App = filepath.Join(f.layout.Apps, "..", "victim.app") }
		}},
		{"app that is the Applications folder", func(f *fixture, _ string) func(*store.Record) {
			return func(r *store.Record) { r.App = f.layout.Apps }
		}},
		{"desktop entry outside its folder", func(_ *fixture, victim string) func(*store.Record) {
			return func(r *store.Record) { r.Desktop = []string{victim} }
		}},
		{"desktop entry of another software", func(f *fixture, _ string) func(*store.Record) {
			return func(r *store.Record) { r.Desktop = []string{filepath.Join(f.layout.Desktop, "other-x.desktop")} }
		}},
		{"link outside Bin", func(_ *fixture, victim string) func(*store.Record) {
			return func(r *store.Record) { r.Links = []string{victim} }
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := twoVersions(t)
			f.mustInstall(Request{Name: "tool"})
			victim := filepath.Join(filepath.Dir(f.layout.Apps), "victim.app")
			if err := os.MkdirAll(victim, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(f.layout.Apps, 0o755); err != nil {
				t.Fatal(err)
			}
			other := filepath.Join(f.layout.Desktop, "other-x.desktop")
			if err := os.MkdirAll(f.layout.Desktop, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(other, []byte("x"), 0o644); err != nil {
				t.Fatal(err)
			}
			f.editRecord("tool", tt.edit(f, victim))

			if _, err := f.remove("tool"); err == nil {
				t.Fatal("tampered record accepted")
			}
			for _, p := range []string{victim, other, f.layout.Apps, f.link("tool"), f.versionDir("1.0.0")} {
				if !exists(t, p) {
					t.Errorf("%s deleted by a refused remove", p)
				}
			}
			if _, ok := f.record(); !ok {
				t.Fatal("record dropped by a refused remove")
			}
		})
	}
}

func TestRemove_FilesAlreadyGone_IsIdempotent(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.addDeb("1.0.0", "tool.desktop", true)
	f.mustInstall(Request{Name: "tool"})
	for _, p := range []string{f.link("tool"), filepath.Join(f.layout.Desktop, "tool-tool.desktop")} {
		if err := os.Remove(p); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.RemoveAll(filepath.Join(f.layout.Opt, "tool")); err != nil {
		t.Fatal(err)
	}
	f.editRecord("tool", func(r *store.Record) { r.App = filepath.Join(f.layout.Apps, "Gone.app") })

	if _, err := f.remove("tool"); err != nil {
		t.Fatal(err)
	}
	if _, ok := f.record(); ok {
		t.Fatal("record kept")
	}
	if _, err := f.remove("tool"); err == nil || err.Error() != "tool is not installed" {
		t.Fatalf("second remove: err = %v", err)
	}
}

func TestRemove_SystemPkg_KeepsRecord(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.svc.CanSudo = func(context.Context) bool { return true }
	f.putRecord(store.Record{Name: "tool", Version: "1.0.0", Scope: "system", Source: "url", Format: "pkg"})

	_, err := f.remove("tool")
	if err == nil || err.Error() != "tool was installed from a .pkg and must be removed manually" {
		t.Fatalf("err = %v", err)
	}
	if _, ok := f.record(); !ok {
		t.Fatal("record dropped for a .pkg that is still installed")
	}
	if len(f.runner.calls) != 0 {
		t.Fatalf("ran %v", f.runner.calls)
	}
}

func TestRemove_SystemDeb_RunsDpkgRemove(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.svc.CanSudo = func(context.Context) bool { return true }
	f.putRecord(store.Record{Name: "tool", Version: "1.0.0", Scope: "system", Source: "url", Format: "deb", Package: "tool-pkg"})

	res, err := f.remove("tool")
	if err != nil || !res.Changed {
		t.Fatalf("remove = %+v, %v", res, err)
	}
	calls := f.sudoCalls()
	if len(calls) != 1 || strings.Join(calls[0].Args, " ") != "-n dpkg -r tool-pkg" {
		t.Fatalf("sudo calls = %v", calls)
	}
	if _, ok := f.record(); ok {
		t.Fatal("record kept")
	}
}

func TestRemove_SystemDebFails_KeepsRecord(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.svc.CanSudo = func(context.Context) bool { return false }
	f.putRecord(store.Record{Name: "tool", Version: "1.0.0", Scope: "system", Source: "url", Format: "deb", Package: "tool-pkg"})
	if _, err := f.remove("tool"); !errors.Is(err, ErrNeedsAdmin) {
		t.Fatalf("err = %v", err)
	}
	if _, ok := f.record(); !ok {
		t.Fatal("record dropped after a failed remove")
	}
}

func TestRemove_BrewPreexisting_ForgetsOnly(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.addBrewPre("1.0.0", brewFormula+" 1.0.0\n")
	f.mustInstall(Request{Name: "tool"})
	if rec, _ := f.record(); !rec.Preexisting || rec.Formula != brewFormula {
		t.Fatalf("record = %+v, want Preexisting with the formula", rec)
	}

	res, err := f.remove("tool")
	if err != nil {
		t.Fatal(err)
	}
	if res.Changed || res.Reason != "formula left in place" {
		t.Fatalf("result = %+v", res)
	}
	f.assertNoUninstall()
	if _, ok := f.record(); ok {
		t.Fatal("record kept")
	}
}

func TestRemove_BrewOurs_Uninstalls(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.addBrew("1.0.0", brewFormula+" 1.0.0\n")
	f.mustInstall(Request{Name: "tool"})
	// A forced reinstall finds the formula present, but it is still ours.
	f.mustInstall(Request{Name: "tool", Force: true})
	if rec, _ := f.record(); rec.Preexisting {
		t.Fatalf("record = %+v, our own formula marked preexisting", rec)
	}

	res, err := f.remove("tool")
	if err != nil || !res.Changed {
		t.Fatalf("remove = %+v, %v", res, err)
	}
	last := f.runner.last()
	if got := strings.Join(append([]string{last.Name}, last.Args...), " "); got != "brew uninstall "+brewFormula {
		t.Fatalf("last call = %q", got)
	}
	if !slices.Contains(last.Env, "HOMEBREW_NO_AUTO_UPDATE=1") {
		t.Fatalf("uninstall env = %v", last.Env)
	}
	if _, ok := f.record(); ok {
		t.Fatal("record kept")
	}
}

func TestRemove_BrewUninstallFails_KeepsRecord(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.addBrew("1.0.0", brewFormula+" 1.0.0\n")
	f.mustInstall(Request{Name: "tool"})
	inner := f.runner.hook
	f.runner.hook = func(c verify.Cmd) (string, bool, error) {
		if c.Name == "brew" && c.Args[0] == "uninstall" {
			return "", true, errors.New("brew exploded")
		}
		return inner(c)
	}
	if _, err := f.remove("tool"); err == nil || !strings.Contains(err.Error(), "brew exploded") {
		t.Fatalf("err = %v", err)
	}
	if _, ok := f.record(); !ok {
		t.Fatal("record dropped after a failed uninstall")
	}
}

func TestRemove_BrewAlreadyUninstalled_Forgets(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.addBrew("1.0.0", brewFormula+" 1.0.0\n")
	f.mustInstall(Request{Name: "tool"})
	inner := f.runner.hook
	f.runner.hook = func(c verify.Cmd) (string, bool, error) {
		if c.Name == "brew" && c.Args[0] == "uninstall" {
			return "", true, errors.New("Error: No such keg: /opt/homebrew/Cellar/" + brewFormula)
		}
		return inner(c)
	}
	if _, err := f.remove("tool"); err != nil {
		t.Fatal(err)
	}
	if _, ok := f.record(); ok {
		t.Fatal("record kept")
	}
}

func TestRemove_BrewUnsafeRecordedFormula_Refused(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.addBrew("1.0.0", brewFormula+" 1.0.0\n")
	f.putRecord(store.Record{Name: "tool", Version: "1.0.0", Scope: "user", Source: "brew", Formula: "--force"})
	if _, err := f.remove("tool"); err == nil {
		t.Fatal("unsafe formula accepted")
	}
	if len(f.runner.calls) != 0 {
		t.Fatalf("ran %v", f.brewArgs())
	}
}

func TestRemove_WhileLocked_ErrLockedAndNothingChanges(t *testing.T) {
	t.Parallel()
	f := twoVersions(t)
	f.mustInstall(Request{Name: "tool"})
	unlock, err := f.layout.Lock()
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()

	if _, err := f.remove("tool"); !errors.Is(err, store.ErrLocked) {
		t.Fatalf("err = %v, want ErrLocked", err)
	}
	f.assertLinked("tool", "1.0.0", "bin/tool")
	if _, ok := f.record(); !ok {
		t.Fatal("record dropped while locked")
	}
}
