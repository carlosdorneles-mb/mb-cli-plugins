package installer

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"software/internal/catalog"
	"software/internal/store"
	"software/internal/verify"
)

// addDmg adds a dmg version. The fake ditto writes a marker holding the
// version of the image hdiutil last attached, and the fake defaults reports
// plistVer.
func (f *fixture) addDmg(version, plistVer string) {
	body := []byte("dmg bytes " + version)
	a := catalog.Artifact{URL: f.serveFile("tool-"+version+".dmg", route{body: body}), Format: "dmg", App: "Tool", SHA256: sum(body)}
	v := catalog.Version{Source: "url", Artifacts: map[catalog.Platform]catalog.Artifact{testPlat: a}, Verify: &catalog.Verify{Type: "plist"}}
	f.sw.Versions[version] = v
	f.svc.Catalog["tool"] = f.sw
	f.runner.hook = func(c verify.Cmd) (string, bool, error) {
		switch c.Name {
		case "hdiutil":
			if c.Args[0] == "attach" {
				b, _ := os.ReadFile(c.Args[len(c.Args)-1])
				f.attached = strings.TrimPrefix(string(b), "dmg bytes ")
			}
			return "", true, nil
		case "ditto":
			if err := os.MkdirAll(filepath.Join(c.Args[1], "Contents"), 0o755); err != nil {
				f.t.Error(err)
			}
			if err := os.WriteFile(filepath.Join(c.Args[1], "Contents", "MARK"), []byte(f.attached), 0o644); err != nil {
				f.t.Error(err)
			}
			return "", true, nil
		case "defaults":
			return f.plistVer + "\n", true, nil
		}
		return "", false, nil
	}
	f.plistVer = plistVer
}

func (f *fixture) appMark(dir string) string {
	f.t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, "Tool.app", "Contents", "MARK"))
	if err != nil {
		f.t.Fatal(err)
	}
	return string(b)
}

func TestInstall_DmgApp_VerifiesPlist(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.addDmg("1.0.0", "1.0.0")

	f.mustInstall(Request{Name: "tool"})

	if got := f.appMark(f.layout.Apps); got != "1.0.0" {
		t.Fatalf("app mark = %q", got)
	}
	rec, _ := f.record()
	if want := filepath.Join(f.layout.Apps, "Tool.app"); rec.App != want || rec.Version != "1.0.0" || len(rec.Links) != 0 {
		t.Fatalf("record = %+v, want App %s", rec, want)
	}
	var defaults verify.Cmd
	for _, c := range f.runner.calls {
		if c.Name == "defaults" {
			defaults = c
		}
	}
	got := defaults.Args[1]
	if !strings.Contains(got, string(filepath.Separator)+".staging-") || !strings.HasSuffix(got, "/Tool.app/Contents/Info") {
		t.Fatalf("plist read %q, want the staged app checked before it is placed", got)
	}
	if res := f.mustInstall(Request{Name: "tool"}); res.Changed {
		t.Fatal("second install changed something")
	}
}

func TestInstall_DmgApp_PlistMismatchInstallsNothing(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.addDmg("1.0.0", "9.9.9")

	if _, err := f.install(Request{Name: "tool"}); err == nil || !strings.Contains(err.Error(), "version mismatch") {
		t.Fatalf("err = %v, want version mismatch", err)
	}
	if _, err := os.Lstat(filepath.Join(f.layout.Apps, "Tool.app")); !os.IsNotExist(err) {
		t.Fatalf("app placed despite the mismatch: %v", err)
	}
	if _, ok := f.record(); ok {
		t.Fatal("state recorded a failed install")
	}
}

func TestDmg_MovesExistingAppToPrevious(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.addDmg("1.0.0", "1.0.0")
	f.mustInstall(Request{Name: "tool"})
	f.addDmg("2.0.0", "2.0.0")
	f.sw.Recommended = "2.0.0"
	f.svc.Catalog["tool"] = f.sw
	f.mustInstall(Request{Name: "tool"})

	if got := f.appMark(f.layout.Apps); got != "2.0.0" {
		t.Fatalf("installed app mark = %q, want 2.0.0", got)
	}
	if got := f.appMark(f.versionDir("1.0.0")); got != "1.0.0" {
		t.Fatalf("previous app mark = %q, want 1.0.0 kept under Opt", got)
	}
}

func TestInstall_DmgApp_FailedUpgradeKeepsInstalledApp(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.addDmg("1.0.0", "1.0.0")
	f.mustInstall(Request{Name: "tool"})
	f.addDmg("2.0.0", "1.0.0") // wrong upstream build

	if _, err := f.install(Request{Name: "tool", Version: "2.0.0"}); err == nil {
		t.Fatal("want a version mismatch")
	}
	if got := f.appMark(f.layout.Apps); got != "1.0.0" {
		t.Fatalf("installed app mark = %q, want 1.0.0 untouched", got)
	}
}

