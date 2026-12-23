package installer

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"software/internal/extract"
	"software/internal/store"
)

// desktopSwap holds the launcher entries of an unpacked deb between staging
// and the commit point. The entries are written to a temporary folder first
// and renamed into place together, with every file they replace set aside, so
// a failed install leaves the previous launchers exactly as they were. The
// nil value (no entries) does nothing.
type desktopSwap struct {
	tmp, bak string
	dests    []string
	applied  []appliedEntry
}

type appliedEntry struct {
	dest   string
	backed bool
}

// stageDesktops renders the entries from staging. Exec= and Icon= name dir,
// the final folder, because that is where the tree will be after the swap.
// An entry may only replace a file the previous install recorded (prev):
// anything else at that path is the person's own launcher. The names come
// from the package, so this is the first point where they are known.
func (s *Service) stageDesktops(name, dir, staging string, p plan, prev []string) (*desktopSwap, error) {
	if p.art.Format != "deb" {
		return nil, nil
	}
	if err := os.MkdirAll(s.Layout.Desktop, 0o755); err != nil {
		return nil, err
	}
	tmp, err := os.MkdirTemp(s.Layout.Desktop, ".stage-")
	if err != nil {
		return nil, err
	}
	d := &desktopSwap{tmp: tmp}
	paths, err := extract.WriteDesktopFrom(staging, dir, tmp, name)
	if err != nil {
		d.drop()
		return nil, err
	}
	for _, f := range paths {
		dest := filepath.Join(s.Layout.Desktop, filepath.Base(f))
		if _, err := os.Lstat(dest); err == nil && !slices.Contains(prev, dest) {
			d.drop()
			return nil, &store.ForeignFileError{Path: dest}
		} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
			d.drop()
			return nil, err
		}
		d.dests = append(d.dests, dest)
	}
	return d, nil
}

// apply moves the staged entries into the desktop folder.
func (d *desktopSwap) apply() error {
	if d == nil || len(d.dests) == 0 {
		return nil
	}
	bak, err := os.MkdirTemp(filepath.Dir(d.dests[0]), ".bak-")
	if err != nil {
		return err
	}
	d.bak = bak
	for _, dest := range d.dests {
		base := filepath.Base(dest)
		e := appliedEntry{dest: dest}
		if _, err := os.Lstat(dest); err == nil {
			if err := os.Rename(dest, filepath.Join(bak, base)); err != nil {
				return err
			}
			e.backed = true
		}
		d.applied = append(d.applied, e)
		if err := os.Rename(filepath.Join(d.tmp, base), dest); err != nil {
			return err
		}
	}
	return nil
}

// undo puts every replaced entry back and removes the new ones.
func (d *desktopSwap) undo() {
	if d == nil {
		return
	}
	for i := len(d.applied) - 1; i >= 0; i-- {
		e := d.applied[i]
		_ = os.Remove(e.dest)
		if e.backed {
			_ = os.Rename(filepath.Join(d.bak, filepath.Base(e.dest)), e.dest)
		}
	}
	d.applied = nil
	d.drop()
}

func (d *desktopSwap) commit() {
	if d != nil {
		d.drop()
	}
}

func (d *desktopSwap) drop() {
	_ = os.RemoveAll(d.tmp)
	if d.bak != "" {
		_ = os.RemoveAll(d.bak)
	}
}

func (d *desktopSwap) paths() []string {
	if d == nil {
		return nil
	}
	return d.dests
}

// removeStaleDesktops deletes entries the previous version created and this
// one does not. Only files named <name>-* directly in the desktop folder are
// touched, whatever the state file says.
func (s *Service) removeStaleDesktops(name string, old, current []string) {
	keep := map[string]bool{}
	for _, d := range current {
		keep[d] = true
	}
	for _, d := range old {
		if keep[d] || filepath.Dir(d) != filepath.Clean(s.Layout.Desktop) || !strings.HasPrefix(filepath.Base(d), name+"-") {
			continue
		}
		_ = os.Remove(d)
	}
}
