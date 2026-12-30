// Package executor runs what is typed after mb run with the variables of a
// vault, of env files and of the command line.
package executor

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"syscall"

	"vault/internal/commands"
	"vault/internal/mbkit"
	"vault/internal/onepassword"
	"vault/internal/store"
	"vault/internal/vault"
)

// Codes of a command that did not run, the ones a shell and mb use.
const (
	CodeUsage    = 2
	CodeRefused  = 126
	codeNotFound = 127
)

// ExitError is a failure with the exit code it must end in.
type ExitError struct {
	Code int
	Err  error
}

func (e *ExitError) Error() string { return e.Err.Error() }
func (e *ExitError) Unwrap() error { return e.Err }

// withCode leaves the answers of the person as they are: they have their own codes.
func withCode(code int, err error) error {
	if err == nil || errors.Is(err, mbkit.ErrCanceled) || errors.Is(err, mbkit.ErrDeclined) || errors.Is(err, context.Canceled) {
		return err
	}
	return &ExitError{code, err}
}

// Run replaces this process with the command, so it only returns on failure.
func Run(ctx context.Context, e commands.Env, args []string) error {
	vars, command, err := prepare(ctx, e, args)
	if err != nil {
		return err
	}
	if vars, err = resolve(ctx, vars); err != nil {
		return err
	}
	environ := Environ(os.Environ(), vars)
	argv := Argv(command)
	path, err := lookPath(argv[0], environ)
	if err == nil {
		// Caught signals go back to the default in the command by themselves, but one
		// that was ignored from the start, as nohup does, has to be ignored again.
		e.StopSignals()
		if ctx.Err() != nil {
			return ctx.Err()
		}
		err = syscall.Exec(path, argv, environ)
		if errors.Is(err, syscall.ENOEXEC) && isText(path) {
			// A script without a "#!" line, which every shell runs like this.
			err = syscall.Exec("/bin/sh", append([]string{"/bin/sh", path}, argv[1:]...), environ)
		}
		if errors.Is(err, syscall.ENOENT) {
			// The file was just found, so what is missing is the program of its first line.
			err = errors.New("interpreter not found")
		}
		err = &ExitError{CodeRefused, err}
	}
	return fmt.Errorf("%s: %w", shownProgram(argv[0], e.Getenv("MB_FLAG_ENV") != ""), err)
}

// shownProgram is what an error may say of the program, which can hold a value
// typed out of place.
func shownProgram(program string, afterEnv bool) string {
	if afterEnv {
		return "cannot run the word after the variables of --env (quote a value that has spaces; the flags of mb run go before the variables)"
	}
	for _, sep := range []string{"=", "://"} {
		if name, _, ok := strings.Cut(program, sep); ok {
			program = name + sep + "..."
		}
	}
	return "cannot run " + program
}

// isText tells a script from a binary of another system, as bash does: a binary
// has a NUL in its first bytes.
func isText(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	head := make([]byte, 128)
	n, err := io.ReadFull(f, head)
	return (err == nil || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF)) && !bytes.Contains(head[:n], []byte{0})
}

// resolve puts the values in place of the op:// references.
func resolve(ctx context.Context, vars []store.Resolved) ([]store.Resolved, error) {
	self, err := os.Executable()
	if err != nil {
		return nil, err
	}
	vars, err = onepassword.Resolve(ctx, self, Environ(os.Environ(), nil), vars)
	if errors.Is(err, onepassword.ErrNotInstalled) {
		return nil, &ExitError{CodeRefused, err}
	}
	return vars, err
}

// prepare returns the variables to load, op:// references included, and the command.
func prepare(ctx context.Context, e commands.Env, args []string) ([]store.Resolved, []string, error) {
	typed, err := listFlag(e, "env")
	if err != nil {
		return nil, nil, err
	}
	paths, err := listFlag(e, "env-file")
	if err != nil {
		return nil, nil, err
	}
	words, command, err := SplitArgs(typed, args)
	if err != nil {
		return nil, nil, withCode(CodeUsage, err)
	}
	assigned, err := parseAssigned(words)
	if err != nil {
		return nil, nil, withCode(CodeUsage, err)
	}
	warnSecrets(e, assigned)
	var files [][]vault.Var
	for _, path := range paths {
		vars, err := commands.ReadEnvFile(ctx, path)
		if err != nil && isAssignment(path) {
			err = errors.New("--env-file takes a file; a variable goes in --env NAME=value")
		}
		if err != nil {
			return nil, nil, withCode(CodeUsage, err)
		}
		files = append(files, vars)
	}

	// Before the choice: an ignored file may be the vault that is not found, or
	// the team part of the one that is.
	commands.WarnMisnamed(e)
	var vars []store.Resolved
	name, err := commands.Choose(ctx, e, e.Getenv("MB_FLAG_VAULT"))
	switch {
	case err == nil:
		if vars, err = loadVault(ctx, e, name); err != nil {
			return nil, nil, err
		}
		e.Log("info", "Using vault "+name)
	case errors.Is(err, commands.ErrNoVault):
		// mb sends every command here, also in projects that never had a vault.
		e.Log("info", "No vault found, running without one")
	default:
		return nil, nil, withCode(CodeUsage, err)
	}
	// After the overlay: a value that was replaced does not need the key.
	vars, err = commands.Unseal(ctx, e, name, Overlay(vars, files, assigned))
	return vars, command, err
}

func loadVault(ctx context.Context, e commands.Env, name string) ([]store.Resolved, error) {
	files, raw, err := commands.Load(e, name)
	if err != nil {
		return nil, withCode(CodeUsage, err)
	}
	// The bytes that were parsed: the file may have changed since.
	if content, ok := raw[store.Team]; ok {
		if err := commands.ReviewTeam(ctx, e, name, content); err != nil {
			return nil, withCode(CodeRefused, err)
		}
	}
	return store.Merge(files), nil
}

// listFlag returns the values of a flag that can be repeated.
func listFlag(e commands.Env, flag string) ([]string, error) {
	text := e.Getenv("MB_FLAG_" + strings.ToUpper(strings.ReplaceAll(flag, "-", "_")))
	if text == "" {
		return nil, nil
	}
	var values []string
	if json.Unmarshal([]byte(text), &values) != nil {
		// The error of the library can quote the text.
		return nil, &ExitError{CodeUsage, fmt.Errorf("cannot read the values of --%s", flag)}
	}
	return values, nil
}

func warnSecrets(e commands.Env, assigned []vault.Var) {
	var names []string
	for _, v := range assigned {
		if vault.LooksSecret(v.Name, v.Value) && !slices.Contains(names, v.Name) {
			names = append(names, v.Name)
		}
	}
	if len(names) > 0 {
		e.Log("warn", "A secret in --env stays in the shell history and in the process list; use an op:// reference or --env-file",
			"variables", strings.Join(names, ", "))
	}
}
