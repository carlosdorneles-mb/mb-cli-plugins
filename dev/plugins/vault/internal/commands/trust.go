package commands

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"vault/internal/mbkit"
	"vault/internal/store"
	"vault/internal/vault"
)

// Trust approves the current content of a team vault.
func Trust(ctx context.Context, e Env, args []string) error {
	if len(args) != 1 {
		return errors.New("usage: mb vault trust <vault>")
	}
	name := args[0]
	names, err := e.Store.Names()
	if err != nil {
		return err
	}
	types, err := typesOf(names, name)
	if err != nil {
		return err
	}
	if !slices.Contains(types, store.Team) {
		return fmt.Errorf("vault %q has no team file, the only one that needs approval", name)
	}
	content, err := e.Store.Read(store.Team, name)
	if err != nil {
		return err
	}
	approved, err := e.Trust.Approved(name, content)
	if err != nil {
		return err
	}
	if approved {
		e.Log("info", "Team vault "+name+" is already approved")
		return nil
	}
	if err := ReviewTeam(ctx, e, name, content); err != nil {
		return err
	}
	e.Log("success", "Approved team vault "+name)
	return nil
}

// ReviewTeam returns nil when this content of a team vault is approved, now or
// before. Otherwise it shows the variables, written by someone else, and asks.
// The caller must use the same bytes: the file may change meanwhile.
func ReviewTeam(ctx context.Context, e Env, name string, content []byte) error {
	approved, err := e.Trust.Approved(name, content)
	if err != nil || approved {
		return err
	}
	path := e.Store.Path(store.Team, name)
	f, err := vault.Parse(content)
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	unanswered := fmt.Errorf("team vault %q is new or changed; review it in a terminal with mb vault trust %s: %w", name, name, mbkit.ErrNoTerminal)
	// The question goes to the terminal even when stderr is a file, and the person
	// would answer it without seeing the variables.
	if !e.Interactive() || !e.ErrTerminal {
		return unanswered
	}

	fmt.Fprintf(e.Err, "Team vault %s (%s)\n", name, escaped(path))
	if f.Description != "" {
		fmt.Fprintf(e.Err, "Description: %s\n", escaped(f.Description))
	}
	if f.Account != "" {
		fmt.Fprintf(e.Err, "1Password account: %s\n", escaped(f.Account))
	}
	w := table(e.Err)
	fmt.Fprintln(w, "VARIABLE\tVALUE")
	var hidden []string
	for _, v := range f.Vars {
		value, secret := masked(v.Name, v.Value)
		if secret {
			hidden = append(hidden, escaped(v.Name))
		}
		fmt.Fprintf(w, "%s\t%s\n", escaped(v.Name), escaped(value))
	}
	// No question about a table that did not come out.
	if err := w.Flush(); err != nil {
		return err
	}
	// The mask can also hide a command, next to a password in the same value.
	if len(hidden) > 0 {
		fmt.Fprintf(e.Err, "Warning: hidden values: %s. Read them first in %s\n", strings.Join(hidden, ", "), escaped(path))
	}
	err = e.Confirm(ctx, fmt.Sprintf("Approve team vault %s? Its variables can run code or hand your secrets to a command.", name))
	if errors.Is(err, mbkit.ErrNoTerminal) {
		return unanswered
	}
	if err != nil {
		return err
	}
	return e.Trust.Approve(ctx, name, content)
}
