package commands

import (
	"context"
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
	name, merged, err := variables(ctx, e, args, "usage: mb vault show [vault]")
	if err != nil {
		return err
	}
	vars := []shownVar{} // [] in JSON, not null
	for _, r := range merged {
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
