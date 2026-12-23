package catalog

import (
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
	"unicode"
)

// Setup holds the commands that configure a software, by when they run. The
// person agrees to them first.
type Setup struct {
	BeforeInstall []Step `yaml:"before_install"`
	AfterInstall  []Step `yaml:"after_install"`
	BeforeUpdate  []Step `yaml:"before_update"`
	AfterUpdate   []Step `yaml:"after_update"`
	BeforeRemove  []Step `yaml:"before_remove"`
	AfterRemove   []Step `yaml:"after_remove"`
}

// Step is one command, run without a shell. Its program is always one of the
// software's own or of its companions, so a catalog entry cannot run anything
// else.
type Step struct {
	Run         []string `yaml:"run"`
	Description string   `yaml:"description"`
	// OS limits the step to linux or macos.
	OS string `yaml:"os"`
}

// Moment is a point of a command where setup steps run.
type Moment struct {
	// Label is the name in the catalog, like after_install.
	Label string
	Steps []Step
	// ownGone says the software is not installed at this point, so only the
	// commands of its companions exist.
	ownGone bool
}

// Moments lists every moment, in the order of the life of a software.
func (s Setup) Moments() []Moment {
	return []Moment{
		{"before_install", s.BeforeInstall, true},
		{"after_install", s.AfterInstall, false},
		{"before_update", s.BeforeUpdate, false},
		{"after_update", s.AfterUpdate, false},
		{"before_remove", s.BeforeRemove, false},
		{"after_remove", s.AfterRemove, true},
	}
}

// StepsFor keeps the steps that run on p.
func StepsFor(steps []Step, p Platform) []Step {
	goos := map[string]string{"linux": "linux", "macos": "darwin"}
	var kept []Step
	for _, s := range steps {
		if s.OS == "" || strings.HasPrefix(string(p), goos[s.OS]+"/") {
			kept = append(kept, s)
		}
	}
	return kept
}

// commands lists the names a step may run: the linked executables or, when
// none is declared (a system package, a formula), the software's own name. A
// shell function is no command.
func (s Software) commands() []string {
	if s.Shell() {
		return nil
	}
	var names []string
	add := func(bins []string) {
		for _, b := range bins {
			if n := path.Base(b); !slices.Contains(names, n) {
				names = append(names, n)
			}
		}
	}
	for _, v := range s.Versions {
		add(v.Bin)
		for _, a := range v.Artifacts {
			add(a.Bin)
		}
	}
	if len(names) == 0 {
		return []string{s.Name}
	}
	slices.Sort(names)
	return names
}

// systemWide reports whether some artifact installs outside the home.
func (s Software) systemWide() bool {
	for _, v := range s.Versions {
		for _, a := range v.Artifacts {
			if s.artifactScope(a) == "system" {
				return true
			}
		}
	}
	return false
}

// shapeErrors checks each step on its own.
func (s Setup) shapeErrors() []error {
	var errs []error
	for _, m := range s.Moments() {
		add := func(err error) { errs = append(errs, fmt.Errorf("setup %s: %w", m.Label, err)) }
		for _, step := range m.Steps {
			if step.Description == "" || hasControl(step.Description) {
				add(errors.New("each step needs a description, in one line"))
			}
			if step.OS != "" && step.OS != "linux" && step.OS != "macos" {
				add(fmt.Errorf("os must be linux or macos, got %q", step.OS))
			}
			if len(step.Run) == 0 {
				add(errors.New("each step needs run, a command and its arguments"))
				continue
			}
			if slices.ContainsFunc(step.Run, hasControl) {
				add(fmt.Errorf("run %q has a control character", step.Run))
			}
			if path.IsAbs(step.Run[0]) && step.OS == "" {
				add(fmt.Errorf("%q needs os, since the path is not the same on every system", step.Run[0]))
			}
		}
	}
	return errs
}

// commandErrors checks that the steps for p run only commands of sw or of its
// companions, and only while they are installed.
func (s Setup) commandErrors(cat map[string]Software, sw Software, companions []string, p Platform) []error {
	var errs []error
	for _, m := range s.Moments() {
		var owners []Software
		if !m.ownGone {
			owners = append(owners, sw)
		}
		for _, c := range companions {
			owners = append(owners, cat[c])
		}
		for _, step := range StepsFor(m.Steps, p) {
			if len(step.Run) == 0 {
				continue
			}
			var allowed []string
			found := false
			for _, o := range owners {
				names := o.commands()
				allowed = append(allowed, names...)
				name := step.Run[0]
				// A package may install outside the PATH of the current session.
				if path.IsAbs(name) && path.Clean(name) == name && o.systemWide() {
					name = path.Base(name)
				}
				found = found || slices.Contains(names, name)
			}
			switch {
			case found:
			case len(allowed) == 0:
				errs = append(errs, fmt.Errorf("setup %s: %q cannot run: no command of this software or of a companion exists at this point", m.Label, step.Run[0]))
			default:
				errs = append(errs, fmt.Errorf("setup %s: %q is not a command it may run (%s)", m.Label, step.Run[0], strings.Join(allowed, ", ")))
			}
		}
	}
	return errs
}

func hasControl(s string) bool { return strings.ContainsFunc(s, unicode.IsControl) }
