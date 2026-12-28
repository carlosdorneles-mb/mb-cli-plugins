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
// person agrees to them first, unless Ask is false.
type Setup struct {
	BeforeInstall []Step `yaml:"before_install"`
	AfterInstall  []Step `yaml:"after_install"`
	BeforeUpdate  []Step `yaml:"before_update"`
	AfterUpdate   []Step `yaml:"after_update"`
	BeforeRemove  []Step `yaml:"before_remove"`
	AfterRemove   []Step `yaml:"after_remove"`
	// Ask false runs the steps without a question, for what is a plain part of
	// the install. Nil asks.
	Ask *bool `yaml:"ask"`
}

// Asks reports whether the person has to agree to the steps.
func (s Setup) Asks() bool { return s.Ask == nil || *s.Ask }

// Step is one command, run without a shell. It may be any program of the
// system: whoever approves the catalog reviews it, and mb refuses an installed
// plugin whose files changed.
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
			switch program := step.Run[0]; {
			case path.IsAbs(program) && step.OS == "":
				add(fmt.Errorf("%q needs os, since the path is not the same on every system", program))
			case !path.IsAbs(program) && (program == "" || strings.Contains(program, "/")):
				// It would depend on the folder the person is in.
				add(fmt.Errorf("%q must be a command name or a full path", program))
			}
		}
	}
	return errs
}

// commandErrors checks that the steps for p run a command of the catalog only
// while it is installed: one of sw itself, or of a companion. Any other program
// is taken to be on the system.
func (s Setup) commandErrors(cat map[string]Software, sw Software, companions []string, p Platform) []error {
	var errs []error
	for _, m := range s.Moments() {
		has := func(name string) bool {
			return !m.ownGone && slices.Contains(sw.commands(), name) ||
				slices.ContainsFunc(companions, func(c string) bool { return slices.Contains(cat[c].commands(), name) })
		}
		for _, step := range StepsFor(m.Steps, p) {
			if len(step.Run) == 0 || has(step.Run[0]) {
				continue
			}
			name := step.Run[0]
			if slices.Contains(sw.commands(), name) {
				errs = append(errs, fmt.Errorf("setup %s: %q is not installed at this point", m.Label, name))
				continue
			}
			for _, n := range sortedKeys(cat) {
				if slices.Contains(cat[n].commands(), name) {
					errs = append(errs, fmt.Errorf("setup %s: %q comes from %s, which is not a companion", m.Label, name, n))
					break
				}
			}
		}
	}
	return errs
}

func hasControl(s string) bool { return strings.ContainsFunc(s, unicode.IsControl) }
