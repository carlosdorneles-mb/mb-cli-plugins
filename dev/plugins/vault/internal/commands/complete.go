package commands

import (
	"fmt"
	"maps"
	"slices"
)

// Complete prints the candidates of the TAB, which never shows an error. Only
// vault names are completed, whatever the command.
func Complete(e Env) {
	if e.Getenv("MB_COMPLETE") != "vault" {
		return
	}
	names, err := e.Store.Names()
	if err != nil {
		return
	}
	for _, name := range slices.Sorted(maps.Keys(names)) {
		fmt.Fprintln(e.Out, name)
	}
}
