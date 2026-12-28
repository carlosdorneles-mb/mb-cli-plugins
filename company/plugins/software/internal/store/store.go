// Package store owns the on-disk layout of the plugin: where versions live,
// the state file, the lock and the symlinks that activate a version. It is the
// only code that decides what may be overwritten under the user's home.
package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math/rand/v2"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"

	"software/internal/catalog"
)

// ErrLocked is returned by Lock when another command holds the lock.
var ErrLocked = errors.New("another software command is running")

// ForeignFileError reports a destination in Bin that the plugin did not create.
type ForeignFileError struct{ Path string }

func (e *ForeignFileError) Error() string {
	return fmt.Sprintf("%s exists and was not installed by this plugin; move it away first", e.Path)
}

// Layout holds the directories the plugin touches.
type Layout struct{ Opt, Bin, Apps, Desktop, Share, Data string }

// Record is what the state file remembers about one installed software.
type Record struct {
	Name     string `json:"name"`
	Version  string `json:"version"`
	Previous string `json:"previous,omitempty"`
	Scope    string `json:"scope"`
	Source   string `json:"source"`
	Pinned   bool   `json:"pinned,omitempty"`
	// Links are paths in Bin; Desktop are the .desktop files created.
	Links   []string `json:"links,omitempty"`
	Desktop []string `json:"desktop,omitempty"`
	App     string   `json:"app,omitempty"`
	// Init is the script under Data/shell that loads the software.
	Init string `json:"init,omitempty"`
	// Package and Format are set for scope system only: Package is the apt
	// name a later remove passes to dpkg, Format tells deb from pkg.
	Package string `json:"package,omitempty"`
	Format  string `json:"format,omitempty"`
	// Formula is the brew formula. Preexisting marks what was installed before
	// this plugin recorded it. Remove leaves a formula or a system package in
	// place; with scope user, Links are the plain files that were there.
	Formula     string `json:"formula,omitempty"`
	Preexisting bool   `json:"preexisting,omitempty"`
	// Companion marks one that was installed along with another software, not
	// asked for by name, so removing that other may offer to remove it too.
	Companion bool `json:"companion,omitempty"`
	// VersionsDir is the folder, shared with the software's own installer, that
	// holds the versions as files. It is empty for one under Opt.
	VersionsDir string `json:"versions_dir,omitempty"`
}

// State is the content of the state file. The keys are lowercase; files
// written before the tags existed still load, because encoding/json matches
// keys case-insensitively.
type State struct {
	Records map[string]Record `json:"records"`
	// Released names the system packages the person took from this plugin with
	// remove. They are still on the machine, and only an update or install by
	// name records them again.
	Released map[string]bool `json:"released,omitempty"`
}

// BinLink maps a file name in Bin to a path relative to the version directory.
type BinLink struct{ Name, Rel string }

// NewLayout derives the layout from HOME and MB_PLUGIN_DATA.
func NewLayout(getenv func(string) string) (Layout, error) {
	home, data := getenv("HOME"), getenv("MB_PLUGIN_DATA")
	if home == "" {
		return Layout{}, errors.New("HOME is not set")
	}
	if data == "" {
		return Layout{}, errors.New("MB_PLUGIN_DATA is not set")
	}
	return Layout{
		Opt:     filepath.Join(home, ".local", "opt"),
		Bin:     filepath.Join(home, ".local", "bin"),
		Apps:    filepath.Join(home, "Applications"),
		Desktop: filepath.Join(home, ".local", "share", "applications"),
		Share:   filepath.Join(home, ".local", "share"),
		Data:    data,
	}, nil
}

func (l Layout) statePath() string { return filepath.Join(l.Data, "state.json") }

func (l Layout) ensureData() error { return os.MkdirAll(l.Data, 0o700) }

// LoadState reads the state file; a missing file is an empty state.
func (l Layout) LoadState() (State, error) {
	b, err := os.ReadFile(l.statePath())
	if errors.Is(err, fs.ErrNotExist) {
		return State{Records: map[string]Record{}, Released: map[string]bool{}}, nil
	}
	if err != nil {
		return State{}, fmt.Errorf("read state: %w", err)
	}
	var s State
	if err := json.Unmarshal(b, &s); err != nil {
		return State{}, fmt.Errorf("parse state: %w", err)
	}
	if s.Records == nil {
		s.Records = map[string]Record{}
	}
	if s.Released == nil {
		s.Released = map[string]bool{}
	}
	return s, nil
}

// SaveState writes through a temp file and rename so a crash never leaves a
// half-written state.
func (l Layout) SaveState(s State) error {
	if err := l.ensureData(); err != nil {
		return err
	}
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(l.Data, ".state-*") // CreateTemp creates with 0600.
	if err != nil {
		return err
	}
	tmp := f.Name()
	_, werr := f.Write(b)
	cerr := f.Close()
	if err := errors.Join(werr, cerr); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Chmod(tmp, 0o600); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, l.statePath()); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// Lock takes a non-blocking exclusive flock on Data/lock. The returned func
// releases it and is safe to call more than once.
func (l Layout) Lock() (func(), error) {
	if err := l.ensureData(); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(l.Data, "lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, ErrLocked
		}
		return nil, err
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
			_ = f.Close()
		})
	}, nil
}

// VersionDir returns Opt/<name>/<version> after validating both parts.
func (l Layout) VersionDir(name, version string) (string, error) {
	if !catalog.ValidName(name) {
		return "", fmt.Errorf("invalid software name %q", name)
	}
	if !catalog.ValidVersion(version) {
		return "", fmt.Errorf("invalid version %q", version)
	}
	return filepath.Join(l.Opt, name, version), nil
}

