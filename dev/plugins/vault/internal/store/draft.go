package store

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
)

// Draft writes a private copy of a vault for an editor to change, in a folder of
// its own next to the vault: what the editor leaves around, such as a backup,
// holds the same secrets and goes away with it. The dot in front keeps the folder
// from being taken for a vault.
func (s *Store) Draft(t Type, name string, data []byte) (path string, remove func(), err error) {
	target, err := s.file(t, name)
	if err != nil {
		return "", nil, err
	}
	dir, err := os.MkdirTemp(filepath.Dir(target), ".edit-*") // 0700
	if err != nil {
		return "", nil, err
	}
	remove = func() { os.RemoveAll(dir) }
	if t == Team {
		// The folder can stay, with a text that was not saved or after a kill, and it
		// must not go to git.
		err = os.WriteFile(filepath.Join(dir, ".gitignore"), []byte("*\n"), 0o600)
	}
	path = filepath.Join(dir, name+ext)
	if err == nil {
		err = os.WriteFile(path, data, 0o600)
	}
	if err != nil {
		remove()
		return "", nil, err
	}
	return path, remove, nil
}

// KeepDraft reports whether the copy has something that the vault does not. What
// stays on the disk is private, whatever the editor made of the file.
func KeepDraft(path string, original []byte) bool {
	f, err := openDraft(path)
	if err != nil {
		return !errors.Is(err, fs.ErrNotExist)
	}
	defer f.Close()
	data, err := readRegular(f, path)
	if err == nil && bytes.Equal(data, original) {
		return false
	}
	_ = f.Chmod(0o600) // the folder already keeps others out
	return true
}

// ReadDraft returns the copy as the editor left it: maybe another file at the
// same path, but never a link to somewhere else.
func ReadDraft(path string) ([]byte, error) {
	f, err := openDraft(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return readRegular(f, path)
}

func openDraft(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
}
