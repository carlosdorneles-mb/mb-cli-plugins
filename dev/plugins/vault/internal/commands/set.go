package commands

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"vault/internal/mbkit"
	"vault/internal/vault"
)

// Set writes one variable of a vault. The value comes from the command line,
// standard input or a question; a secret never from the command line, which
// stays in the shell history and in the process list.
func Set(ctx context.Context, e Env, args []string) error {
	if len(args) < 2 || len(args) > 3 {
		return errors.New("usage: mb vault set <vault> <variable> [value] [--stdin]")
	}
	name, variable := args[0], args[1]
	if !vault.ValidVarName(variable) {
		return errVarName
	}
	// Before asking for a value it could not keep.
	if err := vault.CheckVar(variable, ""); err != nil {
		return err
	}
	t, err := pickType(ctx, e, name)
	if err != nil {
		return err
	}
	stdin := e.Getenv("MB_FLAG_STDIN") == "1"
	var value string
	switch {
	case stdin && len(args) == 3:
		return errors.New("give the value or --stdin, not both")
	case stdin:
		value, err = readValue(ctx, e.Stdin)
	case len(args) == 3:
		value = args[2]
		if vault.LooksSecret(variable, value) {
			return fmt.Errorf("the value of %s looks like a secret, and the command line stays in the shell history: leave it out to be asked, use --stdin or give an op:// reference", variable)
		}
	default:
		value, err = e.Password(ctx, "Value of "+variable+" (one line; for more lines, use --stdin)")
		if errors.Is(err, mbkit.ErrNoTerminal) {
			return errors.New("no value: give it after the variable or use --stdin")
		}
	}
	if err != nil {
		return err
	}
	// Most likely a slip, or a command that failed at the other end of the pipe.
	if value == "" && len(args) == 2 {
		return fmt.Errorf("empty value: %s was not changed", variable)
	}
	if err := vault.CheckVar(variable, value); err != nil {
		return err
	}
	vars, err := protect(ctx, e, t, name, []vault.Var{{Name: variable, Value: value}})
	if err != nil {
		return err
	}
	if err := change(ctx, e, t, name, func(data []byte) ([]byte, error) { return vault.SetVar(data, variable, vars[0].Value) }); err != nil {
		return err
	}
	e.Log("success", "Saved "+variable, "vault", name, "type", string(t))
	return nil
}

// readValue reads a value without the final newline that a command adds.
func readValue(ctx context.Context, r io.Reader) (string, error) {
	data, err := readInput(ctx, func() (io.ReadCloser, error) { return io.NopCloser(r), nil })
	if err != nil {
		return "", fmt.Errorf("standard input: %w", err)
	}
	return strings.TrimSuffix(string(data), "\n"), nil
}

// readInput opens and reads to the end, or until ctx is done: with a pipe both
// can wait, and a signal does not interrupt them, so they are left behind.
func readInput(ctx context.Context, open func() (io.ReadCloser, error)) ([]byte, error) {
	type result struct {
		data []byte
		err  error
	}
	done := make(chan result, 1)
	go func() {
		r, err := open()
		if err != nil {
			done <- result{nil, err}
			return
		}
		defer r.Close()
		data, err := io.ReadAll(io.LimitReader(r, vault.MaxSize+1))
		done <- result{data, err}
	}()
	var got result
	select {
	case <-ctx.Done():
	case got = <-done:
	}
	switch {
	// Checked in both cases: the same Ctrl+C that ends the other side of the pipe
	// leaves half of the content here.
	case ctx.Err() != nil:
		return nil, ctx.Err()
	case got.err != nil:
		return nil, got.err
	case len(got.data) > vault.MaxSize:
		return nil, fmt.Errorf("larger than %d bytes", vault.MaxSize)
	}
	return got.data, nil
}
