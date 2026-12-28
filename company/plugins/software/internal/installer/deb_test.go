package installer

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"software/internal/catalog"
	"software/internal/verify"
)

const debDesktop = "[Desktop Entry]\nName=Tool\nExec=/usr/bin/tool %U\nIcon=/usr/share/pixmaps/tool.png\n"

// addDeb adds a deb version. The fake dpkg-deb unpacks usr/bin/tool (printing
// the version) and a .desktop file named desktop; "" ships no desktop file.
// The download always has its sha256; shaOnly false adds a command verify.
func (f *fixture) addDeb(version, desktop string, shaOnly bool) {
	body := []byte("deb bytes " + version)
	a := catalog.Artifact{URL: f.serveFile("tool-"+version+".deb", route{body: body}), Format: "deb", Bin: []string{"usr/bin/tool"}, SHA256: sum(body)}
	v := catalog.Version{Source: "url", Artifacts: map[catalog.Platform]catalog.Artifact{testPlat: a}}
	if !shaOnly {
		v.Verify = &catalog.Verify{Type: "command", Bin: "tool"}
	}
	f.sw.Versions[version] = v
	f.svc.Catalog["tool"] = f.sw
	f.runner.hook = func(c verify.Cmd) (string, bool, error) {
		if c.Name != "dpkg-deb" || c.Args[0] != "-x" {
			return "", false, nil
		}
		dst := c.Args[2]
		write := func(rel, body string, mode os.FileMode) {
			p := filepath.Join(dst, rel)
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				f.t.Error(err)
			}
			if err := os.WriteFile(p, []byte(body), mode); err != nil {
				f.t.Error(err)
			}
		}
		// The bytes decide the version, as with the real package.
		got, _ := os.ReadFile(c.Args[1])
		ver := strings.TrimPrefix(string(got), "deb bytes ")
		write("usr/bin/tool", "#!/bin/sh\necho tool "+ver+"\n", 0o755)
		if desktop != "" {
			write("usr/share/applications/"+desktop, debDesktop, 0o644)
		}
		return "", true, nil
	}
}

func TestInstall_DebApp_CreatesDesktopEntryAndRecordsIt(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.addDeb("1.0.0", "tool.desktop", true)

	f.mustInstall(Request{Name: "tool"})

	f.assertLinked("tool", "1.0.0", "usr/bin/tool")
	desk := filepath.Join(f.layout.Desktop, "tool-tool.desktop")
	b, err := os.ReadFile(desk)
	if err != nil {
		t.Fatal(err)
	}
	dir := f.versionDir("1.0.0")
	for _, want := range []string{"Exec=" + dir + "/usr/bin/tool %U\n", "Icon=" + dir + "/usr/share/pixmaps/tool.png\n"} {
		if !strings.Contains(string(b), want) {
			t.Errorf("desktop entry lacks %q:\n%s", want, b)
		}
	}
	rec, _ := f.record()
	if len(rec.Desktop) != 1 || rec.Desktop[0] != desk {
		t.Fatalf("Record.Desktop = %v, want [%s]", rec.Desktop, desk)
	}
	first := f.runner.calls[0]
	if first.Name != "dpkg-deb" || !strings.Contains(first.Args[2], string(filepath.Separator)+".staging-") {
		t.Fatalf("first call = %v, want dpkg-deb -x into a staging folder", first)
	}
}

func TestInstall_DebApp_UpgradeDropsStaleDesktopEntry(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.addDeb("1.0.0", "old.desktop", true)
	f.mustInstall(Request{Name: "tool"})
	old := filepath.Join(f.layout.Desktop, "tool-old.desktop")
	if _, err := os.Stat(old); err != nil {
		t.Fatal(err)
	}
	f.addDeb("2.0.0", "new.desktop", true)
	f.sw.Recommended = "2.0.0"
	f.svc.Catalog["tool"] = f.sw
	f.mustInstall(Request{Name: "tool"})

	if _, err := os.Lstat(old); !os.IsNotExist(err) {
		t.Fatalf("stale desktop entry still there: %v", err)
	}
	rec, _ := f.record()
	if len(rec.Desktop) != 1 || filepath.Base(rec.Desktop[0]) != "tool-new.desktop" {
		t.Fatalf("Record.Desktop = %v", rec.Desktop)
	}
}

