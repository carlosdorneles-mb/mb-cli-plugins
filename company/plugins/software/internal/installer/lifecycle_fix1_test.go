package installer

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"unicode"

	"software/internal/catalog"
	"software/internal/store"
	"software/internal/verify"
)

// fakeBrew keeps the installed formulas and their versions. install and
// upgrade move a formula to the version the catalog gives it; fail makes a
// subcommand on a formula fail ("uninstall tool@1").
type fakeBrew struct {
	mu        sync.Mutex
	installed map[string]string
	target    map[string]string
	fail      map[string]bool
	calls     []string
}

// useFakeBrew points the fixture at fb; each catalog version uses its own
// formula and declares the version brew would install for it.
func (f *fixture) useFakeBrew(fb *fakeBrew) {
	f.svc.LookPath = func(string) (string, error) { return "/opt/homebrew/bin/brew", nil }
	f.runner.hook = func(c verify.Cmd) (string, bool, error) {
		if c.Name != "brew" {
			return "", false, nil
		}
		fb.mu.Lock()
		defer fb.mu.Unlock()
		sub, formula := c.Args[0], c.Args[len(c.Args)-1]
		fb.calls = append(fb.calls, sub+" "+formula)
		if fb.fail[sub+" "+formula] {
			return "", true, errors.New("Error: brew " + sub + " failed")
		}
		switch sub {
		case "install", "upgrade":
			fb.installed[formula] = fb.target[formula]
		case "uninstall":
			if _, ok := fb.installed[formula]; !ok {
				return "", true, errors.New("Error: No such keg: " + formula)
			}
			delete(fb.installed, formula)
		case "list":
			v, ok := fb.installed[formula]
			if !ok {
				return "", true, errors.New("Error: No such keg: " + formula)
			}
			return formula + " " + v + "\n", true, nil
		case "info":
			// target is where install and upgrade land: brew's newest.
			return `{"formulae":[{"name":"` + formula + `","versions":{"stable":"` + fb.target[formula] + `"}}],"casks":[]}`, true, nil
		}
		return "", true, nil
	}
}

func (fb *fakeBrew) ran(sub string) []string {
	fb.mu.Lock()
	defer fb.mu.Unlock()
	var out []string
	for _, c := range fb.calls {
		if strings.HasPrefix(c, sub+" ") {
			out = append(out, c)
		}
	}
	return out
}

func (f *fixture) brewVersion(version, formula string) {
	f.sw.Versions[version] = catalog.Version{Source: "brew", Formula: formula}
	f.svc.Catalog["tool"] = f.sw
}

func (f *fixture) recommend(version string) {
	f.sw.Recommended = version
	f.svc.Catalog["tool"] = f.sw
}

func TestUpdateBrew_OurFormula_SameName_Upgrades(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	fb := &fakeBrew{installed: map[string]string{}, target: map[string]string{brewFormula: "1.0.0"}}
	f.useFakeBrew(fb)
	f.brewVersion("1.0.0", brewFormula)
	f.mustInstall(Request{Name: "tool"})

	fb.target[brewFormula] = "1.1.0"
	f.brewVersion("1.1.0", brewFormula)
	f.recommend("1.1.0")
	res, err := f.update("tool", false)
	if err != nil {
		t.Fatal(err)
	}
	if len(res) != 1 || !res[0].Changed || res[0].From != "1.0.0" || res[0].Version != "1.1.0" {
		t.Fatalf("update = %+v", res)
	}
	if got := fb.ran("upgrade"); !slices.Equal(got, []string{"upgrade " + brewFormula}) {
		t.Fatalf("upgrades = %v", got)
	}
	if got := fb.ran("uninstall"); len(got) != 0 {
		t.Fatalf("uninstalls = %v", got)
	}
	if rec, _ := f.record(); rec.Version != "1.1.0" || rec.Formula != brewFormula || rec.Preexisting || rec.Previous != "1.0.0" {
		t.Fatalf("record = %+v", rec)
	}
}

