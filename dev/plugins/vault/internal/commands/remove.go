package commands

import (
	"context"
	"errors"

	"vault/internal/store"
)

// Remove deletes one file of a vault. mb already asked for confirmation.
func Remove(ctx context.Context, e Env, args []string) error {
	if len(args) != 1 {
		return errors.New("usage: mb vault remove <vault>")
	}
	name := args[0]
	t, err := pickType(ctx, e, name)
	if err != nil {
		return err
	}
	if err := locked(ctx, e, t, func() error { return e.Store.Remove(t, name) }); err != nil {
		return err
	}
	e.Log("success", "Removed vault "+name, "type", string(t))

	// A default that no longer exists would stop every command. Its lock is taken
	// after the vault is gone, so that mb vault use cannot bring it back.
	cleared := false
	err = locked(ctx, e, store.Personal, func() error {
		names, err := e.Store.Names()
		if err != nil {
			return err
		}
		if _, left := names[name]; left {
			return nil
		}
		def, err := e.Store.Default()
		if err != nil || def != name {
			return err
		}
		cleared = true
		return e.Store.SetDefault("")
	})
	if err != nil {
		return err
	}
	if cleared {
		e.Log("info", "It was the default vault of the project, which now has none")
	}
	return nil
}