func TestInstall_DebApp_VerifyFailureLeavesNoDesktopEntry(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.addDeb("1.0.0", "tool.desktop", false)
	unpack := f.runner.hook
	f.runner.hook = func(c verify.Cmd) (string, bool, error) {
		if c.Name != "dpkg-deb" {
			return "tool 9.9.9\n", true, nil
		}
		return unpack(c)
	}

	if _, err := f.install(Request{Name: "tool"}); err == nil || !strings.Contains(err.Error(), "version mismatch") {
		t.Fatalf("err = %v, want version mismatch", err)
	}
	if es, _ := os.ReadDir(f.layout.Desktop); len(es) != 0 {
		t.Fatalf("desktop entries after a failed install: %v", es)
	}
	if got := f.optEntries(); len(got) != 0 {
		t.Fatalf("opt entries = %v, want none", got)
	}
}

func TestInstall_DebApp_BinSymlinkOutsideRefused(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.addDeb("1.0.0", "", true)
	unpack := f.runner.hook
	f.runner.hook = func(c verify.Cmd) (string, bool, error) {
		out, ok, err := unpack(c)
		if ok {
			p := filepath.Join(c.Args[2], "usr/bin/tool")
			_ = os.Remove(p)
			if err := os.Symlink("/bin/sh", p); err != nil {
				f.t.Error(err)
			}
		}
		return out, ok, err
	}

	if _, err := f.install(Request{Name: "tool"}); err == nil || !strings.Contains(err.Error(), "outside") {
		t.Fatalf("err = %v, want the escaping bin refused", err)
	}
	if _, err := os.Lstat(f.link("tool")); !os.IsNotExist(err) {
		t.Fatalf("link created for an escaping bin: %v", err)
	}
}

func TestInstall_DebApp_DpkgVerifyUsesDownloadedDeb(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.addDeb("1.0.0", "", false)
	v := f.sw.Versions["1.0.0"]
	v.Verify = &catalog.Verify{Type: "dpkg"}
	f.sw.Versions["1.0.0"] = v
	f.svc.Catalog["tool"] = f.sw
	unpack := f.runner.hook
	f.runner.hook = func(c verify.Cmd) (string, bool, error) {
		if c.Name == "dpkg-deb" && c.Args[0] == "-f" {
			return "1.0.0\n", true, nil
		}
		return unpack(c)
	}

	f.mustInstall(Request{Name: "tool"})

	var saw bool
	for _, c := range f.runner.calls {
		if c.Name == "dpkg-deb" && c.Args[0] == "-f" && strings.HasPrefix(c.Args[1], "/tmp/mb-software") {
			saw = true
		}
	}
	if !saw {
		t.Fatalf("no dpkg-deb -f on the downloaded file: %v", f.runner.calls)
	}
}

func TestInstall_DebApp_DesktopWriteFailureKeepsOldInstallAndLauncher(t *testing.T) {
	t.Parallel()
	if os.Geteuid() == 0 {
		t.Skip("a read-only folder does not stop root")
	}
	f := newFixture(t)
	f.addDeb("1.0.0", "tool.desktop", true)
	f.mustInstall(Request{Name: "tool"})
	desk := filepath.Join(f.layout.Desktop, "tool-tool.desktop")
	before, err := os.ReadFile(desk)
	if err != nil {
		t.Fatal(err)
	}
	stateBefore, _ := f.record()
	f.addDeb("2.0.0", "tool.desktop", true)
	f.sw.Recommended = "2.0.0"
	f.svc.Catalog["tool"] = f.sw
	if err := os.Chmod(f.layout.Desktop, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(f.layout.Desktop, 0o755) })

	if _, err := f.install(Request{Name: "tool"}); err == nil {
		t.Fatal("want the desktop write to fail")
	}
	_ = os.Chmod(f.layout.Desktop, 0o755)
	f.assertLinked("tool", "1.0.0", "usr/bin/tool")
	if got, _ := os.ReadFile(desk); string(got) != string(before) {
		t.Fatalf("old launcher changed:\n%s", got)
	}
	if rec, _ := f.record(); rec.Version != stateBefore.Version || len(rec.Desktop) != 1 {
		t.Fatalf("state changed: %+v", rec)
	}
	if got := f.optEntries(); len(got) != 1 || got[0] != "1.0.0" {
		t.Fatalf("opt entries = %v, want only 1.0.0", got)
	}
}

