package store

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"

	"vault/internal/project"
	"vault/internal/vault"
)

var types = []Type{Personal, Team, Global}

func setup(t *testing.T) (s *Store, data, root string) {
	t.Helper()
	data, root = filepath.Join(t.TempDir(), "data"), t.TempDir()
	return New(data, project.Project{Root: root, ID: "app-1"}), data, root
}

func write(t *testing.T, s *Store, typ Type, name, content string) {
	t.Helper()
	if err := s.Write(typ, name, []byte(content)); err != nil {
		t.Fatal(err)
	}
}

func mode(t *testing.T, path string) fs.FileMode {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info.Mode().Perm()
}

// Not parallel: the umask belongs to the process.
func TestStorePaths(t *testing.T) {
	old := syscall.Umask(0o022)
	defer syscall.Umask(old)
	s, data, root := setup(t)

	tests := []struct {
		typ          Type
		path         string
		file, folder fs.FileMode
	}{
		{Personal, filepath.Join(data, "projects", "app-1", "dev.yaml"), 0o600, 0o700},
		{Global, filepath.Join(data, "global", "dev.yaml"), 0o600, 0o700},
		{Team, filepath.Join(root, ".mb", "vaults", "dev.yaml"), 0o644, 0o755},
	}
	for _, tt := range tests {
		if got := s.Path(tt.typ, "dev"); got != tt.path {
			t.Errorf("Path(%s) = %q, want %q", tt.typ, got, tt.path)
		}
		write(t, s, tt.typ, "dev", "first")
		write(t, s, tt.typ, "dev", "second")
		if got, err := s.Read(tt.typ, "dev"); err != nil || string(got) != "second" {
			t.Errorf("Read(%s) = %q, %v", tt.typ, got, err)
		}
		if got := mode(t, tt.path); got != tt.file {
			t.Errorf("%s file mode = %o, want %o", tt.typ, got, tt.file)
		}
		if got := mode(t, filepath.Dir(tt.path)); got != tt.folder {
			t.Errorf("%s folder mode = %o, want %o", tt.typ, got, tt.folder)
		}
		if entries, err := os.ReadDir(filepath.Dir(tt.path)); err != nil || len(entries) != 1 {
			t.Errorf("%s folder has %v, %v; want only the vault", tt.typ, entries, err)
		}
	}
	for _, dir := range []string{data, filepath.Join(data, "projects")} {
		if got := mode(t, dir); got != 0o700 {
			t.Errorf("mode of %s = %o, want 700", dir, got)
		}
	}
}

func TestWriteTightensPrivateFolder(t *testing.T) {
	t.Parallel()
	s, _, _ := setup(t)
	dir := filepath.Dir(s.Path(Global, "dev"))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, s, Global, "dev", "x")
	if got := mode(t, dir); got != 0o700 {
		t.Errorf("folder mode = %o, want 700", got)
	}
}

func TestFailedWriteLeavesNoTemporaryFile(t *testing.T) {
	t.Parallel()
	s, _, _ := setup(t)
	path := s.Path(Personal, "dev")
	// A folder in the place of the file makes the rename fail.
	if err := os.MkdirAll(filepath.Join(path, "x"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := s.Write(Personal, "dev", []byte("x")); err == nil {
		t.Fatal("Write replaced a folder")
	}
	if entries, err := os.ReadDir(filepath.Dir(path)); err != nil || len(entries) != 1 {
		t.Errorf("folder has %v, %v; want only the folder in the way", entries, err)
	}
}

func TestReadRemove(t *testing.T) {
	t.Parallel()
	s, _, _ := setup(t)
	for _, typ := range types {
		if _, err := s.Read(typ, "dev"); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("Read(%s) of an absent vault: %v", typ, err)
		}
		if err := s.Remove(typ, "dev"); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("Remove(%s) of an absent vault: %v", typ, err)
		}
		write(t, s, typ, "dev", "x")
		if err := s.Remove(typ, "dev"); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Read(typ, "dev"); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("Read(%s) after Remove: %v", typ, err)
		}
	}
}