func TestUpdateBrew_VersionedRename_InstallsNewAndUninstallsOld(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	fb := &fakeBrew{installed: map[string]string{}, target: map[string]string{"tool@1": "1.0.0", "tool@2": "2.0.0"}}
	f.useFakeBrew(fb)
	f.brewVersion("1.0.0", "tool@1")
	f.mustInstall(Request{Name: "tool"})

	f.brewVersion("2.0.0", "tool@2")
	f.recommend("2.0.0")
	if _, err := f.update("tool", false); err != nil {
		t.Fatal(err)
	}
	if _, ok := fb.installed["tool@1"]; ok {
		t.Fatal("old formula we installed is still there")
	}
	if fb.installed["tool@2"] != "2.0.0" {
		t.Fatalf("installed = %v", fb.installed)
	}
	if rec, _ := f.record(); rec.Formula != "tool@2" || rec.Version != "2.0.0" || rec.Preexisting {
		t.Fatalf("record = %+v", rec)
	}
}

func TestUpdateBrew_Preexisting_NeverUpgradedOrUninstalled(t *testing.T) {
	t.Parallel()
	t.Run("same name", func(t *testing.T) {
		t.Parallel()
		f := newFixture(t)
		fb := &fakeBrew{installed: map[string]string{brewFormula: "1.0.0"}, target: map[string]string{brewFormula: "1.1.0"}}
		f.useFakeBrew(fb)
		f.brewVersion("1.0.0", brewFormula)
		f.mustInstall(Request{Name: "tool"})
		f.brewVersion("1.1.0", brewFormula)
		f.recommend("1.1.0")

		if _, err := f.update("tool", false); err == nil || !strings.Contains(err.Error(), "already installed at 1.0.0") {
			t.Fatalf("err = %v", err)
		}
		if got := append(fb.ran("upgrade"), fb.ran("uninstall")...); len(got) != 0 {
			t.Fatalf("touched a preexisting formula: %v", got)
		}
		if rec, _ := f.record(); rec.Version != "1.0.0" || !rec.Preexisting {
			t.Fatalf("record = %+v", rec)
		}
	})
	t.Run("versioned rename", func(t *testing.T) {
		t.Parallel()
		f := newFixture(t)
		fb := &fakeBrew{installed: map[string]string{"tool@1": "1.0.0"}, target: map[string]string{"tool@2": "2.0.0"}}
		f.useFakeBrew(fb)
		f.brewVersion("1.0.0", "tool@1")
		f.mustInstall(Request{Name: "tool"})
		f.brewVersion("2.0.0", "tool@2")
		f.recommend("2.0.0")

		if _, err := f.update("tool", false); err != nil {
			t.Fatal(err)
		}
		if got := fb.ran("uninstall"); len(got) != 0 {
			t.Fatalf("uninstalled %v", got)
		}
		if fb.installed["tool@1"] != "1.0.0" {
			t.Fatal("preexisting old formula removed")
		}
	})
}

