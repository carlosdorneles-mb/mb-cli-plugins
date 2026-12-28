package commands

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"vault/internal/store"
)

type listed struct {
	Name    string       `json:"name"`
	Types   []store.Type `json:"types"`
	Default bool         `json:"default"`
}

// List prints the vaults of the project and the global ones.
func List(_ context.Context, e Env, args []string) error {
	if len(args) != 0 {
		return errors.New("usage: mb vault list")
	}
	names, err := e.Store.Names()
	if err != nil {
		return err
	}
	def, err := e.Store.Default()
	if err != nil {
		return err
	}
	vaults := []listed{} // [] in JSON, not null
	for _, name := range slices.Sorted(maps.Keys(names)) {
		vaults = append(vaults, listed{name, names[name], name == def})
	}
	WarnMisnamed(e)
	if wantsJSON(e) {
		return writeJSON(e.Out, vaults)
	}
	if len(vaults) == 0 {
		_, err := fmt.Fprintln(e.Out, "No vaults. Create one with: mb vault new")
		return err
	}
	w := table(e.Out)
	fmt.Fprintln(w, "NAME\tTYPE\tDEFAULT")
	for _, v := range vaults {
		types := make([]string, len(v.Types))
		for i, t := range v.Types {
			types[i] = string(t)
		}
		mark := "-"
		if v.Default {
			mark = "yes"
		}
		fmt.Fprintf(w, "%s\t%s\t%s\n", v.Name, strings.Join(types, ","), mark)
	}
	return w.Flush()
}

// WarnMisnamed tells which files of the team folder are left out because of
// their names. A failure to find out is not one of the command.
func WarnMisnamed(e Env) {
	files, err := e.Store.Misnamed()
	if err != nil || len(files) == 0 {
		return
	}
	for i, file := range files {
		files[i] = OneLine(file)
	}
	e.Log("warn", "Ignored files in .mb/vaults: a vault is <name>.yaml, with lowercase letters, digits and hyphens in the name", "files", strings.Join(files, ", "))
}
