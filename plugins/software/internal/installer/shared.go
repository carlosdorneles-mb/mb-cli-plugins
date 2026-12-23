package installer

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"software/internal/catalog"
	"software/internal/store"
)

// A software with versions_dir in the catalog is kept where its own installer
// keeps it: each version is a file in that folder, and the command in Bin links
// to one of them. Both may write there, so the link says which version is
// active, and the state file only which files this plugin put there.

// workName is the folder, next to the versions, where this plugin builds one.
const workName = ".mb"

// versionsDir is the shared folder of name, "" when it is kept under Opt.
func (s *Service) versionsDir(name string) string {
	rest, ok := strings.CutPrefix(s.Catalog[name].VersionsDir, catalog.ShareDir)
	if !ok || s.Layout.Share == "" || !filepath.IsLocal(rest) {
		return ""
	}
	return filepath.Join(s.Layout.Share, rest)
}

// sharedVersion is the version in the shared folder that the command of name
// links to, "" when there is none there.
func (s *Service) sharedVersion(name string) (link, version string) {
	dir := s.versionsDir(name)
	if dir == "" {
		return "", ""
	}
	for b := range s.catalogBins(name) {
		link = filepath.Join(s.Layout.Bin, b)
		v, ok := store.LinkInto(link, dir)
		if !ok || !catalog.VersionFile(v) {
			continue
		}
		if fi, err := os.Lstat(filepath.Join(dir, v)); err == nil && fi.Mode().IsRegular() {
			return link, v
		}
	}
	return "", ""
}

// sharedFiles lists the versions in dir, a folder that a record names.
func sharedFiles(dir string) ([]string, error) {
	if dir == "" {
		return nil, nil
	}
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var files []string
	for _, e := range entries {
		if e.Type().IsRegular() && catalog.VersionFile(e.Name()) {
			files = append(files, filepath.Join(dir, e.Name()))
		}
	}
	return files, nil
}

// NotOurs returns what a remove of rec would delete and this plugin did not
// install.
func (s *Service) NotOurs(rec store.Record) []string {
	files := s.OriginalFiles(rec)
	if rec.VersionsDir == "" {
		return files
	}
	if isLoose(rec) {
		files = slices.Clone(rec.Links)
	}
	versions, _ := sharedFiles(rec.VersionsDir) // the remove reports the error
	for _, f := range versions {
		if v := filepath.Base(f); isLoose(rec) || v != rec.Version && v != rec.Previous {
			files = append(files, f)
		}
	}
	return files
}

// checkVersionsDir accepts only a folder that the catalog could have named: the
// state file is plain JSON, and remove deletes files in it.
func (s *Service) checkVersionsDir(name, dir string) error {
	want := s.versionsDir(name)
	rel, err := filepath.Rel(filepath.Clean(s.Layout.Share), dir)
	ok := err == nil && filepath.IsAbs(dir) && filepath.Clean(dir) == dir &&
		filepath.IsLocal(rel) && strings.Contains(filepath.ToSlash(rel), "/")
	if !ok || want != "" && dir != want {
		return fmt.Errorf("%s: the recorded folder %q is not where this plugin installs; refusing to remove anything", name, dir)
	}
	return plainDirOrAbsent(dir)
}

// removeShared deletes the versions in dir, and dir itself once it is empty.
func removeShared(dir string) error {
	files, err := sharedFiles(dir)
	if err != nil {
		return err
	}
	for _, f := range files {
		if err := removeGone(f); err != nil {
			return err
		}
	}
	tidyShared(dir)
	return nil
}

// tidyShared drops the work folder and what is empty after a remove or a failed
// first install. The caller holds the lock, so nothing else is using it.
func tidyShared(dir string) {
	parent := filepath.Dir(dir)
	_ = os.RemoveAll(filepath.Join(parent, workName))
	// Remove refuses a folder that still has something in it.
	_ = os.Remove(dir)
	_ = os.Remove(parent)
}
