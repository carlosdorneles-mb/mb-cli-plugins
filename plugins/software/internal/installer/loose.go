package installer

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"

	"software/internal/catalog"
	"software/internal/store"
)

// isLoose reports whether rec stands for plain files in Bin that something
// else put where this plugin makes its links. The first install over them
// turns it into an ordinary record.
func isLoose(rec store.Record) bool {
	return rec.Preexisting && rec.Scope == "user" && rec.Source != "brew"
}

// LooseFiles returns the commands of name that are plain files in Bin, or none
// when one of them is a link: a link belongs to another installer, which keeps
// its own folder and its own record of it. Only a link into the versions_dir of
// the catalog counts, since that is this plugin's folder too. A uv, apt or brew
// source has none either, because its commands are only launchers.
func (s *Service) LooseFiles(name string) []string {
	sw := s.Catalog[name]
	target, ok := sw.RecommendedFor(s.CurrentHost())
	ver := sw.Versions[target]
	if !ok || sw.Shell() || ver.Source != "github" && ver.Source != "url" ||
		sw.ScopeFor(target, s.CurrentPlatform()) == "system" {
		return nil
	}
	if link, _ := s.sharedVersion(name); link != "" {
		return []string{link}
	}
	art, _ := ver.ArtifactFor(s.CurrentPlatform())
	var files []string
	for _, b := range art.Bin {
		p := filepath.Join(s.Layout.Bin, path.Base(b))
		fi, err := os.Lstat(p)
		switch {
		case errors.Is(err, fs.ErrNotExist):
		case err != nil || !fi.Mode().IsRegular():
			return nil
		default:
			files = append(files, p)
		}
	}
	return files
}

// AdoptFiles records the loose files of name, which are at version have. It
// touches only the state file. As in Adopt, files that are not behind the
// catalog take the catalog version, unless theirs was revoked.
func (s *Service) AdoptFiles(name, have string) (Result, error) {
	res := Result{Name: name, Version: have}
	unlock, err := s.Layout.Lock()
	if err != nil {
		return res, err
	}
	defer unlock()
	st, err := s.Layout.LoadState()
	if err != nil {
		return res, err
	}
	if _, recorded := st.Records[name]; recorded {
		return res, nil
	}
	files := s.LooseFiles(name)
	version := s.recordedAs(name, have)
	if len(files) == 0 || !catalog.ValidVersion(version) {
		return res, fmt.Errorf("%s: cannot manage the copy in %s", name, s.Layout.Bin)
	}
	target, _ := s.Catalog[name].RecommendedFor(s.CurrentHost())
	st.Records[name] = store.Record{
		Name: name, Version: version, Scope: "user", Source: s.Catalog[name].Versions[target].Source,
		Links: files, Preexisting: true,
	}
	if link, _ := s.sharedVersion(name); link != "" {
		rec := st.Records[name]
		rec.VersionsDir = s.versionsDir(name)
		st.Records[name] = rec
	}
	if err := s.Layout.SaveState(st); err != nil {
		return res, fmt.Errorf("save state: %w", err)
	}
	res.Adopted, res.Reason = true, "now managed by mb"
	return res, nil
}

// recordedAs is the version to record for loose files at have.
func (s *Service) recordedAs(name, have string) string {
	if v := s.RevokedVersion(name, have); v != "" {
		return v
	}
	target, ok := s.Catalog[name].RecommendedFor(s.CurrentHost())
	if ok && catalog.CompareInstalled(have, target) >= 0 {
		return target
	}
	return have
}

// OriginalFiles returns the files of rec that this plugin did not install and
// that are still there. Only those may be replaced or removed.
func (s *Service) OriginalFiles(rec store.Record) []string {
	if !isLoose(rec) {
		return nil
	}
	return slices.DeleteFunc(slices.Clone(rec.Links), func(p string) bool {
		fi, err := os.Lstat(p)
		return err != nil || !fi.Mode().IsRegular()
	})
}

// looseVersion asks the files of rec for their version, since their own
// updater may have moved them. It is "" when they do not tell.
func (s *Service) looseVersion(ctx context.Context, rec store.Record) string {
	sw := s.Catalog[rec.Name]
	target, _ := sw.RecommendedFor(s.CurrentHost())
	command := s.versionCommand(sw, target)
	if len(command) == 0 {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, versionTimeout)
	defer cancel()
	for _, p := range s.OriginalFiles(rec) {
		if filepath.Base(p) == command[0] {
			return s.commandVersion(ctx, p, command)
		}
	}
	return ""
}

// catalogBins lists the commands the catalog installs for name. It is empty
// when the software left the catalog.
func (s *Service) catalogBins(name string) map[string]bool {
	bins := map[string]bool{}
	for _, v := range s.Catalog[name].Versions {
		for _, a := range v.Artifacts {
			for _, b := range a.Bin {
				bins[path.Base(b)] = true
			}
		}
	}
	return bins
}
