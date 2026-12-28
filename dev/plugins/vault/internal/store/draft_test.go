package store

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDraft(t *testing.T) {
	t.Parallel()
	for _, typ := range types {
		s, _, _ := setup(t)
		write(t, s, typ, "dev", "old")
		path, remove, err := s.Draft(typ, "dev", []byte("old"))
		if err != nil {
			t.Fatal(err)
		}
		dir := filepath.Dir(path)
		if filepath.Dir(dir) != filepath.Dir(s.Path(typ, "dev")) || !strings.HasPrefix(filepath.Base(dir), ".edit-") ||
			filepath.Base(path) != "dev.yaml" || mode(t, dir) != 0o700 || mode(t, path) != 0o600 {
			t.Errorf("%s: draft %s, modes %v and %v", typ, path, mode(t, dir), mode(t, path))
		}
		// Left behind by a kill, it must not go to git.
		if ignore, err := os.ReadFile(filepath.Join(dir, ".gitignore")); (typ == Team) != (string(ignore) == "*\n") {
			t.Errorf("%s: .gitignore = %q, %v", typ, ignore, err)
		}
		if names, err := s.Names(); err != nil || len(names) != 1 {
			t.Errorf("%s: names with a draft = %v, %v", typ, names, err)
		}
		if err := os.WriteFile(path, []byte("new"), 0o600); err != nil {
			t.Fatal(err)
		}
		if got, err := ReadDraft(path); err != nil || string(got) != "new" {
			t.Errorf("%s: ReadDraft = %q, %v", typ, got, err)
		}

		outside := filepath.Join(t.TempDir(), "outside")
		if err := os.WriteFile(outside, []byte("zz"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, path); err != nil {
			t.Fatal(err)
		}
		if got, err := ReadDraft(path); err == nil {
			t.Errorf("%s: ReadDraft followed a link: %q", typ, got)
		}
		if err := os.WriteFile(path+"~", []byte("backup"), 0o600); err != nil {
			t.Fatal(err)
		}
		remove()
		if _, err := os.Lstat(dir); !os.IsNotExist(err) {
			t.Errorf("%s: left %s: %v", typ, dir, err)
		}
		if _, err := os.Stat(outside); err != nil {
			t.Errorf("%s: removed what a link points to: %v", typ, err)
		}
	}
}

func TestDraftRefusesALinkedTeamFolder(t *testing.T) {
	t.Parallel()
	s, _, root := setup(t)
	outside := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, ".mb"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, ".mb", "vaults")); err != nil {
		t.Fatal(err)
	}
	if path, _, err := s.Draft(Team, "dev", nil); err == nil {
		t.Errorf("Draft = %s through a link", path)
	}
	if entries, _ := os.ReadDir(outside); len(entries) != 0 {
		t.Errorf("wrote outside: %v", entries)
	}
}
