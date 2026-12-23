package installer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"time"

	"software/internal/catalog"
	"software/internal/store"
	"software/internal/verify"
)

// rollbackTimeout bounds the uninstall that undoes a failed install.
const rollbackTimeout = 2 * time.Minute

var formulaRe = regexp.MustCompile(`^[a-z0-9][a-z0-9@._+-]*$`)

// brewEnv keeps brew from updating itself or phoning home in the middle of an
// install the person asked for.
var brewEnv = []string{"HOMEBREW_NO_AUTO_UPDATE=1", "HOMEBREW_NO_ANALYTICS=1"}

// planBrew has no artifact: brew downloads and places everything itself.
func planBrew(name, version string, ver catalog.Version) (plan, error) {
	if !formulaRe.MatchString(ver.Formula) {
		return plan{}, fmt.Errorf("%s %s: invalid brew formula %q", name, version, ver.Formula)
	}
	if ver.Verify == nil {
		ver.Verify = &catalog.Verify{Type: "brew"}
	}
	if ver.Verify.Type != "brew" {
		return plan{}, fmt.Errorf("%s %s: verify %s is not supported for brew", name, version, ver.Verify.Type)
	}
	return plan{version: version, ver: ver}, nil
}

func brewCmd(args ...string) verify.Cmd { return verify.Cmd{Name: "brew", Args: args} }

// brewRunner adds brewEnv to every command, including the one verify.Check
// builds for itself.
type brewRunner struct{ verify.Runner }

func (b brewRunner) Run(ctx context.Context, c verify.Cmd) (string, error) {
	c.Env = brewEnv
	return b.Runner.Run(ctx, c)
}

// installBrew installs the formula and records it. Nothing is linked: brew
// owns the files, so there is no staging, version folder or desktop entry.
func (s *Service) installBrew(ctx context.Context, req Request, p plan) (Result, error) {
	name := req.Name
	res := Result{Name: name, Version: p.version}
	look := s.LookPath
	if look == nil {
		look = exec.LookPath
	}
	if _, err := look("brew"); err != nil {
		return res, errors.New("Homebrew is not installed")
	}
	if s.Runner == nil {
		return res, errors.New("no command runner to run brew")
	}
	run := brewRunner{s.Runner}

	unlock, err := s.Layout.Lock()
	if err != nil {
		return res, err
	}
	defer unlock()
	st, err := s.Layout.LoadState()
	if err != nil {
		return res, err
	}
	prev, had := st.Records[name]
	if had && prev.Scope == "system" {
		return res, systemRecordError(name)
	}
	if had {
		if err := sourceSwitchError(name, prev, p.ver.Source); err != nil {
			return res, err
		}
	}
	formula := p.ver.Formula
	check := func() error {
		return verify.Check(ctx, run, *p.ver.Verify, verify.Target{}, formula, "", p.version)
	}

	if had && prev.Version == p.version && prev.Source == "brew" && !req.Force && check() == nil {
		return s.keepVersion(st, prev, req, res)
	}

	// ours: the record says this plugin installed this very formula, so brew
	// listing it is our own doing, and moving it to another version is ours
	// to do. owned is a different formula we installed for an older version.
	ours := had && prev.Source == "brew" && prev.Formula == formula && !prev.Preexisting
	owned := ""
	if had && prev.Source == "brew" && !prev.Preexisting && prev.Formula != "" && prev.Formula != formula {
		owned = prev.Formula
		// The recorded name will be a brew argument; the state file can be
		// edited, so it is checked before brew runs at all.
		if !formulaRe.MatchString(owned) {
			return res, fmt.Errorf("%s: invalid recorded brew formula %q; remove it manually first", name, owned)
		}
	}

	// brew install does nothing for an installed formula and brew cannot pin a
	// version, so a formula that was there before us is never ours to roll
	// back, and one at another version is refused before anything changes.
	// An absent formula makes the probe exit non-zero, but so does a broken
	// brew; only an error that says "not installed", or the silent exit 1 of
	// brew list --versions, counts as absent, or a transient failure would
	// later roll back the user's own formula.
	listed, perr := run.Run(ctx, brewCmd("list", "--versions", formula))
	if perr != nil {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		if !formulaAbsent(perr) && !(strings.TrimSpace(listed) == "" && silentExit1(perr)) {
			return res, fmt.Errorf("%s %s: cannot check whether %s is already installed: %w", name, p.version, formula, perr)
		}
		listed = ""
	}
	have := strings.Fields(listed)
	preexisting := len(have) >= 2
	upgrade := false
	if preexisting && !slices.ContainsFunc(have[1:], func(v string) bool { return verify.Matches(v, p.version) }) {
		// brew's output is quoted, so every piece of it goes through oneLine:
		// a formula's data is outside text and may carry terminal escapes.
		// note is already safe to print.
		refuse := func(note string) error {
			err := fmt.Errorf("%s %s: %s is already installed at %s; run brew upgrade or brew uninstall it first",
				name, p.version, formula, oneLine(have[1]))
			if note != "" {
				err = fmt.Errorf("%w (%s)", err, note)
			}
			return err
		}
		if !ours {
			return res, refuse("")
		}
		// brew upgrade only goes to brew's newest version, so it runs only
		// when that is the target; an older target, or a newer brew, would
		// change the formula and still fail the check.
		stable, err := brewStable(ctx, run, formula)
		if err != nil {
			if ctx.Err() != nil {
				return res, ctx.Err()
			}
			return res, refuse(oneLine(err.Error()))
		}
		if !verify.Matches(stable, p.version) {
			// The plugin runs brew without auto-update, so brew's newest may
			// simply be out of date.
			return res, refuse(fmt.Sprintf("brew would upgrade it to %s; if %s is newer, run brew update and try again",
				oneLine(stable), p.version))
		}
		upgrade = true
	}
	if err := ctx.Err(); err != nil {
		return res, err
	}

	// rollback removes what this run installed; the original error is what
	// the caller needs, so a failed uninstall is only appended to it.
	rollback := func(cause error) error {
		if preexisting {
			return cause
		}
		rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), rollbackTimeout)
		defer cancel()
		if _, err := run.Run(rctx, brewCmd("uninstall", formula)); err != nil {
			return fmt.Errorf("%w (brew uninstall failed: %v)", cause, err)
		}
		return cause
	}

	switch {
	case upgrade:
		// brew cannot go back to the old version, so a failed upgrade or
		// check has nothing to roll back; the record keeps the old version.
		s.log("info", "Upgrading "+name+" to "+p.version, "formula", formula)
		if _, err := run.Run(ctx, brewCmd("upgrade", formula)); err != nil {
			return res, fmt.Errorf("%s %s: brew upgrade: %w", name, p.version, err)
		}
	case !preexisting:
		s.log("info", "Installing "+name+" "+p.version, "formula", formula)
		if _, err := run.Run(ctx, brewCmd("install", formula)); err != nil {
			return res, fmt.Errorf("%s %s: brew install: %w", name, p.version, err)
		}
	}
	if err := check(); err != nil {
		return res, rollback(fmt.Errorf("%s %s: %w", name, p.version, err))
	}
	if err := ctx.Err(); err != nil {
		return res, rollback(err)
	}
	// The old formula goes before the record changes: if brew refuses (another
	// formula depends on it), the new one is rolled back and the old record
	// still describes what is installed.
	if owned != "" {
		s.log("info", "Uninstalling the formula of "+name+" "+prev.Version, "formula", owned)
		if _, err := run.Run(ctx, brewCmd("uninstall", owned)); err != nil && !formulaAbsent(err) {
			return res, rollback(fmt.Errorf("%s %s: brew uninstall %s: %w", name, p.version, owned, err))
		}
	}

	s.removeStaleLinks(name, prev.Links, nil)
	s.removeStaleDesktops(name, prev.Desktop, nil)
	previous := prev.Previous
	if had && prev.Version != p.version {
		previous = prev.Version
	}
	// A reinstall or upgrade finds our own formula listed; it stays ours.
	st.Records[name] = store.Record{
		Name: name, Version: p.version, Previous: previous, Scope: "user",
		Source: "brew", Pinned: req.Pin, Formula: formula, Preexisting: preexisting && !ours,
		Companion: isCompanion(prev, had, req),
	}
	if err := s.Layout.SaveState(st); err != nil {
		return res, rollback(fmt.Errorf("save state: %w", err))
	}
	res.Changed = true
	res.Reason = pinNote(prev, had, req)
	return res, nil
}