func TestInstall_DmgApp_UnknownExistingAppRefusedBeforeDownload(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.addDmg("1.0.0", "1.0.0")
	if err := os.MkdirAll(filepath.Join(f.layout.Apps, "Tool.app"), 0o755); err != nil {
		t.Fatal(err)
	}

	if _, err := f.install(Request{Name: "tool"}); err == nil || !strings.Contains(err.Error(), "not installed by this plugin") {
		t.Fatalf("err = %v, want the foreign app refused", err)
	}
	if n := f.hits.Load(); n != 0 {
		t.Fatalf("downloads = %d, want 0", n)
	}
}

func TestInstall_DmgApp_BadAppNameRefusedBeforeDownload(t *testing.T) {
	t.Parallel()
	for _, app := range []string{"../Evil", "a/b", "Tool.app", ""} {
		f := newFixture(t)
		f.addDmg("1.0.0", "1.0.0")
		a := f.artifact("1.0.0")
		a.App = app
		f.setArtifact("1.0.0", a)
		if _, err := f.install(Request{Name: "tool"}); err == nil || !strings.Contains(err.Error(), "app name") {
			t.Errorf("app %q: err = %v", app, err)
		}
		if n := f.hits.Load(); n != 0 {
			t.Errorf("app %q: downloads = %d", app, n)
		}
	}
}

func TestPlaceApp_UndoRemovesNewAppAndRestoresOld(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	p := plan{version: "2.0.0", app: "Tool"}
	dest := filepath.Join(f.layout.Apps, "Tool.app")
	optName := filepath.Join(f.layout.Opt, "tool")
	stage := func(mark string) string {
		root := t.TempDir()
		d := filepath.Join(root, "Tool.app")
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(d, "MARK"), []byte(mark), 0o644); err != nil {
			t.Fatal(err)
		}
		return root
	}
	mark := func() string {
		b, _ := os.ReadFile(filepath.Join(dest, "MARK"))
		return string(b)
	}
	if err := os.MkdirAll(optName, 0o755); err != nil {
		t.Fatal(err)
	}

	// No old app: undo leaves the slot empty.
	a, err := f.svc.placeApp(p, optName, stage("new"), store.Record{}, false)
	if err != nil {
		t.Fatal(err)
	}
	a.undo()
	if _, err := os.Lstat(dest); !os.IsNotExist(err) {
		t.Fatalf("app left after undo: %v", err)
	}

	// Old app of the same version: undo puts it back, commit drops the backup.
	if err := os.MkdirAll(dest, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dest, "MARK"), []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	prev := store.Record{Version: "2.0.0", App: dest}
	if a, err = f.svc.placeApp(p, optName, stage("new"), prev, true); err != nil {
		t.Fatal(err)
	}
	a.undo()
	if got := mark(); got != "old" {
		t.Fatalf("restored mark = %q, want old", got)
	}
	if a, err = f.svc.placeApp(p, optName, stage("new"), prev, true); err != nil {
		t.Fatal(err)
	}
	a.commit()
	if got := mark(); got != "new" {
		t.Fatalf("mark = %q, want new", got)
	}
	if es, _ := os.ReadDir(optName); len(es) != 0 {
		t.Fatalf("backup left in opt: %v", es)
	}
}

func TestInstall_DmgApp_RenamedApp_RetiresOldApp(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.addDmg("1.0.0", "1.0.0")
	f.mustInstall(Request{Name: "tool"})
	f.addDmg("2.0.0", "2.0.0")
	a := f.artifact("2.0.0")
	a.App = "Tool2"
	f.setArtifact("2.0.0", a)
	f.sw.Recommended = "2.0.0"
	f.svc.Catalog["tool"] = f.sw
	f.mustInstall(Request{Name: "tool"})

	if _, err := os.Lstat(filepath.Join(f.layout.Apps, "Tool.app")); !os.IsNotExist(err) {
		t.Fatalf("old app still in Applications: %v", err)
	}
	if b, err := os.ReadFile(filepath.Join(f.layout.Apps, "Tool2.app", "Contents", "MARK")); err != nil || string(b) != "2.0.0" {
		t.Fatalf("new app mark = %q, %v", b, err)
	}
	if got := f.appMark(f.versionDir("1.0.0")); got != "1.0.0" {
		t.Fatalf("old app mark = %q, want it kept under the previous version", got)
	}
	if rec, _ := f.record(); rec.App != filepath.Join(f.layout.Apps, "Tool2.app") {
		t.Fatalf("Record.App = %q", rec.App)
	}
}
