package store

import (
	"maps"
	"slices"
	"strings"

	"vault/internal/vault"
)

// Resolved is a variable after the vaults of one name are added up.
type Resolved struct {
	Name, Value, Account string
	From                 Type
}

// Merge adds up the files of one vault, variable by variable: global, then
// team, then personal, and the last one wins. The result is sorted by name.
func Merge(files map[Type]vault.File) []Resolved {
	vars := map[string]Resolved{}
	for _, t := range mergeOrder {
		f := files[t]
		for _, v := range f.Vars {
			vars[v.Name] = Resolved{Name: v.Name, Value: v.Value, Account: f.Account, From: t}
		}
	}
	return slices.SortedFunc(maps.Values(vars), func(a, b Resolved) int { return strings.Compare(a.Name, b.Name) })
}
