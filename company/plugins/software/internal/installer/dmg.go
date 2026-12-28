package installer

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"software/internal/store"
)

// appPath is where the app of a dmg or zip lands.
func (s *Service) appPath(p plan) string {
	return filepath.Join(s.Layout.Apps, p.app+".app")
}

// intactExtras covers what a version folder alone cannot show: the app of a
// dmg, the launcher entries of a deb and the script the shell loads, any of
// which can be deleted by hand. The state file would otherwise call the
// install done.
func intactExtras(p plan, rec store.Record) bool {
	if (p.app != "" && rec.App == "") || (p.init != "" && rec.Init == "") {
		return false
	}
	for _, path := range append([]string{rec.App, rec.Init}, rec.Desktop...) {
		if path == "" {
			continue
		}
		if _, err := os.Lstat(path); err != nil {
			return false
		}
	}
	return true
}

// checkApp refuses, before any download, an app slot that holds something this
// plugin did not install: replacing a user's own copy is not ours to decide.
func (s *Service) checkApp(p plan, prev store.Record, had bool) error {
	if p.app == "" {
		return nil
	}
	dest := s.appPath(p)
	fi, err := os.Lstat(dest)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !fi.IsDir() {
		return fmt.Errorf("%s is not an app folder; move it away first", dest)
	}
	if !had || prev.App != dest {
		return fmt.Errorf("%s exists and was not installed by this plugin; move it away first", dest)
	}
	return nil
}

// appSwap is the placed app plus what is needed to take it back. The zero
// value (no app) does nothing.
type appSwap struct {
	dest   string
	placed bool
	moved  []movedApp
	// tmp is a throwaway folder for backups of the same version; backups of an
	// older version live in its folder under Opt and stay.
	tmp string
}

type movedApp struct{ from, to string }

func (a *appSwap) path() string {
	if a == nil {
		return ""
	}
	return a.dest
}

// ownApp reports whether the recorded app path is something this plugin may
// move: a plain .app folder directly in Apps.
func (s *Service) ownApp(path string) bool {
	if path == "" || filepath.Dir(path) != filepath.Clean(s.Layout.Apps) || !strings.HasSuffix(path, ".app") {
		return false
	}
	fi, err := os.Lstat(path)
	return err == nil && fi.IsDir()
}

// placeApp moves staging/<app>.app to Layout.Apps. The recorded app (the same
// slot, or another one when the app name changed) goes to the previous
// version's folder under Opt first (a temporary folder when it is the same
// version), so it can be put back if anything later fails.
func (s *Service) placeApp(p plan, optName, staging string, prev store.Record, had bool) (*appSwap, error) {
	a := &appSwap{}
	if p.app != "" {
		a.dest = s.appPath(p)
		if err := os.MkdirAll(s.Layout.Apps, 0o755); err != nil {
			return nil, err
		}
	}
	if had && s.ownApp(prev.App) {
		if err := a.aside(prev.App, p, optName, prev); err != nil {
			a.undo()
			return nil, err
		}
	}
	if p.app == "" {
		return a, nil
	}
	if _, err := os.Lstat(a.dest); err == nil {
		a.undo()
		return nil, fmt.Errorf("%s exists and was not installed by this plugin; move it away first", a.dest)
	} else if !errors.Is(err, fs.ErrNotExist) {
		a.undo()
		return nil, err
	}
	if err := os.Rename(filepath.Join(staging, p.app+".app"), a.dest); err != nil {
		a.undo()
		// Rename cannot cross filesystems; the app is never copied twice.
		return nil, fmt.Errorf("place %s: %w (Opt and the Applications folder must be on one filesystem)", a.dest, err)
	}
	a.placed = true
	return a, nil
}

func (a *appSwap) aside(from string, p plan, optName string, prev store.Record) error {
	var base string
	if prev.Version != p.version {
		base = filepath.Join(optName, prev.Version)
		if err := os.MkdirAll(base, 0o755); err != nil {
			return err
		}
	} else {
		if a.tmp == "" {
			tmp, err := os.MkdirTemp(optName, ".replaced-")
			if err != nil {
				return err
			}
			a.tmp = tmp
		}
		base = a.tmp
	}
	to := filepath.Join(base, filepath.Base(from))
	// A leftover under the previous version's folder is ours and stale.
	if err := os.RemoveAll(to); err != nil {
		return err
	}
	if err := os.Rename(from, to); err != nil {
		return err
	}
	a.moved = append(a.moved, movedApp{from: from, to: to})
	return nil
}

// undo removes the new app and puts the old ones back.
func (a *appSwap) undo() {
	if a == nil {
		return
	}
	if a.placed {
		_ = os.RemoveAll(a.dest)
		a.placed = false
	}
	for i := len(a.moved) - 1; i >= 0; i-- {
		_ = os.Rename(a.moved[i].to, a.moved[i].from)
	}
	a.moved = nil
	a.drop()
}

// commit forgets the rollback; a temporary backup is deleted.
func (a *appSwap) commit() {
	if a != nil {
		a.drop()
	}
}

func (a *appSwap) drop() {
	if a.tmp != "" {
		_ = os.RemoveAll(a.tmp)
		a.tmp = ""
	}
}