func TestUpdateBrew_Failure_KeepsOldRecordAndFormula(t *testing.T) {
	t.Parallel()
	t.Run("upgrade fails", func(t *testing.T) {
		t.Parallel()
		f := newFixture(t)
		fb := &fakeBrew{installed: map[string]string{}, target: map[string]string{brewFormula: "1.0.0"},
			fail: map[string]bool{"upgrade " + brewFormula: true}}
		f.useFakeBrew(fb)
		f.brewVersion("1.0.0", brewFormula)
		f.mustInstall(Request{Name: "tool"})
		f.brewVersion("1.1.0", brewFormula)
		f.recommend("1.1.0")

		if _, err := f.update("tool", false); err == nil || !strings.Contains(err.Error(), "brew upgrade") {
			t.Fatalf("err = %v", err)
		}
		if got := fb.ran("uninstall"); len(got) != 0 {
			t.Fatalf("uninstalled %v", got)
		}
		if rec, _ := f.record(); rec.Version != "1.0.0" || rec.Formula != brewFormula {
			t.Fatalf("record = %+v", rec)
		}
	})
	t.Run("old uninstall fails after rename", func(t *testing.T) {
		t.Parallel()
		f := newFixture(t)
		fb := &fakeBrew{installed: map[string]string{}, target: map[string]string{"tool@1": "1.0.0", "tool@2": "2.0.0"},
			fail: map[string]bool{"uninstall tool@1": true}}
		f.useFakeBrew(fb)
		f.brewVersion("1.0.0", "tool@1")
		f.mustInstall(Request{Name: "tool"})
		f.brewVersion("2.0.0", "tool@2")
		f.recommend("2.0.0")

		if _, err := f.update("tool", false); err == nil || !strings.Contains(err.Error(), "tool@1") {
			t.Fatalf("err = %v", err)
		}
		if fb.installed["tool@1"] != "1.0.0" {
			t.Fatal("old formula gone after a failed update")
		}
		if _, ok := fb.installed["tool@2"]; ok {
			t.Fatal("new formula installed by this run was not rolled back")
		}
		if rec, _ := f.record(); rec.Version != "1.0.0" || rec.Formula != "tool@1" {
			t.Fatalf("record = %+v", rec)
		}
	})
	t.Run("new formula verify fails", func(t *testing.T) {
		t.Parallel()
		f := newFixture(t)
		fb := &fakeBrew{installed: map[string]string{}, target: map[string]string{"tool@1": "1.0.0", "tool@2": "9.9.9"}}
		f.useFakeBrew(fb)
		f.brewVersion("1.0.0", "tool@1")
		f.mustInstall(Request{Name: "tool"})
		f.brewVersion("2.0.0", "tool@2")
		f.recommend("2.0.0")

		if _, err := f.update("tool", false); err == nil {
			t.Fatal("want verify error")
		}
		if fb.installed["tool@1"] != "1.0.0" {
			t.Fatal("old formula gone after a failed update")
		}
		if _, ok := fb.installed["tool@2"]; ok {
			t.Fatal("new formula not rolled back")
		}
		if rec, _ := f.record(); rec.Formula != "tool@1" {
			t.Fatalf("record = %+v", rec)
		}
	})
}

