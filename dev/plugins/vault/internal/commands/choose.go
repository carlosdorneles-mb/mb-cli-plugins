package commands

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"vault/internal/mbkit"
	"vault/internal/store"
	"vault/internal/vault"
)

var (
	// ErrNoVault is a project without any vault, its own or global.
	ErrNoVault = errors.New("no vault found; create one with: mb vault new")
	// ErrManyVaults is more than one vault and nobody to ask.
	ErrManyVaults = errors.New("more than one vault; name one (mb run --vault <name>, mb vault show <name>) or set a default with mb vault use <name>")

	// What was typed is not repeated: it may be a value out of place.
	errVarName = errors.New("invalid variable name: use letters, digits and underscores, and type the value as another word")
)

// Choose returns the vault to work on: the asked one, the default of the
// project, the only one there is or the one the person picks.
func Choose(ctx context.Context, e Env, asked string) (string, error) {
	names, err := e.Store.Names()
	if err != nil {
		return "", err
	}
	if asked != "" {
		if _, err := typesOf(names, asked); err != nil {
			return "", err
		}
		return asked, nil
	}
	def, err := e.Store.Default()
	if err != nil {
		return "", err
	}
	if def != "" {
		if _, ok := names[def]; !ok {
			return "", fmt.Errorf("default vault %q not found; change it with mb vault use <name> or remove it with mb vault use --clear", def)
		}
		return def, nil
	}
	sorted := slices.Sorted(maps.Keys(names))
	switch len(sorted) {
	case 0:
		return "", ErrNoVault
	case 1:
		return sorted[0], nil
	}
	name, err := e.Select(ctx, "Which vault?", sorted)
	if errors.Is(err, mbkit.ErrNoTerminal) {
		return "", fmt.Errorf("%w: %s", ErrManyVaults, strings.Join(sorted, ", "))
	}
	return name, err
}

// typesOf returns where the vault typed by the person is.
func typesOf(names map[string][]store.Type, asked string) ([]store.Type, error) {
	if !vault.ValidName(asked) {
		return nil, vault.ErrName
	}
	types, ok := names[asked]
	if !ok {
		return nil, fmt.Errorf("vault %q not found; see mb vault list, or create it with mb vault new", asked)
	}
	return types, nil
}

// Load reads every file of a vault, parsed and as it is on disk.
func Load(e Env, name string) (map[store.Type]vault.File, map[store.Type][]byte, error) {
	names, err := e.Store.Names()
	if err != nil {
		return nil, nil, err
	}
	types, err := typesOf(names, name)
	if err != nil {
		return nil, nil, err
	}
	files, raw := map[store.Type]vault.File{}, map[store.Type][]byte{}
	for _, t := range types {
		data, err := e.Store.Read(t, name)
		if err != nil {
			return nil, nil, err
		}
		f, err := vault.Parse(data)
		if err != nil {
			return nil, nil, fmt.Errorf("%s: %w", e.Store.Path(t, name), err)
		}
		files[t], raw[t] = f, data
	}
	return files, raw, nil
}

// variables returns the vault that the person asked for, or the default one, with its files added up.
func variables(ctx context.Context, e Env, args []string, usage string) (string, []store.Resolved, error) {
	if len(args) > 1 {
		return "", nil, errors.New(usage)
	}
	asked := ""
	if len(args) == 1 {
		// Empty is an unset variable of a script, not a request for the default.
		if asked = args[0]; asked == "" {
			return "", nil, vault.ErrName
		}
	}
	name, err := Choose(ctx, e, asked)
	if err != nil {
		return "", nil, err
	}
	files, _, err := Load(e, name)
	if err != nil {
		return "", nil, err
	}
	if asked == "" {
		e.Log("info", "Vault "+name)
	}
	return name, store.Merge(files), nil
}