func TestInvalidName(t *testing.T) {
	t.Parallel()
	s, data, _ := setup(t)
	outside := filepath.Join(data, "global", "..", "out.yaml")
	if err := os.MkdirAll(filepath.Join(data, "global"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(outside, []byte("kept"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"", "../out", "a/b", "A", ".hidden"} {
		if _, err := s.Read(Global, name); err == nil || errors.Is(err, fs.ErrNotExist) {
			t.Errorf("Read(%q) = %v, want a refusal", name, err)
		}
		if err := s.Write(Global, name, []byte("x")); err == nil {
			t.Errorf("Write(%q) accepted", name)
		}
		if err := s.Remove(Global, name); err == nil {
			t.Errorf("Remove(%q) accepted", name)
		}
		if name != "" {
			if err := s.SetDefault(name); err == nil {
				t.Errorf("SetDefault(%q) accepted", name)
			}
		}
	}
	if got, err := os.ReadFile(outside); err != nil || string(got) != "kept" {
		t.Errorf("file outside the folder = %q, %v", got, err)
	}
	if err := s.Write(Type("other"), "dev", nil); err == nil {
		t.Error("Write accepted an unknown type")
	}
}

func TestReadRefusesSymlink(t *testing.T) {
	t.Parallel()
	for _, link := range []string{".mb", filepath.Join(".mb", "vaults"), filepath.Join(".mb", "vaults", "dev.yaml")} {
		t.Run(link, func(t *testing.T) {
			t.Parallel()
			s, _, root := setup(t)
			// The target is a complete team folder somewhere else, moved behind the link.
			write(t, s, Team, "dev", "kept")
			target := filepath.Join(t.TempDir(), "target")
			if err := os.Rename(filepath.Join(root, link), target); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target, filepath.Join(root, link)); err != nil {
				t.Fatal(err)
			}
			if got, err := s.Read(Team, "dev"); err == nil {
				t.Errorf("Read = %q through a link", got)
			}
			if err := s.Write(Team, "dev", []byte("changed")); err == nil {
				t.Error("Write went through a link")
			}
			if err := s.Remove(Team, "dev"); err == nil {
				t.Error("Remove went through a link")
			}
			if got, err := os.ReadFile(s.Path(Team, "dev")); err != nil || string(got) != "kept" {
				t.Errorf("target = %q, %v", got, err)
			}
			// A linked folder is refused; a linked file is listed, so that reading it tells why.
			names, err := s.Names()
			if isFile := filepath.Ext(link) == ".yaml"; isFile != (err == nil) {
				t.Errorf("Names = %v, %v", names, err)
			}
		})
	}
}

// A link that stays inside the repository is refused too.
func TestReadRefusesSymlinkInside(t *testing.T) {
	t.Parallel()
	for _, link := range []string{".mb", filepath.Join(".mb", "vaults"), filepath.Join(".mb", "vaults", "dev.yaml")} {
		t.Run(link, func(t *testing.T) {
			t.Parallel()
			s, _, root := setup(t)
			write(t, s, Team, "dev", "kept")
			if err := os.Rename(filepath.Join(root, link), filepath.Join(root, "moved")); err != nil {
				t.Fatal(err)
			}
			target, err := filepath.Rel(filepath.Dir(filepath.Join(root, link)), filepath.Join(root, "moved"))
			if err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target, filepath.Join(root, link)); err != nil {
				t.Fatal(err)
			}
			if got, err := s.Read(Team, "dev"); err == nil {
				t.Errorf("Read = %q through a link", got)
			}
			// The open itself refuses it, for a link made after the check.
			if f, err := s.openTeam("dev.yaml"); err == nil {
				f.Close()
				t.Error("openTeam went through a link")
			}
		})
	}
}

func TestReadRefusesPipe(t *testing.T) {
	t.Parallel()
	s, _, _ := setup(t)
	for _, typ := range types {
		path := s.Path(typ, "dev")
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := syscall.Mkfifo(path, 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Read(typ, "dev"); err == nil || !strings.Contains(err.Error(), "not a regular file") {
			t.Errorf("Read(%s) of a pipe: %v", typ, err)
		}
	}
}

func TestReadLimitsSize(t *testing.T) {
	t.Parallel()
	s, _, _ := setup(t)
	const limit = 1 << 20
	for _, typ := range types {
		write(t, s, typ, "dev", strings.Repeat("x", limit))
		if got, err := s.Read(typ, "dev"); err != nil || len(got) != limit {
			t.Errorf("Read(%s) at the limit = %d bytes, %v", typ, len(got), err)
		}
		// Write refuses this size, so the file is planted.
		if err := os.WriteFile(s.Path(typ, "dev"), []byte(strings.Repeat("x", limit+1)), 0o600); err != nil {
			t.Fatal(err)
		}
		if got, err := s.Read(typ, "dev"); err == nil || got != nil {
			t.Errorf("Read(%s) over the limit = %d bytes, %v", typ, len(got), err)
		}
	}
}

func TestProjectDir(t *testing.T) {
	t.Parallel()
	s, data, _ := setup(t)
	if got, want := s.ProjectDir(), filepath.Join(data, "projects", "app-1"); got != want {
		t.Errorf("ProjectDir = %q, want %q", got, want)
	}
}

func TestPersonalSymlinkIsRead(t *testing.T) {
	t.Parallel()
	s, _, _ := setup(t)
	target := filepath.Join(t.TempDir(), "dotfile")
	if err := os.WriteFile(target, []byte("mine"), 0o600); err != nil {
		t.Fatal(err)
	}
	path := s.Path(Personal, "dev")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Read(Personal, "dev"); err != nil || string(got) != "mine" {
		t.Errorf("Read = %q, %v", got, err)
	}
}

func TestNames(t *testing.T) {
	t.Parallel()
	s, _, _ := setup(t)
	if got, err := s.Names(); err != nil || len(got) != 0 {
		t.Fatalf("Names without folders = %v, %v", got, err)
	}
	write(t, s, Personal, "dev", "")
	write(t, s, Global, "dev", "")
	write(t, s, Team, "dev", "")
	write(t, s, Global, "aws", "")
	if err := s.SetDefault("dev"); err != nil {
		t.Fatal(err)
	}
	folder := filepath.Dir(s.Path(Personal, "dev"))
	for _, other := range []string{"trust.json", "Upper.yaml", ".dev.yaml", "old.yml", "notes"} {
		if err := os.WriteFile(filepath.Join(folder, other), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(folder, "folder.yaml"), 0o700); err != nil {
		t.Fatal(err)
	}
	want := map[string][]Type{"dev": {Global, Team, Personal}, "aws": {Global}}
	if got, err := s.Names(); err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("Names = %v, %v; want %v", got, err, want)
	}
}

func TestDefault(t *testing.T) {
	t.Parallel()
	s, data, root := setup(t)
	other := New(data, project.Project{Root: root, ID: "app-2"})
	check := func(s *Store, want string) {
		t.Helper()
		if got, err := s.Default(); err != nil || got != want {
			t.Errorf("Default = %q, %v; want %q", got, err, want)
		}
	}
	check(s, "")
	if err := s.SetDefault(""); err != nil {
		t.Errorf("clearing no default: %v", err)
	}
	if err := s.SetDefault("dev"); err != nil {
		t.Fatal(err)
	}
	check(s, "dev")
	check(other, "")
	path := filepath.Join(data, "projects", "app-1", "default")
	if got := mode(t, path); got != 0o600 {
		t.Errorf("default mode = %o, want 600", got)
	}
	// Edited by hand.
	if err := os.WriteFile(path, []byte("Not A Name\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Default(); err == nil {
		t.Errorf("Default = %q for an invalid file", got)
	}
	if err := s.SetDefault(""); err != nil {
		t.Fatal(err)
	}
	check(s, "")
}

// A vault that Read would refuse must never reach the disk.
func TestWriteRefusesWhatReadWould(t *testing.T) {
	t.Parallel()
	for _, typ := range types {
		s, _, _ := setup(t)
		if err := s.Write(typ, "dev", make([]byte, vault.MaxSize+1)); err == nil {
			t.Errorf("Write(%s) of %d bytes succeeded", typ, vault.MaxSize+1)
		}
		if _, err := os.Lstat(filepath.Dir(s.Path(typ, "dev"))); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("Write(%s) touched the disk: %v", typ, err)
		}
		write(t, s, typ, "dev", string(make([]byte, vault.MaxSize)))
		if _, err := s.Read(typ, "dev"); err != nil {
			t.Errorf("Read(%s) at the limit: %v", typ, err)
		}
	}
}
