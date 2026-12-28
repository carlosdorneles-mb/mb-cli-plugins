package commands

import (
	"context"
	"errors"

	"vault/internal/store"
)

// Use sets or clears the default vault of the project.
func Use(ctx context.Context, e Env, args []string) error {
	clearing := e.Getenv("MB_FLAG_CLEAR") == "1"
	switch {
	case len(args) > 1:
		return errors.New("usage: mb vault use <vault>, or mb vault use --clear")
	case clearing && len(args) == 1:
		return errors.New("give a vault or --clear, not both")
	case clearing:
		if err := locked(ctx, e, store.Personal, func() error { return e.Store.SetDefault("") }); err != nil {
			return err
		}
		e.Log("success", "The project has no default vault")
		return nil
	case len(args) == 0:
		return errors.New("name the vault, or use --clear to remove the default")
	}
	err := locked(ctx, e, store.Personal, func() error {
		names, err := e.Store.Names()
		if err != nil {
			return err
		}
		if _, err := typesOf(names, args[0]); err != nil {
			return err
		}
		return e.Store.SetDefault(args[0])
	})
	if err != nil {
		return err
	}
	e.Log("success", "Default vault of the project: "+args[0])
	return nil
}