func TestDesktopSwap_UndoRestoresReplacedEntries(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	write := func(p, body string) {
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	tmp := filepath.Join(dir, ".stage-x")
	if err := os.Mkdir(tmp, 0o755); err != nil {
		t.Fatal(err)
	}
	write(filepath.Join(dir, "t-a.desktop"), "old a")
	write(filepath.Join(tmp, "t-a.desktop"), "new a")
	write(filepath.Join(tmp, "t-b.desktop"), "new b")
	d := &desktopSwap{tmp: tmp, dests: []string{filepath.Join(dir, "t-a.desktop"), filepath.Join(dir, "t-b.desktop")}}
	if err := d.apply(); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(d.dests[0]); string(b) != "new a" {
		t.Fatalf("applied a = %q", b)
	}
	d.undo()
	if b, _ := os.ReadFile(d.dests[0]); string(b) != "old a" {
		t.Fatalf("restored a = %q, want old a", b)
	}
	if _, err := os.Lstat(d.dests[1]); !os.IsNotExist(err) {
		t.Fatalf("new b left behind: %v", err)
	}
	if es, _ := os.ReadDir(dir); len(es) != 1 {
		t.Fatalf("leftovers: %v", es)
	}
}

// A launcher with the name the deb would write, but not in the record, is
// the person's own: it is never overwritten, and its backup never deleted.
func TestInstall_DebApp_RefusesUserDesktopEntry(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.addDeb("1.0.0", "tool.desktop", true)
	mine := filepath.Join(f.layout.Desktop, "tool-tool.desktop")
	if err := os.MkdirAll(f.layout.Desktop, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(mine, []byte("mine"), 0o644); err != nil {
		t.Fatal(err)
	}

	_, err := f.install(Request{Name: "tool"})
	if err == nil || !strings.Contains(err.Error(), "was not installed by this plugin") || !strings.Contains(err.Error(), mine) {
		t.Fatalf("err = %v, want the user's launcher refused", err)
	}
	if b, _ := os.ReadFile(mine); string(b) != "mine" {
		t.Fatalf("user launcher = %q, want it untouched", b)
	}
	if es, _ := os.ReadDir(f.layout.Desktop); len(es) != 1 {
		t.Fatalf("desktop folder = %v, want only the user's file", es)
	}
	if _, ok := f.record(); ok {
		t.Fatal("state recorded a refused install")
	}
	if _, err := os.Lstat(f.link("tool")); !os.IsNotExist(err) {
		t.Fatalf("link created: %v", err)
	}
	if got := f.optEntries(); len(got) != 0 {
		t.Fatalf("opt entries = %v, want none", got)
	}
}

func TestInstall_DebApp_UpgradeRefusesUnrecordedDesktopEntry(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.addDeb("1.0.0", "old.desktop", true)
	f.mustInstall(Request{Name: "tool"})
	old := filepath.Join(f.layout.Desktop, "tool-old.desktop")
	mine := filepath.Join(f.layout.Desktop, "tool-new.desktop")
	if err := os.WriteFile(mine, []byte("mine"), 0o644); err != nil {
		t.Fatal(err)
	}
	f.addDeb("2.0.0", "new.desktop", true)
	f.sw.Recommended = "2.0.0"
	f.svc.Catalog["tool"] = f.sw

	if _, err := f.install(Request{Name: "tool"}); err == nil || !strings.Contains(err.Error(), mine) {
		t.Fatalf("err = %v, want %s refused", err, mine)
	}
	if b, _ := os.ReadFile(mine); string(b) != "mine" {
		t.Fatalf("user launcher = %q, want it untouched", b)
	}
	if _, err := os.Stat(old); err != nil {
		t.Fatalf("old launcher gone: %v", err)
	}
	f.assertLinked("tool", "1.0.0", "usr/bin/tool")
	if rec, _ := f.record(); rec.Version != "1.0.0" {
		t.Fatalf("state version = %q, want 1.0.0", rec.Version)
	}
	if es, _ := os.ReadDir(f.layout.Desktop); len(es) != 2 {
		t.Fatalf("desktop folder = %v, want the old launcher and the user's file", es)
	}
}
