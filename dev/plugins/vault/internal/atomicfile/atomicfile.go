// Package atomicfile writes files that are never seen half written.
package atomicfile

import (
	"os"
	"path/filepath"
)

// Write replaces path with data, with exactly the given mode. The folder must
// exist. A symlink at path is replaced, not followed.
func Write(path string, data []byte, mode os.FileMode) (err error) {
	f, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			f.Close()
			os.Remove(f.Name())
		}
	}()
	if err := f.Chmod(mode); err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

// PrivateDir creates dir, readable only by its owner.
func PrivateDir(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	// MkdirAll keeps the mode of a folder that already exists.
	return os.Chmod(dir, 0o700)
}
