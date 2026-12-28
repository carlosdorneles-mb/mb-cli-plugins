package commands

import (
	"context"
	"errors"

	"vault/internal/vault"
)

// Unset removes one variable from a vault.
func Unset(ctx context.Context, e Env, args []string) error {
	if len(args) != 2 {
		return errors.New("usage: mb vault unset <vault> <variable>")
	}
	name, variable := args[0], args[1]
	if !vault.ValidVarName(variable) {
		return errVarName
	}
	t, err := pickType(ctx, e, name)
	if err != nil {
		return err
	}
	if err := change(ctx, e, t, name, func(data []byte) ([]byte, error) { return vault.UnsetVar(data, variable) }); err != nil {
		return err
	}
	e.Log("success", "Removed "+variable, "vault", name, "type", string(t))
	return nil
}
