package installer

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"iter"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"software/internal/catalog"
	"software/internal/store"
)

// Remove uninstalls name and forgets it. Files go first and the record last,
// so a failure leaves the record and running remove again finishes the job;
// a file that is already gone is not an error. Changed is false when only
// the record was dropped (a formula or a package that was there before us).
func (s *Service) Remove(ctx context.Context, name string) (Result, error) {
	if !catalog.ValidName(name) {
		return Result{}, fmt.Errorf("invalid software name %q", name)
	}
	unlock, err := s.Layout.Lock()
	if err != nil {
		return Result{}, err
	}
	defer unlock()
	st, err := s.Layout.LoadState()
	if err != nil {
		return Result{}, err
	}
	rec, ok := st.Records[name]
	if !ok {
		return Result{}, fmt.Errorf("%s is not installed", name)
	}

	res := Result{Name: name, Version: rec.Version, Changed: true}
	switch {
	case rec.Scope == "system" && rec.Preexisting:
		res.Changed, res.Reason = false, "package "+oneLine(rec.Package)+" left in place"
	case rec.Scope == "system":
		err = s.removeSystem(ctx, name, rec)
	case rec.Source == "brew":
		res.Changed, err = s.removeBrew(ctx, name, rec)
		if err == nil && !res.Changed {
			res.Reason = "formula left in place"
		}
	default:
		err = s.removeUser(name, rec, st)
	}
	if err != nil {
		return Result{}, err
	}

	delete(st.Records, name)
	if rec.Scope == "system" && rec.Preexisting {
		st.Released[name] = true
	}
	if err := s.Layout.SaveState(st); err != nil {
		return Result{}, fmt.Errorf("%s was removed but is still recorded (save state: %w); run remove again", name, err)
	}
	return res, nil
}

// removeBrew uninstalls the formula only if this plugin installed it, and
// reports whether it did.
func (s *Service) removeBrew(ctx context.Context, name string, rec store.Record) (bool, error) {
	if rec.Preexisting {
		s.log("info", "Leaving the brew formula in place: it was installed before this plugin", "formula", rec.Formula)
		return false, nil
	}
	// The name becomes a brew argument; one starting with "-" is an option.
	if !formulaRe.MatchString(rec.Formula) {
		return false, fmt.Errorf("%s: invalid recorded brew formula %q; remove it manually", name, rec.Formula)
	}
	look := s.LookPath
	if look == nil {
		look = exec.LookPath
	}
	if _, err := look("brew"); err != nil {
		return false, errors.New("Homebrew is not installed")
	}
	if s.Runner == nil {
		return false, errors.New("no command runner to run brew")
	}
	s.step(name, "Removing", rec.Version, "formula", rec.Formula)
	if _, err := (brewRunner{s.Runner}).Run(ctx, brewCmd("uninstall", rec.Formula)); err != nil {
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		// Uninstalled by hand already: what remove wanted is done.
		if formulaAbsent(err) {
			return true, nil
		}
		return false, fmt.Errorf("%s: brew uninstall: %w", name, err)
	}
	return true, nil
}

// removeUser deletes what a user-scope install created: links, desktop
// entries, the app and Opt/<name>.
func (s *Service) removeUser(name string, rec store.Record, st store.State) error {
	// The state file is plain JSON that anyone can edit, so every recorded
	// path is checked before the first delete, and none is followed outside
	// the folder the plugin writes to.
	if err := s.checkRecordPaths(name, rec, st); err != nil {
		return err
	}
	originals := s.OriginalFiles(rec)
	for _, l := range rec.Links {
		owner, _, err := s.ownerOf(l)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			continue
		case err != nil:
			return err
		case slices.Contains(originals, l):
		case linksInto(l, rec.VersionsDir):
		case owner != name:
			s.log("warn", "Left in place: not a link this plugin made for "+name, "path", l)
			continue
		}
		if err := removeGone(l); err != nil {
			return err
		}
	}
	for _, d := range rec.Desktop {
		if err := removeGone(d); err != nil {
			return err
		}
	}
	if rec.App != "" {
		// RemoveAll unlinks a symlink instead of following it.
		if err := os.RemoveAll(rec.App); err != nil {
			return err
		}
	}
	if rec.Init != "" {
		if err := s.dropInit(name); err != nil {
			return err
		}
	}
	if rec.VersionsDir != "" {
		if err := removeShared(rec.VersionsDir); err != nil {
			return err
		}
	}
	if isLoose(rec) {
		return nil // nothing was installed, so a folder there is not ours
	}
	return s.Layout.RemoveAll(name)
}

func linksInto(link, dir string) bool {
	_, ok := store.LinkInto(link, dir)
	return ok
}

func removeGone(p string) error {
	if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// checkRecordPaths accepts only the paths an install could have recorded.
// st lists the other installed software, whose entries must not be taken.
func (s *Service) checkRecordPaths(name string, rec store.Record, st store.State) error {
	refuse := func(kind, p string) error {
		return fmt.Errorf("%s: the recorded %s %q is not where this plugin installs; refusing to remove anything", name, kind, p)
	}
	for _, l := range rec.Links {
		if !directChild(s.Layout.Bin, l) {
			return refuse("link", l)
		}
		// These are files, not links that lead to their owner, so only a
		// command of this software counts.
		if bins := s.catalogBins(name); isLoose(rec) && len(bins) > 0 && !bins[filepath.Base(l)] {
			return refuse("file", l)
		}
	}
	for _, d := range rec.Desktop {
		base := filepath.Base(d)
		if !directChild(s.Layout.Desktop, d) || !strings.HasSuffix(base, ".desktop") || s.desktopOwner(base, st) != name {
			return refuse("desktop entry", d)
		}
	}
	if rec.VersionsDir != "" {
		if err := s.checkVersionsDir(name, rec.VersionsDir); err != nil {
			return err
		}
	}
	if rec.Init != "" && rec.Init != s.shellFile(name) {
		return refuse("shell script", rec.Init)
	}
	if rec.App != "" {
		base := filepath.Base(rec.App)
		if !directChild(s.Layout.Apps, rec.App) || !strings.HasSuffix(base, ".app") || base == ".app" {
			return refuse("app", rec.App)
		}
		if apps := s.catalogApps(name); len(apps) > 0 && !apps[strings.TrimSuffix(base, ".app")] {
			return refuse("app", rec.App)
		}
	}
	return nil
}

// desktopOwner returns the software an entry named <software>-<file> belongs
// to. Install writes that name, but "tool-x-a.desktop" fits both tool and
// tool-x, so the longest known name wins.
func (s *Service) desktopOwner(base string, st store.State) string {
	owner := ""
	for _, names := range []iter.Seq[string]{maps.Keys(s.Catalog), maps.Keys(st.Records)} {
		for n := range names {
			if len(n) > len(owner) && strings.HasPrefix(base, n+"-") {
				owner = n
			}
		}
	}
	return owner
}

// catalogApps lists the .app names (without the suffix) the catalog installs
// for name. Empty when it declares none or the software left the catalog;
// then only the folder and suffix checks apply.
func (s *Service) catalogApps(name string) map[string]bool {
	apps := map[string]bool{}
	for _, v := range s.Catalog[name].Versions {
		for _, a := range v.Artifacts {
			if a.App != "" {
				apps[a.App] = true
			}
		}
	}
	return apps
}

// directChild reports whether p is a clean absolute path right inside dir.
// The Clean check rejects "dir/x/.." and similar spellings.
func directChild(dir, p string) bool {
	return filepath.IsAbs(p) && filepath.Clean(p) == p && filepath.Dir(p) == filepath.Clean(dir)
}
