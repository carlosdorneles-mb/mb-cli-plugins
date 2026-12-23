package extract

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeApp(t *testing.T, root, name, body string) {
	t.Helper()
	dir := filepath.Join(root, "usr", "share", "applications")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestWriteDesktop_RewritesExecAndIcon(t *testing.T) {
	t.Parallel()
	root, dest := t.TempDir(), filepath.Join(t.TempDir(), "applications")
	writeApp(t, root, "code.desktop", `[Desktop Entry]
Name=Code
Exec=/usr/share/code/code --unity-launch %F
Icon=/usr/share/pixmaps/code.png
TryExec=/usr/share/code/code

[Desktop Action new]
Exec=/usr/share/code/code --new-window %F
`)
	writeApp(t, root, "bare.desktop", "[Desktop Entry]\nExec=bare --x /usr/keep\nIcon=bare-icon\n")
	writeApp(t, root, "readme.txt", "not an entry")

	got, err := WriteDesktop(root, dest, "tool")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{filepath.Join(dest, "tool-bare.desktop"), filepath.Join(dest, "tool-code.desktop")}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("paths = %v, want %v", got, want)
	}
	b, _ := os.ReadFile(want[1])
	for _, line := range []string{
		"Exec=" + root + "/usr/share/code/code --unity-launch %F",
		"Icon=" + root + "/usr/share/pixmaps/code.png",
		"TryExec=/usr/share/code/code",
		"Exec=" + root + "/usr/share/code/code --new-window %F",
	} {
		if !strings.Contains(string(b), line+"\n") {
			t.Errorf("missing line %q in:\n%s", line, b)
		}
	}
	b, _ = os.ReadFile(want[0])
	if string(b) != "[Desktop Entry]\nExec=bare --x /usr/keep\nIcon=bare-icon\n" {
		t.Errorf("bare command changed:\n%s", b)
	}
	for _, p := range want {
		if fi, err := os.Stat(p); err != nil || fi.Mode().Perm() != 0o644 {
			t.Errorf("%s: %v, %v, want mode 0644", p, fi, err)
		}
	}
}

func TestWriteDesktop_QuotesRootWithSpaces(t *testing.T) {
	t.Parallel()
	root := filepath.Join(t.TempDir(), "my apps")
	writeApp(t, root, "a.desktop", "[Desktop Entry]\nExec=/usr/bin/a %U\n")
	got, err := WriteDesktop(root, t.TempDir(), "a")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(got[0])
	if want := "Exec=\"" + root + "/usr/bin/a\" %U\n"; !strings.Contains(string(b), want) {
		t.Fatalf("got %q, want %q", b, want)
	}
}

func TestWriteDesktop_NoApplicationsFolder(t *testing.T) {
	t.Parallel()
	got, err := WriteDesktop(t.TempDir(), filepath.Join(t.TempDir(), "d"), "x")
	if err != nil || len(got) != 0 {
		t.Fatalf("got %v, %v, want nothing", got, err)
	}
}

func TestWriteDesktop_SkipsSymlinkedSourceFile(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	outside := filepath.Join(t.TempDir(), "secret.desktop")
	if err := os.WriteFile(outside, []byte("[Desktop Entry]\nName=secret\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	writeApp(t, root, "ok.desktop", "[Desktop Entry]\nName=ok\n")
	if err := os.Symlink(outside, filepath.Join(root, "usr", "share", "applications", "evil.desktop")); err != nil {
		t.Fatal(err)
	}
	dest := t.TempDir()
	got, err := WriteDesktop(root, dest, "t")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || filepath.Base(got[0]) != "t-ok.desktop" {
		t.Fatalf("paths = %v, want only t-ok.desktop", got)
	}
}

func TestWriteDesktop_RefusesApplicationsFolderLeadingOutside(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "x.desktop"), []byte("[Desktop Entry]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "usr", "share"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "usr", "share", "applications")); err != nil {
		t.Fatal(err)
	}
	if _, err := WriteDesktop(root, t.TempDir(), "t"); err == nil {
		t.Fatal("want an error for a folder that resolves outside root")
	}
}

func TestWriteDesktop_RefusesBadPrefix(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeApp(t, root, "a.desktop", "[Desktop Entry]\n")
	for _, p := range []string{"", "a/b", "..", "a\\b"} {
		if _, err := WriteDesktop(root, t.TempDir(), p); err == nil {
			t.Errorf("prefix %q accepted", p)
		}
	}
}

func TestWriteDesktop_ReplacesExistingSymlinkWithoutFollowing(t *testing.T) {
	t.Parallel()
	root, dest := t.TempDir(), t.TempDir()
	writeApp(t, root, "a.desktop", "[Desktop Entry]\nName=new\n")
	victim := filepath.Join(t.TempDir(), "victim")
	if err := os.WriteFile(victim, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(victim, filepath.Join(dest, "t-a.desktop")); err != nil {
		t.Fatal(err)
	}
	if _, err := WriteDesktop(root, dest, "t"); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(victim); string(b) != "keep" {
		t.Fatalf("symlink target overwritten: %q", b)
	}
}

func TestWriteDesktopFrom_ReadsSourceButNamesInstallRoot(t *testing.T) {
	t.Parallel()
	src, final := t.TempDir(), "/final/dir"
	writeApp(t, src, "a.desktop", "[Desktop Entry]\nExec=/usr/bin/a\nIcon=/usr/share/a.png\n")
	got, err := WriteDesktopFrom(src, final, t.TempDir(), "t")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(got[0])
	if want := "Exec=/final/dir/usr/bin/a\nIcon=/final/dir/usr/share/a.png\n"; !strings.Contains(string(b), want) {
		t.Fatalf("got %q, want %q", b, want)
	}
}

// Electron debs install under /opt and point Exec= there: without the rewrite
// the launcher would run a path that does not exist on the user's machine.
func TestWriteDesktop_RewritesOptPaths(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeApp(t, root, "a.desktop", "[Desktop Entry]\nExec=/opt/App/app %U\nIcon=/opt/App/icon.png\n")
	got, err := WriteDesktop(root, t.TempDir(), "a")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(got[0])
	if want := "Exec=" + root + "/opt/App/app %U\nIcon=" + root + "/opt/App/icon.png\n"; !strings.Contains(string(b), want) {
		t.Fatalf("got %q, want %q", b, want)
	}
}

// The entry DBeaver ships: the program comes after env, and Path= is set.
func TestWriteDesktop_RewritesProgramAfterEnvAndPath(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeApp(t, root, "a.desktop", "[Desktop Entry]\nPath=/usr/share/app/\nExec=env NO_AT_BRIDGE=1 /usr/share/app/app %U\n")
	got, err := WriteDesktop(root, t.TempDir(), "a")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(got[0])
	if want := "Path=" + root + "/usr/share/app/\nExec=env NO_AT_BRIDGE=1 " + root + "/usr/share/app/app %U\n"; !strings.Contains(string(b), want) {
		t.Fatalf("got %q, want %q", b, want)
	}
}
