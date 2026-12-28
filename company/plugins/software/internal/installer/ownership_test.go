package installer

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// People install tools by hand under ~/.local/opt/<tool>; a catalog entry
// with the same name must never delete that folder on its first install.
func TestInstall_FirstInstall_RefusesUserOptDir(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.addVersion("1.0.0", true)
	precious := filepath.Join(f.layout.Opt, "tool", "my-manual-build", "precious.txt")
	if err := os.MkdirAll(filepath.Dir(precious), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(precious, []byte("mine"), 0o644); err != nil {
		t.Fatal(err)
	}

	_, err := f.install(Request{Name: "tool"})
	if err == nil || !strings.Contains(err.Error(), "was not installed by this plugin") ||
		!strings.Contains(err.Error(), filepath.Join(f.layout.Opt, "tool")) {
		t.Fatalf("err = %v, want the user's opt folder refused", err)
	}
	if b, err := os.ReadFile(precious); err != nil || string(b) != "mine" {
		t.Fatalf("user file = %q, %v; want it untouched", b, err)
	}
	if got := f.optEntries(); len(got) != 1 || got[0] != "my-manual-build" {
		t.Fatalf("opt entries = %v, want only the user's folder", got)
	}
	if n := f.hits.Load(); n != 0 {
		t.Fatalf("downloads = %d, want 0", n)
	}
	if _, ok := f.record(); ok {
		t.Fatal("state recorded a refused install")
	}
}

// A failed first install can leave an empty Opt/<name> or the plugin's own
// leftovers; neither may block the next try.
func TestInstall_FirstInstall_AcceptsEmptyOrLeftoverOptDir(t *testing.T) {
	t.Parallel()
	for name, leftovers := range map[string][]string{
		"empty":     nil,
		"leftovers": {".staging-123", ".replaced-456"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			f.addVersion("1.0.0", true)
			base := filepath.Join(f.layout.Opt, "tool")
			if err := os.MkdirAll(base, 0o755); err != nil {
				t.Fatal(err)
			}
			for _, l := range leftovers {
				if err := os.Mkdir(filepath.Join(base, l), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			f.mustInstall(Request{Name: "tool"})
			f.assertLinked("tool", "1.0.0", "bin/tool")
		})
	}
}

// Without a record, a link into Opt/<name> was not made by this plugin (or
// the plugin forgot it), so it is the user's and stays.
func TestInstall_FirstInstall_RefusesLinkIntoOwnOptWithoutRecord(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.addVersion("1.0.0", true)
	if err := os.MkdirAll(f.layout.Bin, 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(f.layout.Opt, "tool", "manual", "bin", "tool")
	dest := f.link("tool")
	if err := os.Symlink(target, dest); err != nil {
		t.Fatal(err)
	}

	_, err := f.install(Request{Name: "tool"})
	if err == nil || !strings.Contains(err.Error(), "was not installed by this plugin") || !strings.Contains(err.Error(), target) {
		t.Fatalf("err = %v, want a foreign link refusal naming %s", err, target)
	}
	if got, _ := os.Readlink(dest); got != target {
		t.Fatalf("link now -> %q, want %q", got, target)
	}
	if n := f.hits.Load(); n != 0 {
		t.Fatalf("downloads = %d, want 0", n)
	}
	if _, err := os.Lstat(filepath.Join(f.layout.Opt, "tool")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("opt folder created: %v", err)
	}
}

// With a record, the plugin's own link and folders are still replaced on an
// upgrade, as before.
func TestInstall_WithRecord_UpgradesOwnLinkAndFolder(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.addVersion("1.0.0", true)
	f.addVersion("2.0.0", true)
	f.mustInstall(Request{Name: "tool", Version: "1.0.0"})
	f.mustInstall(Request{Name: "tool", Version: "2.0.0"})
	f.assertLinked("tool", "2.0.0", "bin/tool")
}
