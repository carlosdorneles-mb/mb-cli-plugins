// Package store keeps the vault files of a project and the global ones.
package store

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"vault/internal/atomicfile"
	"vault/internal/project"
	"vault/internal/vault"
)

// Type is who a vault is for.
type Type string

// The types of vault.
const (
	Personal Type = "personal"
	Team     Type = "team"
	Global   Type = "global"
)

// mergeOrder goes from the weakest to the strongest.
var mergeOrder = []Type{Global, Team, Personal}

const ext = ".yaml"

// Store reads and writes the vaults. Who writes what it made of a content it read
// holds Lock from one to the other.
type Store struct {
	data    string
	project project.Project
}

// New returns the store of a project; data is the folder of the plugin.
func New(data string, p project.Project) *Store { return &Store{data: data, project: p} }

// ProjectDir is the personal folder of the project.
func (s *Store) ProjectDir() string { return filepath.Join(s.data, "projects", s.project.ID) }

func (s *Store) folder(t Type) string {
	switch t {
	case Personal:
		return s.ProjectDir()
	case Team:
		return filepath.Join(s.project.Root, ".mb", "vaults")
	case Global:
		return filepath.Join(s.data, "global")
	}
	return ""
}

// Lock keeps the other commands of the plugin from changing the vaults of a type,
// and with Personal or Team also the default of the project, until unlock. Never
// hold it while a question or an editor is open.
func (s *Store) Lock(ctx context.Context, t Type) (unlock func(), err error) {
	dir := s.data
	if t != Global {
		// Private for the team too: the repository must not get a lock file.
		dir = s.ProjectDir()
	}
	return atomicfile.Lock(ctx, filepath.Join(dir, "lock"))
}

// Path returns where the vault is; name must be valid.
func (s *Store) Path(t Type, name string) string {
	return filepath.Join(s.folder(t), name+ext)
}

// file is Path for the methods that touch the disk.
func (s *Store) file(t Type, name string) (string, error) {
	switch {
	case !vault.ValidName(name):
		return "", vault.ErrName
	case s.folder(t) == "":
		return "", errors.New("unknown vault type")
	}
	path := s.Path(t, name)
	if t == Team {
		return path, s.refuseLinks(path)
	}
	return path, nil
}

// The repository chooses what is under its root, so no link there is followed:
// it could make a read or a write reach any file of the person.
func (s *Store) refuseLinks(path string) error {
	mb := filepath.Join(s.project.Root, ".mb")
	for _, part := range []string{mb, filepath.Join(mb, "vaults"), path} {
		info, err := os.Lstat(part)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			return nil
		case err != nil:
			return err
		case info.Mode()&fs.ModeSymlink != 0:
			return fmt.Errorf("%s is a symbolic link, which a team vault cannot use", part)
		}
	}
	return nil
}

// Read returns the content of a vault, or fs.ErrNotExist.
func (s *Store) Read(t Type, name string) ([]byte, error) {
	path, err := s.file(t, name)
	if err != nil {
		return nil, err
	}
	var f *os.File
	if t == Team {
		f, err = s.openTeam(name + ext)
	} else {
		// Opening a pipe would otherwise wait for a writer.
		f, err = os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return readRegular(f, path)
}

func readRegular(f *os.File, path string) ([]byte, error) {
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", path)
	}
	data, err := io.ReadAll(io.LimitReader(f, vault.MaxSize+1))
	if err != nil {
		return nil, err
	}
	if len(data) > vault.MaxSize {
		return nil, fmt.Errorf("%s is larger than %d bytes", path, vault.MaxSize)
	}
	return data, nil
}

