package commands

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"software/internal/catalog"
	"software/internal/mbkit"
)

// setup is what the person agreed to run around one operation on one software.
// Without steps it does nothing.
type setup struct {
	name, done    string
	before, after []catalog.Step
	// asks says the person has to agree first.
	asks bool
}

// setupOf returns the steps of operation, install, update or remove, that
// version declares.
func setupOf(e Env, name, version, operation string) setup {
	plat := e.Svc.CurrentPlatform()
	all := e.Svc.Catalog[name].SetupFor(version, plat)
	s := setup{name: name, asks: all.Asks()}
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

// askSetup says what the steps do, before and after together, and asks once
// whether to run them. Yes is the default: Enter accepts, and so do silent
// (--yes) and having no terminal to ask in. --with-setup and ask: false in the
// catalog skip the question, --without-setup (MB_FLAG_WITHOUT_SETUP) the steps.
func askSetup(ctx context.Context, e Env, name, version, operation string, silent bool) (setup, error) {
	s, none := setupOf(e, name, version, operation), setup{name: name}
	with, without := e.Getenv("MB_FLAG_WITH_SETUP") == "1", e.Getenv("MB_FLAG_WITHOUT_SETUP") == "1"
	switch steps := len(s.before) + len(s.after); {
	case with && without:
		return none, errors.New("--with-setup and --without-setup cannot be used together")
	case steps == 0:
		return s, nil
	case without:
		return none, nil
	case with, silent, !s.asks:
		return s, nil
	}

	var b strings.Builder
	question, count := "Run it?", "a setup step"
	if len(s.before)+len(s.after) > 1 {
		question, count = "Run them?", "setup steps"
	}
	fmt.Fprintf(&b, "\n%s has %s:\n", paint(e.ErrColor, ansiBold, name), count)
	for _, part := range []struct {
		when  string
		steps []catalog.Step
	}{{"before", s.before}, {"after", s.after}} {
		for _, step := range part.steps {
			command := commandLine(step.Run)
			if len(command) > maxCommand {
				command = "a script; to read it: mb software info " + name
			}
			fmt.Fprintf(&b, "  %s %s: %s\n    %s\n", part.when, operation, step.Description, paint(e.ErrColor, ansiDim, command))
		}
	}
	fmt.Fprintln(e.Err, b.String())
	switch err := e.ConfirmYes(ctx, question); {
	case err == nil, errors.Is(err, mbkit.ErrNoTerminal):
		return s, nil
	case errors.Is(err, mbkit.ErrDeclined):
		return none, nil
	default:
		return none, err
	}
}

// maxCommand is how long a command can be and still help in a question. A
// script is noise there: its description says what it does.
const maxCommand = 80

// runBefore fails before anything changed, so the operation must not go on.
func (s setup) runBefore(ctx context.Context, e Env) error {
	if step, err := s.run(ctx, e, s.before); err != nil {
		return fmt.Errorf("%s was not %s, because its setup failed: %s: %w", s.name, s.done, shortStep(s.before[step]), err)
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
		e.log("info", step.Description)
		e.log("debug", "Running "+commandLine(step.Run))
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

// shortStep names a step in one line: by its command, or by what it does when
// that is a script.
func shortStep(s catalog.Step) string {
	if command := commandLine(s.Run); len(command) <= maxCommand {
		return command
	}
	return s.Description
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
