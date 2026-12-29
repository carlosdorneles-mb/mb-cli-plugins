package commands

import (
	"context"
	"fmt"

	"vault/internal/store"
)

type namedVar struct {
	Name string     `json:"name"`
	From store.Type `json:"from"`
}

// Names prints which variables a vault has, and never a value. It is what an AI
// client may call: the mask of Show guesses what is a secret, and a wrong guess
// would leave the machine.
func Names(ctx context.Context, e Env, args []string) error {
	name, merged, err := variables(ctx, e, args, "usage: mb vault names [vault]")
	if err != nil {
		return err
	}
	vars := []namedVar{} // [] in JSON, not null
	for _, r := range merged {
		vars = append(vars, namedVar{Name: r.Name, From: r.From})
	}
	if wantsJSON(e) {
		return writeJSON(e.Out, struct {
			Name      string     `json:"name"`
			Variables []namedVar `json:"variables"`
		}{name, vars})
	}
	w := table(e.Out)
	fmt.Fprintln(w, "VARIABLE\tFROM")
	for _, v := range vars {
		fmt.Fprintf(w, "%s\t%s\n", OneLine(v.Name), v.From)
	}
	return w.Flush()
}