// ours reports whether the symlink at dest points inside Opt. The check is
// lexical on purpose: the target may have been deleted by hand and must still
// count as ours so it can be repaired.
func (l Layout) ours(dest string) (bool, error) {
	target, err := os.Readlink(dest)
	if err != nil {
		return false, nil // not a symlink
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(filepath.Dir(dest), target)
	}
	rel, err := filepath.Rel(filepath.Clean(l.Opt), filepath.Clean(target))
	if err != nil {
		return false, nil
	}
	return rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)), nil
}

func validBinLink(b BinLink) error {
	if b.Name == "" || b.Name == "." || b.Name == ".." || b.Name != filepath.Base(b.Name) ||
		strings.ContainsAny(b.Name, `/\`) {
		return fmt.Errorf("invalid bin name %q", b.Name)
	}
	if b.Rel == "" || !fs.ValidPath(b.Rel) || b.Rel == "." {
		return fmt.Errorf("invalid bin path %q", b.Rel)
	}
	return nil
}

// Activate points Bin/<bin.Name> at the version directory for every bin. It is
// all-or-nothing on validation: no destination is touched unless all of them
// are free, already ours or in replace, the plain files the caller took over.
func (l Layout) Activate(name, version string, bins []BinLink, replace ...string) error {
	dir, err := l.VersionDir(name, version)
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, b := range bins {
		if err := validBinLink(b); err != nil {
			return err
		}
		if seen[b.Name] {
			return fmt.Errorf("duplicate bin name %q", b.Name)
		}
		seen[b.Name] = true
	}
	for _, b := range bins {
		dest := filepath.Join(l.Bin, b.Name)
		if _, err := os.Lstat(dest); errors.Is(err, fs.ErrNotExist) {
			continue
		} else if err != nil {
			return err
		}
		if ok, _ := l.ours(dest); !ok && !slices.Contains(replace, dest) {
			return &ForeignFileError{Path: dest}
		}
	}
	targets := make([]string, len(bins))
	for i, b := range bins {
		targets[i] = filepath.Join(dir, filepath.FromSlash(path.Clean(b.Rel)))
	}
	return l.link(bins, targets)
}

// ActivateFile points Bin/<name> at file. The destination must be free, ours,
// in replace, or a link to another file in the folder of file.
func (l Layout) ActivateFile(name, file string, replace ...string) error {
	bins := []BinLink{{Name: name, Rel: name}}
	if err := validBinLink(bins[0]); err != nil {
		return err
	}
	dest := filepath.Join(l.Bin, name)
	if _, err := os.Lstat(dest); err == nil {
		_, sibling := LinkInto(dest, filepath.Dir(file))
		if ok, _ := l.ours(dest); !ok && !sibling && !slices.Contains(replace, dest) {
			return &ForeignFileError{Path: dest}
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return l.link(bins, []string{file})
}

// LinkInto returns the name of the entry right inside dir that the symlink at
// dest points to. It is lexical, as ours is.
func LinkInto(dest, dir string) (name string, ok bool) {
	target, err := os.Readlink(dest)
	if err != nil || dir == "" {
		return "", false
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(filepath.Dir(dest), target)
	}
	target = filepath.Clean(target)
	return filepath.Base(target), filepath.Dir(target) == filepath.Clean(dir)
}

// link makes, or replaces, Bin/<name> of each of bins as a symlink to the
// target at the same index.
func (l Layout) link(bins []BinLink, targets []string) error {
	if err := os.MkdirAll(l.Bin, 0o755); err != nil {
		return err
	}
	// Stage every temp symlink first so a failure here changes no destination.
	type swap struct{ tmp, dest string }
	var staged []swap
	cleanup := func() {
		for _, s := range staged {
			_ = os.Remove(s.tmp)
		}
	}
	for i, b := range bins {
		dest := filepath.Join(l.Bin, b.Name)
		tmp, err := tempSymlink(l.Bin, b.Name, targets[i])
		if err != nil {
			cleanup()
			return err
		}
		staged = append(staged, swap{tmp, dest})
	}
	for i, s := range staged {
		if err := os.Rename(s.tmp, s.dest); err != nil {
			staged = staged[i:]
			cleanup()
			return err
		}
	}
	return nil
}

func tempSymlink(dir, name, target string) (string, error) {
	for range 100 {
		tmp := filepath.Join(dir, "."+name+".tmp-"+strconv.FormatUint(rand.Uint64(), 36))
		err := os.Symlink(target, tmp)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		return tmp, err
	}
	return "", errors.New("cannot create a temporary symlink")
}

// Prune removes every version directory of name except the ones in keep.
// Entries named ".staging-*" belong to an install in progress and stay.
func (l Layout) Prune(name string, keep ...string) error {
	if !catalog.ValidName(name) {
		return fmt.Errorf("invalid software name %q", name)
	}
	base := filepath.Join(l.Opt, name)
	entries, err := os.ReadDir(base)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	keepSet := map[string]bool{}
	for _, k := range keep {
		keepSet[k] = true
	}
	for _, e := range entries {
		n := e.Name()
		if keepSet[n] || strings.HasPrefix(n, ".staging-") {
			continue
		}
		if err := os.RemoveAll(filepath.Join(base, n)); err != nil {
			return err
		}
	}
	return nil
}

// RemoveAll deletes Opt/<name> with every version.
func (l Layout) RemoveAll(name string) error {
	if !catalog.ValidName(name) {
		return fmt.Errorf("invalid software name %q", name)
	}
	return os.RemoveAll(filepath.Join(l.Opt, name))
}
