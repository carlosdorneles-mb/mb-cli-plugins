package commands

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"vault/internal/mbkit"
	"vault/internal/seal"
	"vault/internal/store"
	"vault/internal/vault"
)

// protect returns vars as they go to the file: in a personal or global vault, the
// secrets are encrypted. In a team vault, which goes to git and which no key of
// this machine could open elsewhere, a secret as plain text takes a yes.
func protect(ctx context.Context, e Env, t store.Type, name string, vars []vault.Var) ([]vault.Var, error) {
	var secrets []string
	var sealed []vault.Var
	for _, v := range vars {
		switch {
		case vault.IsSealed(v.Value):
			sealed = append(sealed, v)
		case vault.LooksSecret(v.Name, v.Value) && !slices.Contains(secrets, v.Name):
			secrets = append(secrets, v.Name)
		}
	}
	list := strings.Join(secrets, ", ")
	if t == store.Team {
		if len(sealed) > 0 {
			return nil, errSealedInTeam(sealed[0].Name)
		}
		if len(secrets) == 0 {
			return vars, nil
		}
		err := e.Confirm(ctx, fmt.Sprintf("Everyone with access to the repository will read the secret in %s. Save it as plain text?", list))
		if errors.Is(err, mbkit.ErrNoTerminal) {
			return nil, fmt.Errorf("a team vault goes to git and this looks like a secret: %s; use an op:// reference or a personal vault (--type personal), or confirm it in a terminal", list)
		}
		return vars, err
	}

	// Moved in the editor, or typed: it must still open where it is now.
	if len(sealed) > 0 {
		key, err := e.Keys.Key(ctx)
		if err != nil {
			return nil, fmt.Errorf("cannot check the encrypted value of %s: %w", sealed[0].Name, err)
		}
		for _, v := range sealed {
			if _, err := key.Open(string(t), name, v.Name, v.Value); err != nil {
				return nil, fmt.Errorf("variable %s: %w; type the secret itself", v.Name, err)
			}
		}
	}
	if len(secrets) == 0 {
		return vars, nil
	}
	key, err := writingKey(ctx, e)
	switch {
	case err == nil:
		return sealVars(key, t, name, vars), nil
	case ctx.Err() != nil, errors.Is(err, mbkit.ErrCanceled), errors.Is(err, mbkit.ErrDeclined), errors.Is(err, seal.ErrNoKey):
		return nil, err
	}
	e.Log("warn", "Cannot encrypt: "+OneLine(err.Error()))
	answer := e.Confirm(ctx, fmt.Sprintf("Keep the secret in %s as plain text on this disk?", list))
	if errors.Is(answer, mbkit.ErrNoTerminal) {
		return nil, fmt.Errorf("the secret in %s was not saved: %w; use an op:// reference, or confirm plain text in a terminal", list, err)
	}
	return vars, answer
}

// writingKey returns the key for new secrets. Losing the old one is not decided
// for the person, who may still get it back.
func writingKey(ctx context.Context, e Env) (seal.Key, error) {
	key, err := e.Keys.Ensure(ctx, false)
	if !errors.Is(err, seal.ErrKeyLost) {
		return key, err
	}
	answer := e.Confirm(ctx, "The key of your encrypted secrets is not in the vault of the system any more, and without it they cannot be read. Create a new key? You will have to set those secrets again.")
	if errors.Is(answer, mbkit.ErrNoTerminal) {
		return seal.Key{}, fmt.Errorf("%w: run the command in a terminal to create a new one", err)
	}
	if answer != nil {
		return seal.Key{}, answer
	}
	return e.Keys.Ensure(ctx, true)
}

// sealVars encrypts the secrets that are still plain text.
func sealVars(key seal.Key, t store.Type, name string, vars []vault.Var) []vault.Var {
	out := slices.Clone(vars)
	for i, v := range out {
		if !vault.IsSealed(v.Value) && vault.LooksSecret(v.Name, v.Value) {
			out[i].Value = key.Seal(string(t), name, v.Name, v.Value)
		}
	}
	return out
}

func errSealedInTeam(variable string) error {
	return fmt.Errorf("variable %s: a team vault cannot have an encrypted value, which only opens on one machine; use an op:// reference", variable)
}

// Unseal puts the values in place of the encrypted ones of the vault. What did not
// come from a vault stays as it is.
func Unseal(ctx context.Context, e Env, name string, vars []store.Resolved) ([]store.Resolved, error) {
	var key *seal.Key
	out := slices.Clone(vars)
	for i, v := range out {
		if v.From == "" || !vault.IsSealed(v.Value) {
			continue
		}
		if v.From == store.Team {
			return nil, errSealedInTeam(v.Name)
		}
		if key == nil {
			k, err := e.Keys.Key(ctx)
			if err != nil {
				return nil, unreadable(v, name, err)
			}
			key = &k
		}
		value, err := key.Open(string(v.From), name, v.Name, v.Value)
		if err != nil {
			return nil, unreadable(v, name, err)
		}
		out[i].Value = value
	}
	return out, nil
}

func unreadable(v store.Resolved, name string, err error) error {
	// Only these are for good; a vault of the system that is locked opens later.
	if errors.Is(err, seal.ErrNoKey) || errors.Is(err, seal.ErrOtherKey) || errors.Is(err, seal.ErrDamaged) {
		return fmt.Errorf("cannot read %s: %w; set it again with mb vault set %s %s --type %s", v.Name, err, name, v.Name, v.From)
	}
	return fmt.Errorf("cannot read %s: %w", v.Name, err)
}

// Encrypt encrypts the secrets that a vault has as plain text.
func Encrypt(ctx context.Context, e Env, args []string) error {
	if len(args) != 1 {
		return errors.New("usage: mb vault encrypt <vault>")
	}
	name := args[0]
	t, err := pickType(ctx, e, name)
	if err != nil {
		return err
	}
	if t == store.Team {
		return errors.New("a team vault cannot be encrypted: the key is only on this machine; use op:// references")
	}
	data, err := e.Store.Read(t, name)
	if err != nil {
		return err
	}
	pending, err := plainSecrets(data)
	if err != nil {
		return fmt.Errorf("%s: %w", e.Store.Path(t, name), err)
	}
	if len(pending) == 0 {
		e.Log("info", "No plain text secret in vault "+name)
		return nil
	}
	key, err := writingKey(ctx, e)
	if err != nil {
		return err
	}
	var done []string
	err = change(ctx, e, t, name, func(data []byte) ([]byte, error) {
		// Again: the vault may have changed since.
		pending, err := plainSecrets(data)
		if err != nil {
			return nil, err
		}
		for _, v := range sealVars(key, t, name, pending) {
			if data, err = vault.SetVar(data, v.Name, v.Value); err != nil {
				return nil, err
			}
			done = append(done, v.Name)
		}
		return data, nil
	})
	if err != nil {
		return err
	}
	e.Log("success", "Encrypted the secrets of vault "+name, "type", string(t), "variables", strings.Join(done, ", "))
	return nil
}

func plainSecrets(data []byte) ([]vault.Var, error) {
	f, err := vault.Parse(data)
	return slices.DeleteFunc(f.Vars, func(v vault.Var) bool {
		return vault.IsSealed(v.Value) || !vault.LooksSecret(v.Name, v.Value)
	}), err
}