// Each victim passes every check but the one the case is about.
func TestRemove_TamperedPathsPassingOtherChecks_Refused(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		// setup creates the victim and returns its path and the record edit.
		setup func(f *fixture) (string, func(*store.Record))
	}{
		{"desktop entry named right but outside the desktop folder", func(f *fixture) (string, func(*store.Record)) {
			v := filepath.Join(filepath.Dir(f.layout.Apps), "Documents", "tool-x.desktop")
			return v, func(r *store.Record) { r.Desktop = []string{v} }
		}},
		{"desktop entry without the .desktop suffix", func(f *fixture) (string, func(*store.Record)) {
			v := filepath.Join(f.layout.Desktop, "tool-notes")
			return v, func(r *store.Record) { r.Desktop = []string{v} }
		}},
		{"desktop entry of a longer-named software in the catalog", func(f *fixture) (string, func(*store.Record)) {
			f.svc.Catalog["tool-x"] = catalog.Software{Name: "tool-x"}
			v := filepath.Join(f.layout.Desktop, "tool-x-foo.desktop")
			return v, func(r *store.Record) { r.Desktop = []string{v} }
		}},
		{"desktop entry of a longer-named software in the state", func(f *fixture) (string, func(*store.Record)) {
			f.putRecord(store.Record{Name: "tool-y", Version: "1", Scope: "user", Source: "github"})
			v := filepath.Join(f.layout.Desktop, "tool-y-foo.desktop")
			return v, func(r *store.Record) { r.Desktop = []string{v} }
		}},
		{"app folder without the .app suffix", func(f *fixture) (string, func(*store.Record)) {
			v := filepath.Join(f.layout.Apps, "Utilities")
			return v, func(r *store.Record) { r.App = v }
		}},
		{"app named just .app", func(f *fixture) (string, func(*store.Record)) {
			v := filepath.Join(f.layout.Apps, ".app")
			return v, func(r *store.Record) { r.App = v }
		}},
		{"app the catalog never installs for this software", func(f *fixture) (string, func(*store.Record)) {
			f.addDmg("0.5.0", "0.5.0") // the catalog's app for tool is Tool.app
			v := filepath.Join(f.layout.Apps, "Slack.app")
			return v, func(r *store.Record) { r.App = v }
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := twoVersions(t)
			f.mustInstall(Request{Name: "tool"})
			victim, edit := tt.setup(f)
			if strings.HasSuffix(victim, ".desktop") || filepath.Ext(victim) == "" && filepath.Dir(victim) == f.layout.Desktop {
				if err := os.MkdirAll(filepath.Dir(victim), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(victim, []byte("mine"), 0o644); err != nil {
					t.Fatal(err)
				}
			} else {
				if err := os.MkdirAll(victim, 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(victim, "keep"), []byte("mine"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			f.editRecord("tool", edit)

			if _, err := f.remove("tool"); err == nil {
				t.Fatal("tampered record accepted")
			}
			if !exists(t, victim) {
				t.Fatalf("%s deleted", victim)
			}
			if _, ok := f.record(); !ok {
				t.Fatal("record dropped by a refused remove")
			}
		})
	}
}

func TestRemove_AppOfSoftwareLeftCatalog_StillRemoved(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.addDmg("1.0.0", "1.0.0")
	f.mustInstall(Request{Name: "tool"})
	delete(f.svc.Catalog, "tool")
	app := filepath.Join(f.layout.Apps, "Tool.app")
	if _, err := f.remove("tool"); err != nil {
		t.Fatal(err)
	}
	if exists(t, app) {
		t.Fatal("app left behind")
	}
}

// ownBrewAt installs our own brewFormula at version, through the fake brew.
func ownBrewAt(t *testing.T, version string) (*fixture, *fakeBrew) {
	f := newFixture(t)
	fb := &fakeBrew{installed: map[string]string{}, target: map[string]string{brewFormula: version}, fail: map[string]bool{}}
	f.useFakeBrew(fb)
	f.brewVersion(version, brewFormula)
	f.recommend(version)
	f.mustInstall(Request{Name: "tool"})
	return f, fb
}

func TestUpdateBrew_UpgradeOnlyWhenBrewLandsOnTarget(t *testing.T) {
	t.Parallel()
	refused := func(t *testing.T, f *fixture, fb *fakeBrew, req Request, recVersion, why string) {
		t.Helper()
		_, err := f.install(req)
		if err == nil || !strings.Contains(err.Error(), "already installed at "+recVersion) || !strings.Contains(err.Error(), why) {
			t.Fatalf("err = %v, want the already-installed refusal saying %q", err, why)
		}
		if got := fb.ran("upgrade"); len(got) != 0 {
			t.Fatalf("upgrade ran: %v", got)
		}
		if rec, _ := f.record(); rec.Version != recVersion {
			t.Fatalf("record = %+v", rec)
		}
		if fb.installed[brewFormula] != recVersion {
			t.Fatalf("brew moved to %s", fb.installed[brewFormula])
		}
	}
	t.Run("older target over our newer install", func(t *testing.T) {
		t.Parallel()
		f, fb := ownBrewAt(t, "1.1.0")
		f.brewVersion("1.0.0", brewFormula)
		fb.target[brewFormula] = "1.2.0"
		refused(t, f, fb, Request{Name: "tool", Version: "1.0.0", Pin: true}, "1.1.0", "brew would upgrade it to 1.2.0")
	})
	t.Run("brew newest is past the target", func(t *testing.T) {
		t.Parallel()
		f, fb := ownBrewAt(t, "1.0.0")
		f.brewVersion("1.1.0", brewFormula)
		f.recommend("1.1.0")
		fb.target[brewFormula] = "1.2.0"
		refused(t, f, fb, Request{Name: "tool"}, "1.0.0", "brew would upgrade it to 1.2.0")
	})
	t.Run("brew info fails", func(t *testing.T) {
		t.Parallel()
		f, fb := ownBrewAt(t, "1.0.0")
		f.brewVersion("1.1.0", brewFormula)
		f.recommend("1.1.0")
		fb.target[brewFormula] = "1.1.0"
		fb.fail["info "+brewFormula] = true
		refused(t, f, fb, Request{Name: "tool"}, "1.0.0", "brew info")
	})
	t.Run("brew info has no stable version", func(t *testing.T) {
		t.Parallel()
		f, fb := ownBrewAt(t, "1.0.0")
		f.brewVersion("1.1.0", brewFormula)
		f.recommend("1.1.0")
		fb.target[brewFormula] = ""
		refused(t, f, fb, Request{Name: "tool"}, "1.0.0", "no stable version")
	})
	t.Run("brew newest is the target", func(t *testing.T) {
		t.Parallel()
		f, fb := ownBrewAt(t, "1.0.0")
		f.brewVersion("1.1.0", brewFormula)
		f.recommend("1.1.0")
		fb.target[brewFormula] = "1.1.0"
		if _, err := f.update("tool", false); err != nil {
			t.Fatal(err)
		}
		if got := fb.ran("upgrade"); len(got) != 1 {
			t.Fatalf("upgrades = %v", got)
		}
		info := fb.ran("info")
		if len(info) != 1 {
			t.Fatalf("info calls = %v", info)
		}
		var args []string
		for _, c := range f.runner.calls {
			if c.Name == "brew" && c.Args[0] == "info" {
				args = c.Args
			}
		}
		if !slices.Equal(args, []string{"info", "--json=v2", brewFormula}) {
			t.Fatalf("info argv = %v", args)
		}
	})
}

func TestUpdateBrew_TamperedOldFormula_RefusedBeforeBrew(t *testing.T) {
	t.Parallel()
	for _, bad := range []string{"--force", "a b", "-x"} {
		f := newFixture(t)
		fb := &fakeBrew{installed: map[string]string{}, target: map[string]string{"tool@2": "2.0.0"}}
		f.useFakeBrew(fb)
		f.brewVersion("2.0.0", "tool@2")
		f.recommend("2.0.0")
		f.putRecord(store.Record{Name: "tool", Version: "1.0.0", Scope: "user", Source: "brew", Formula: bad})

		if _, err := f.update("tool", false); err == nil || !strings.Contains(err.Error(), "invalid recorded brew formula") {
			t.Fatalf("formula %q: err = %v", bad, err)
		}
		if len(fb.calls) != 0 {
			t.Fatalf("formula %q: brew ran %v", bad, fb.calls)
		}
		if rec, _ := f.record(); rec.Formula != bad || rec.Version != "1.0.0" {
			t.Fatalf("record = %+v", rec)
		}
	}
}

func TestUpdateBrew_OldFormulaAlreadyGone_IsNotAnError(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	fb := &fakeBrew{installed: map[string]string{}, target: map[string]string{"tool@1": "1.0.0", "tool@2": "2.0.0"}}
	f.useFakeBrew(fb)
	f.brewVersion("1.0.0", "tool@1")
	f.mustInstall(Request{Name: "tool"})
	delete(fb.installed, "tool@1") // uninstalled by hand
	f.brewVersion("2.0.0", "tool@2")
	f.recommend("2.0.0")

	if _, err := f.update("tool", false); err != nil {
		t.Fatal(err)
	}
	if got := fb.ran("uninstall"); !slices.Equal(got, []string{"uninstall tool@1"}) {
		t.Fatalf("uninstalls = %v, want only the old formula, no rollback", got)
	}
	if fb.installed["tool@2"] != "2.0.0" {
		t.Fatal("new formula rolled back")
	}
	if rec, _ := f.record(); rec.Formula != "tool@2" || rec.Version != "2.0.0" {
		t.Fatalf("record = %+v", rec)
	}
}

// victimDir creates a folder outside the plugin folders with one file in it.
func victimDir(t *testing.T, name string) string {
	t.Helper()
	v := filepath.Join(t.TempDir(), name)
	if err := os.MkdirAll(v, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(v, "keep"), []byte("mine"), 0o644); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestRemove_SymlinkedOptOrApp_NotFollowed(t *testing.T) {
	t.Parallel()
	t.Run("opt folder", func(t *testing.T) {
		t.Parallel()
		f := twoVersions(t)
		f.mustInstall(Request{Name: "tool"})
		victim := victimDir(t, "victim")
		opt := filepath.Join(f.layout.Opt, "tool")
		if err := os.RemoveAll(opt); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(victim, opt); err != nil {
			t.Fatal(err)
		}
		if _, err := f.remove("tool"); err != nil {
			t.Fatal(err)
		}
		if !exists(t, filepath.Join(victim, "keep")) {
			t.Fatal("victim content deleted through the Opt symlink")
		}
	})
	t.Run("app", func(t *testing.T) {
		t.Parallel()
		f := newFixture(t)
		f.addDmg("1.0.0", "1.0.0")
		f.mustInstall(Request{Name: "tool"})
		victim := victimDir(t, "Real.app")
		app := filepath.Join(f.layout.Apps, "Tool.app")
		if err := os.RemoveAll(app); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(victim, app); err != nil {
			t.Fatal(err)
		}
		if _, err := f.remove("tool"); err != nil {
			t.Fatal(err)
		}
		if !exists(t, filepath.Join(victim, "keep")) || exists(t, app) {
			t.Fatal("app symlink followed, or not unlinked")
		}
	})
}

// brew prints whatever its formula data says; a refusal quotes it, so it must
// reach the person as one short line with no terminal escapes. When brew's
// newest is not the catalog version, its data may just be old: say so.
func TestUpdateBrew_RefusalTextIsSanitisedAndHintsBrewUpdate(t *testing.T) {
	t.Parallel()
	t.Run("stale brew data", func(t *testing.T) {
		t.Parallel()
		f, fb := ownBrewAt(t, "1.0.0")
		f.brewVersion("1.1.0", brewFormula)
		f.recommend("1.1.0")
		fb.target[brewFormula] = "1.0.5"
		_, err := f.install(Request{Name: "tool"})
		if err == nil || !strings.Contains(err.Error(), "brew would upgrade it to 1.0.5") || !strings.Contains(err.Error(), "brew update") {
			t.Fatalf("err = %v, want the refusal with a brew update hint", err)
		}
	})
	t.Run("escapes in brew info stable", func(t *testing.T) {
		t.Parallel()
		f, fb := ownBrewAt(t, "1.0.0")
		f.brewVersion("1.1.0", brewFormula)
		f.recommend("1.1.0")
		fb.target[brewFormula] = `1.2.0\u001b]0;pwned\u0007\u009b2J` + strings.Repeat("x", 500)
		_, err := f.install(Request{Name: "tool"})
		if err == nil || !strings.Contains(err.Error(), "brew would upgrade it to 1.2.0") || !strings.Contains(err.Error(), "brew update") {
			t.Fatalf("err = %v, want the refusal with its hint after a long stable", err)
		}
		assertPlainShort(t, err.Error())
	})
	t.Run("escapes in brew list", func(t *testing.T) {
		t.Parallel()
		f := newFixture(t)
		f.addBrewPre("1.0.0", brewFormula+" 1.5.0\x1b[31m\x07\r"+strings.Repeat("y", 500)+"\n")
		_, err := f.install(Request{Name: "tool"})
		if err == nil || !strings.Contains(err.Error(), "already installed at 1.5.0") {
			t.Fatalf("err = %v, want the already-installed refusal", err)
		}
		assertPlainShort(t, err.Error())
	})
}

func assertPlainShort(t *testing.T, msg string) {
	t.Helper()
	for _, r := range msg {
		if unicode.IsControl(r) {
			t.Fatalf("message has control character %U: %q", r, msg)
		}
	}
	if len(msg) > 400 {
		t.Fatalf("message is %d bytes long: %q", len(msg), msg)
	}
}
