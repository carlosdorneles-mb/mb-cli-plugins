package commands

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"software/internal/catalog"
	"software/internal/mbkit"
)

// setup is what the person agreed to run around one operation on one software.
// Without steps it does nothing.
type setup struct {
	name, done    string
	before, after []catalog.Step
}

// setupOf returns the steps of operation, install, update or remove, that
// version declares.
func setupOf(e Env, name, version, operation string) setup {
	plat := e.Svc.CurrentPlatform()
	all := e.Svc.Catalog[name].SetupFor(version, plat)
	s := setup{name: name}
	switch operation {
	case "install":
		s.done, s.before, s.after = "installed", all.BeforeInstall, all.AfterInstall
	case "update":
		s.done, s.before, s.after = "updated", all.BeforeUpdate, all.AfterUpdate
	case "remove":
		s.done, s.before, s.after = "removed", all.BeforeRemove, all.AfterRemove
	}
	s.before, s.after = catalog.StepsFor(s.before, plat), catalog.StepsFor(s.after, plat)
	return s
}

// askSetup shows the steps, before and after together, and asks once whether
// to run them. --with-setup (MB_FLAG_WITH_SETUP) answers yes; silent (--yes)
// and no terminal answer no, and say what was left out.
func askSetup(ctx context.Context, e Env, name, version, operation string, silent bool) (setup, error) {
	s := setupOf(e, name, version, operation)
	steps := slices.Concat(s.before, s.after)
	if len(steps) == 0 || e.Getenv("MB_FLAG_WITH_SETUP") == "1" {
		return s, nil
	}
	err := mbkit.ErrNoTerminal
	if !silent {
		var b strings.Builder
		for _, part := range []struct {
			when  string
			steps []catalog.Step
		}{{"before", s.before}, {"after", s.after}} {
			for _, step := range part.steps {
				fmt.Fprintf(&b, "  %s %s: %s\n    %s\n", part.when, operation, commandLine(step.Run), paint(e.ErrColor, ansiDim, step.Description))
			}
		}
		fmt.Fprintf(e.Err, "\n%s has setup commands:\n%s", paint(e.ErrColor, ansiBold, name), b.String())
		err = e.Confirm(ctx, "Run them too?")
	}
	none := setup{name: name}
	switch {
	case err == nil:
		return s, nil
	case errors.Is(err, mbkit.ErrDeclined):
		return none, nil
	case errors.Is(err, mbkit.ErrNoTerminal):
		e.log("warn", name+": setup skipped, pass --with-setup to run it: "+commandLines(steps))
		return none, nil
	}
	return none, err
}

// runBefore fails before anything changed, so the operation must not go on.
func (s setup) runBefore(ctx context.Context, e Env) error {
	if step, err := s.run(ctx, e, s.before); err != nil {
		return fmt.Errorf("%s was not %s, because its setup failed: %s: %w", s.name, s.done, commandLine(s.before[step].Run), err)
	}
	return nil
}

// runAfter fails with the operation already done, and says how to finish.
func (s setup) runAfter(ctx context.Context, e Env) error {
	if step, err := s.run(ctx, e, s.after); err != nil {
		return fmt.Errorf("%s was %s, but its setup failed: %w; to go on, run: %s", s.name, s.done, err, commandLines(s.after[step:]))
	}
	return nil
}

// run stops at the first failure, since a step counts on the ones before it,
// and returns its position.
func (s setup) run(ctx context.Context, e Env, steps []catalog.Step) (int, error) {
	for i, step := range steps {
		e.log("info", "Running "+commandLine(step.Run))
		program, err := e.Svc.CommandPath(s.name, step.Run[0])
		if err == nil {
			err = e.RunSetup(ctx, program, step.Run[1:])
		}
		if err != nil {
			return i, err
		}
	}
	return 0, nil
}

func (e Env) log(level, msg string) {
	if e.Svc.Log != nil {
		e.Svc.Log(level, msg)
	}
}

func commandLines(steps []catalog.Step) string {
	lines := make([]string, len(steps))
	for i, s := range steps {
		lines[i] = commandLine(s.Run)
	}
	return strings.Join(lines, " && ")
}

var plainArg = regexp.MustCompile(`^[A-Za-z0-9_@%+=:,./-]+$`)

// commandLine quotes what a shell would split or expand, so the line can be
// copied.
func commandLine(args []string) string {
	quoted := make([]string, len(args))
	for i, a := range args {
		if !plainArg.MatchString(a) {
			a = "'" + strings.ReplaceAll(a, "'", `'\''`) + "'"
		}
		quoted[i] = a
	}
	return strings.Join(quoted, " ")
}
