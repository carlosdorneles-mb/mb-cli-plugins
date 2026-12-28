package executor

import (
	"errors"
	"maps"
	"slices"
	"strings"

	"vault/internal/store"
	"vault/internal/vault"
)

var errNoCommand = errors.New(`missing command: type it last, as in mb run "npm start"`)

func isAssignment(word string) bool {
	name, _, ok := strings.Cut(word, "=")
	return ok && vault.ValidVarName(name)
}

// SplitArgs separates the NAME=value words that follow --env from the command.
// typed are the values of --env; without one, no word is a variable.
func SplitArgs(typed, args []string) (assigned, command []string, err error) {
	n := 0
	if len(typed) > 0 {
		// The last word is always the command, which may start with NAME=value too.
		for n < len(args)-1 && isAssignment(args[n]) {
			n++
		}
		if n == len(args)-1 && isAssignment(args[n]) && !strings.ContainsAny(args[n], " \t\n") {
			return nil, nil, errNoCommand
		}
	}
	// A blank line would run nothing and succeed.
	if len(args) == 0 || strings.TrimSpace(args[n]) == "" {
		return nil, nil, errNoCommand
	}
	return slices.Concat(typed, args[:n]), args[n:], nil
}

// parseAssigned reads NAME=value words. What is not one may be a value, so the
// errors do not repeat it.
func parseAssigned(words []string) ([]vault.Var, error) {
	var vars []vault.Var
	for _, word := range words {
		if !isAssignment(word) {
			return nil, errors.New("--env takes NAME=value, with a name of letters, digits and underscores")
		}
		name, value, _ := strings.Cut(word, "=")
		if err := vault.CheckVar(name, value); err != nil {
			return nil, err
		}
		vars = append(vars, vault.Var{Name: name, Value: value})
	}
	return vars, nil
}

// Overlay puts the files, then the variables, over the ones of the vault. The
// last one wins, and the result is sorted by name.
func Overlay(vars []store.Resolved, files [][]vault.Var, assigned []vault.Var) []store.Resolved {
	byName := map[string]store.Resolved{}
	for _, v := range vars {
		byName[v.Name] = v
	}
	for _, source := range append(slices.Clip(files), assigned) {
		for _, v := range source {
			byName[v.Name] = store.Resolved{Name: v.Name, Value: v.Value}
		}
	}
	return slices.SortedFunc(maps.Values(byName), func(a, b store.Resolved) int { return strings.Compare(a.Name, b.Name) })
}