// brewStable returns the version brew upgrade would install for formula.
func brewStable(ctx context.Context, run verify.Runner, formula string) (string, error) {
	out, err := run.Run(ctx, brewCmd("info", "--json=v2", formula))
	if err != nil {
		return "", fmt.Errorf("brew info: %w", err)
	}
	var info struct {
		Formulae []struct {
			Versions struct {
				Stable string `json:"stable"`
			} `json:"versions"`
		} `json:"formulae"`
	}
	if err := json.Unmarshal([]byte(out), &info); err != nil {
		return "", fmt.Errorf("brew info: %w", err)
	}
	if len(info.Formulae) != 1 || info.Formulae[0].Versions.Stable == "" {
		return "", errors.New("brew info shows no stable version")
	}
	return info.Formulae[0].Versions.Stable, nil
}

// silentExit1 reports whether a command ended with status 1 and wrote nothing
// to stderr, which is all brew list --versions does for an absent formula. The
// Runner appends the first line of stderr, so a bare status means there was
// none. It says nothing about other brew commands.
func silentExit1(err error) bool {
	var exit *exec.ExitError
	return errors.As(err, &exit) && exit.ExitCode() == 1 && strings.HasSuffix(err.Error(), exit.Error())
}

// sourceSwitchError refuses to move an installed software between brew and a
// download: each keeps its files in its own place, and the new record would
// forget the old ones, which remove could then never delete.
func sourceSwitchError(name string, prev store.Record, source string) error {
	if (prev.Source == "brew") == (source == "brew") {
		return nil
	}
	return fmt.Errorf("%s was installed from %s and the catalog now uses %s; remove it first (mb software remove %s) and install it again",
		name, oneLine(prev.Source), source, name)
}

// formulaAbsent reports whether a failed brew list says the formula is not
// installed, as opposed to brew itself failing.
func formulaAbsent(err error) bool {
	msg := strings.ToLower(err.Error())
	for _, marker := range []string{"no such keg", "not installed", "no available formula"} {
		if strings.Contains(msg, marker) {
			return true
		}
	}
	return false
}
