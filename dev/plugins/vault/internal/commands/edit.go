package commands

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"strings"
	"syscall"
	"time"

	"vault/internal/mbkit"
	"vault/internal/store"
	"vault/internal/vault"
)

// Edit opens a copy of a vault in the editor of the person and saves it only when
// it is a valid vault. The vault itself may be invalid: this is how to repair it.
// A changed copy that is not saved stays on the disk, in the path of KeptError.
func Edit(ctx context.Context, e Env, args []string) error {
	if len(args) != 1 {
		return errors.New("usage: mb vault edit <vault>")
	}
	name := args[0]
	t, err := pickType(ctx, e, name)
	if err != nil {
		return err
	}
	if !e.Interactive() {
		return errors.New("no terminal to open an editor in: change one variable at a time with mb vault set")
	}
	editor := e.Getenv("EDITOR")
	if editor == "" {
		editor = "vi"
	}
	if !oneCommand(editor) {
		return errors.New("EDITOR takes a program and its arguments, without shell operators: put a longer command in a script and name the script")
	}
	before, err := e.Store.Read(t, name)
	if err != nil {
		return err
	}
	draft, remove, err := e.Store.Draft(t, name, before)
	if err != nil {
		return err
	}
	err = editAndSave(ctx, e, editor, t, name, before, draft)
	// A no is the answer that throws the text away.
	if err == nil || errors.Is(err, mbkit.ErrDeclined) || !store.KeepDraft(draft, before) {
		remove()
		return err
	}
	return &KeptError{err, draft}
}

// KeptError is an edit that was not saved and left the text of the person at Path.
type KeptError struct {
	Err  error
	Path string
}

func (e *KeptError) Error() string {
	cause := e.Err.Error()
	if errors.Is(e.Err, context.Canceled) {
		cause = mbkit.ErrCanceled.Error()
	}
	return cause + "; your text is kept in " + e.Path
}
func (e *KeptError) Unwrap() error { return e.Err }

func editAndSave(ctx context.Context, e Env, editor string, t store.Type, name string, before []byte, draft string) error {
	after, err := editDraft(ctx, e, editor, draft)
	if err != nil {
		return err
	}
	if bytes.Equal(before, after) {
		e.Log("info", "No changes in vault "+name)
		return nil
	}
	changed := changedVars(before, after)
	safe, err := protect(ctx, e, t, name, changed)
	if err != nil {
		return err
	}
	for i, v := range safe {
		if v == changed[i] {
			continue
		}
		if after, err = vault.SetVar(after, v.Name, v.Value); err != nil {
			return err
		}
	}
	err = locked(ctx, e, t, func() error {
		// Another command or a git checkout may have written it while the editor was open.
		if now, err := e.Store.Read(t, name); err != nil || !bytes.Equal(now, before) {
			return fmt.Errorf("%s changed while the editor was open: your changes were not saved", e.Store.Path(t, name))
		}
		return save(ctx, e, t, name, before, after)
	})
	if err != nil {
		return err
	}
	e.Log("success", "Saved vault "+name, "type", string(t))
	return nil
}

// changedVars returns the variables of after that before does not have with the
// same value: all of them when before is not a valid vault.
func changedVars(before, after []byte) []vault.Var {
	old, _ := vault.Parse(before)
	now, _ := vault.Parse(after)
	return slices.DeleteFunc(now.Vars, func(v vault.Var) bool { return slices.Contains(old.Vars, v) })
}

// oneCommand reports whether the shell reads editor as a program and its
// arguments. With an operator outside quotes, the path of the vault would go to
// another program or to none, and the vault itself could end on the screen.
func oneCommand(editor string) bool {
	var quote, before rune
	escaped := false
	for _, r := range editor {
		switch {
		case r == '\n' || r == '\r':
			return false
		case escaped:
			escaped, r = false, 0
		case quote == '\'':
			if r == quote {
				quote = 0
			}
		case r == '\\':
			escaped = true
		// These run a command between double quotes too.
		case r == '`', r == '(' && before == '$':
			return false
		case quote == '"':
			if r == quote {
				quote = 0
			}
		case r == '"' || r == '\'':
			// Not every shell ends $'...' at the same quote.
			if before == '$' {
				return false
			}
			quote = r
		case strings.ContainsRune(";&|<>()", r):
			return false
		// A comment would take in the path of the vault.
		case r == '#' && (before == 0 || before == ' ' || before == '\t'):
			return false
		}
		before = r
	}
	// Left open, a quote would take in the path of the vault.
	return quote == 0 && !escaped
}

// editDraft opens the copy until it is a valid vault or the person gives up.
func editDraft(ctx context.Context, e Env, editor, draft string) ([]byte, error) {
	for {
		if err := runEditor(ctx, e, editor, draft); err != nil {
			return nil, err
		}
		data, err := store.ReadDraft(draft)
		if err != nil {
			return nil, err
		}
		_, invalid := vault.Parse(data)
		if invalid == nil {
			return data, nil
		}
		err = e.Confirm(ctx, OneLine(fmt.Sprintf("Not a valid vault: %v. Edit it again? A no discards your changes.", invalid)))
		if errors.Is(err, mbkit.ErrNoTerminal) {
			return nil, fmt.Errorf("your changes were not saved: %w", invalid)
		}
		if err != nil {
			return nil, err
		}
	}
}

// runEditor goes through the shell because EDITOR can have arguments and quotes.
// The editor then takes the place of the shell, which would die of a Ctrl+C that
// the editor handles; env is there for an EDITOR that starts with NAME=value.
func runEditor(ctx context.Context, e Env, editor, path string) error {
	cmd := exec.CommandContext(ctx, "sh", "-c", `exec env `+editor+` "$@"`, editor, path)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = e.Stdin, e.Out, e.Err
	// A kill would leave the terminal as the editor set it.
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	cmd.WaitDelay = 2 * time.Second
	// The terminal sends Ctrl+C to the editor too, where it may mean anything but
	// throwing the text away.
	release := e.HoldInterrupt()
	err := cmd.Run()
	release()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if mbkit.Interrupted(err) {
		return mbkit.ErrCanceled
	}
	if err != nil {
		return fmt.Errorf("the editor failed, so nothing was saved: %w", err)
	}
	return nil
}