// openTeam opens a file of the team folder without going through any link,
// even one made while it runs: what is opened must be what Lstat saw, one path
// element at a time. os.Root keeps all of it inside the project, but it follows
// the links that stay there, O_NOFOLLOW or not.
func (s *Store) openTeam(file string) (*os.File, error) {
	dir, err := os.OpenRoot(s.project.Root)
	if err != nil {
		return nil, err
	}
	defer func() { dir.Close() }()
	changed := func(part string) error {
		return fmt.Errorf("%s in %s is a symbolic link or changed while being read", part, s.folder(Team))
	}
	for _, part := range []string{".mb", "vaults"} {
		seen, err := dir.Lstat(part)
		if err != nil {
			return nil, err
		}
		if !seen.IsDir() {
			return nil, changed(part)
		}
		next, err := dir.OpenRoot(part)
		if err != nil {
			return nil, err
		}
		dir.Close()
		dir = next
		if opened, err := dir.Stat("."); err != nil || !os.SameFile(seen, opened) {
			return nil, changed(part)
		}
	}
	seen, err := dir.Lstat(file)
	if err != nil {
		return nil, err
	}
	f, err := dir.OpenFile(file, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	if opened, err := f.Stat(); err != nil || !os.SameFile(seen, opened) {
		f.Close()
		return nil, changed(file)
	}
	return f, nil
}

// Write creates or replaces a vault.
func (s *Store) Write(t Type, name string, data []byte) error {
	path, err := s.file(t, name)
	if err != nil {
		return err
	}
	if len(data) > vault.MaxSize {
		return fmt.Errorf("%s would be larger than %d bytes", path, vault.MaxSize)
	}
	if t == Team {
		// Shared through git, so as open as any file of the repository.
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		return atomicfile.Write(path, data, 0o644)
	}
	if err := atomicfile.PrivateDir(filepath.Dir(path)); err != nil {
		return err
	}
	return atomicfile.Write(path, data, 0o600)
}

// Remove deletes a vault, or returns fs.ErrNotExist.
func (s *Store) Remove(t Type, name string) error {
	path, err := s.file(t, name)
	if err != nil {
		return err
	}
	return os.Remove(path)
}

// Names returns every vault with its types, in merge order.
func (s *Store) Names() (map[string][]Type, error) {
	names := map[string][]Type{}
	for _, t := range mergeOrder {
		entries, err := s.entries(t)
		if err != nil {
			return nil, err
		}
		for _, entry := range entries {
			name, ok := strings.CutSuffix(entry.Name(), ext)
			if ok && !entry.IsDir() && vault.ValidName(name) {
				names[name] = append(names[name], t)
			}
		}
	}
	return names, nil
}

// Misnamed returns the files of the team folder that look like vaults and are
// not, because of their names. Names leaves them out.
func (s *Store) Misnamed() ([]string, error) {
	entries, err := s.entries(Team)
	if err != nil {
		return nil, err
	}
	var files []string
	for _, entry := range entries {
		file := entry.Name()
		suffix := filepath.Ext(file)
		if entry.IsDir() || strings.HasPrefix(file, ".") || !strings.EqualFold(suffix, ext) && !strings.EqualFold(suffix, ".yml") {
			continue
		}
		if name, ok := strings.CutSuffix(file, ext); !ok || !vault.ValidName(name) {
			files = append(files, file)
		}
	}
	return files, nil
}

// entries returns what is in the folder of a type, which may not exist.
func (s *Store) entries(t Type) ([]os.DirEntry, error) {
	if t == Team {
		if err := s.refuseLinks(s.folder(t)); err != nil {
			return nil, err
		}
	}
	entries, err := os.ReadDir(s.folder(t))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	return entries, err
}

// The default is personal: it never goes to git.
func (s *Store) defaultPath() string { return filepath.Join(s.ProjectDir(), "default") }

// Default returns the default vault of the project, or "".
func (s *Store) Default() (string, error) {
	data, err := os.ReadFile(s.defaultPath())
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	name := strings.TrimSpace(string(data))
	if !vault.ValidName(name) {
		return "", fmt.Errorf("%s does not hold a vault name", s.defaultPath())
	}
	return name, nil
}

// SetDefault sets the default vault of the project; "" clears it.
func (s *Store) SetDefault(name string) error {
	if name == "" {
		if err := os.Remove(s.defaultPath()); !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}
	if !vault.ValidName(name) {
		return vault.ErrName
	}
	if err := atomicfile.PrivateDir(s.ProjectDir()); err != nil {
		return err
	}
	return atomicfile.Write(s.defaultPath(), []byte(name+"\n"), 0o600)
}
