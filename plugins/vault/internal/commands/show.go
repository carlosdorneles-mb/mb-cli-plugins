package commands

import (
	"context"
	"errors"
	"fmt"

	"vault/internal/store"
	"vault/internal/vault"
)

const mask = "***"

type shownVar struct {
	Name   string     `json:"name"`
	Value  string     `json:"value"`
	From   store.Type `json:"from"`
	Secret bool       `json:"secret"`
}

// masked returns what may be shown of a value.
func masked(name, value string) (shown string, secret bool) {
	if vault.LooksSecret(name, value) {
		return mask, true
	}
	return value, false
}

// Show prints the variables of a vault, its files added up. Nothing runs, so a
// team file needs no approval, and no value treated as a secret is printed.
func Show(ctx context.Context, e Env, args []string) error {
	if len(args) > 1 {
		return errors.New("usage: mb vault show [vault]")
	}
	asked := ""
	if len(args) == 1 {
		// Empty is an unset variable of a script, not a request for the default.
		if asked = args[0]; asked == "" {
			return vault.ErrName
		}
	}
	name, err := Choose(ctx, e, asked)
	if err != nil {
		return err
	}
	files, _, err := Load(e, name)
	if err != nil {
		return err
	}
	if asked == "" {
		e.Log("info", "Vault "+name)
	}
	vars := []shownVar{} // [] in JSON, not null
	for _, r := range store.Merge(files) {
		value, secret := masked(r.Name, r.Value)
		vars = append(vars, shownVar{Name: r.Name, Value: value, From: r.From, Secret: secret})
	}
	if wantsJSON(e) {
		return writeJSON(e.Out, struct {
			Name      string     `json:"name"`
			Variables []shownVar `json:"variables"`
		}{name, vars})
	}
	w := table(e.Out)
	fmt.Fprintln(w, "VARIABLE\tVALUE\tFROM")
	for _, v := range vars {
		fmt.Fprintf(w, "%s\t%s\t%s\n", OneLine(v.Name), OneLine(v.Value), v.From)
	}
	return w.Flush()
}
