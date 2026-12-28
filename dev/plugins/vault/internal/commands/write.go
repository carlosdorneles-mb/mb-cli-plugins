package commands

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strings"

	"vault/internal/mbkit"
	"vault/internal/store"
	"vault/internal/vault"
)

var allTypes = []store.Type{store.Personal, store.Team, store.Global}

// typeFlag returns the --type given, or "".
func typeFlag(e Env) (store.Type, error) {
	t := store.Type(e.Getenv("MB_FLAG_TYPE"))
	if t != "" && !slices.Contains(allTypes, t) {
		return "", errors.New("invalid --type: use personal, team or global")
	}
	return t, nil
}

// pickType returns which file of an existing vault to change.
func pickType(ctx context.Context, e Env, name string) (store.Type, error) {
	flag, err := typeFlag(e)
	if err != nil {
		return "", err
	}
	names, err := e.Store.Names()
	if err != nil {
		return "", err
	}
	types, err := typesOf(names, name)
	if err != nil {
		return "", err
	}
	switch {
	case flag != "" && !slices.Contains(types, flag):
		return "", fmt.Errorf("vault %q has no %s file; create it with mb vault new %s --type %s", name, flag, name, flag)
	case flag != "":
		return flag, nil
	case len(types) == 1:
		return types[0], nil
	}
	options := make([]string, len(types))
	for i, t := range types {
		options[i] = string(t)
	}
	picked, err := e.Select(ctx, fmt.Sprintf("Which %s vault?", name), options)
	if errors.Is(err, mbkit.ErrNoTerminal) {
		return "", fmt.Errorf("vault %q has more than one type: choose one with --type %s", name, strings.Join(options, "|"))
	}
	return store.Type(picked), err
}

// locked runs do with the vaults of a type locked. What do needs to know of them
// it reads again: they may have changed since the last question.
func locked(ctx context.Context, e Env, t store.Type, do func() error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	unlock, err := e.Store.Lock(ctx, t)
	if err != nil {
		return err
	}
	defer unlock()
	return do()
}

// change replaces the content of an existing vault with what edit makes of it.
func change(ctx context.Context, e Env, t store.Type, name string, edit func([]byte) ([]byte, error)) error {
	return locked(ctx, e, t, func() error {
		before, err := e.Store.Read(t, name)
		if errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("%s vault %q was removed meanwhile: run the command again", t, name)
		}
		if err != nil {
			return err
		}
		after, err := edit(before)
		if err != nil {
			return fmt.Errorf("%s: %w", e.Store.Path(t, name), err)
		}
		return save(ctx, e, t, name, before, after)
	})
}

// save writes a vault. What the person writes in a team vault needs no other
// approval, unless the rest of the file, by someone else, was never approved.
// before is nil for a new vault. The caller holds the lock since it read before.
func save(ctx context.Context, e Env, t store.Type, name string, before, after []byte) error {
	approve := false
	if t == store.Team {
		approve = before == nil
		if !approve {
			var err error
			if approve, err = e.Trust.Approved(name, before); err != nil {
				return err
			}
		}
	}
	if err := e.Store.Write(t, name, after); err != nil {
		return err
	}
	if approve {
		return e.Trust.Approve(ctx, name, after)
	}
	return nil
}

// acceptPlainText makes sure the person knows that secrets go to the file as
// they are. In a team vault, which goes to git, it takes a yes.
func acceptPlainText(ctx context.Context, e Env, t store.Type, vars []vault.Var) error {
	var secrets []string
	for _, v := range vars {
		if vault.LooksSecret(v.Name, v.Value) && !slices.Contains(secrets, v.Name) {
			secrets = append(secrets, v.Name)
		}
	}
	if len(secrets) == 0 {
		return nil
	}
	list := strings.Join(secrets, ", ")
	if t != store.Team {
		e.Log("warn", "Secret kept as plain text on this disk; an op:// reference keeps it in 1Password", "variables", list)
		return nil
	}
	err := e.Confirm(ctx, fmt.Sprintf("Everyone with access to the repository will read the secret in %s. Save it as plain text?", list))
	if errors.Is(err, mbkit.ErrNoTerminal) {
		return fmt.Errorf("a team vault goes to git and this looks like a secret: %s; use an op:// reference or a personal vault (--type personal), or confirm it in a terminal", list)
	}
	return err
}
