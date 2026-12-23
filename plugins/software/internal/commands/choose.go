package commands

import (
	"context"
	"errors"
	"fmt"

	"software/internal/mbkit"
	"software/internal/store"
)

var prompts = map[string]string{
	"info":    "Which software to show?",
	"install": "Which software to install?",
	"remove":  "Which software to remove?",
}

// nameArg returns the software named in args or, without one, the one the
// person picks from options. command picks the question and goes in the messages.
func nameArg(ctx context.Context, e Env, command string, args, options []string) (string, error) {
	switch {
	case len(args) == 1:
		return args[0], nil
	case len(args) > 1:
		return "", fmt.Errorf("usage: %s <software>", command)
	case len(options) == 0:
		return "", fmt.Errorf("no software to %s", command)
	}
	name, err := e.Choose(ctx, prompts[command], options)
	if errors.Is(err, mbkit.ErrNoTerminal) {
		return "", fmt.Errorf("missing software name; run: mb software %s <software>", command)
	}
	return name, err
}

// offered lists the software that runs on this machine, plus the installed
// ones when withInstalled is set and without them otherwise. A hidden one shows
// up only once it is installed.
func offered(e Env, st store.State, withInstalled bool) []string {
	host := e.Svc.CurrentHost()
	var names []string
	for _, name := range sortedNames(e.Svc.Catalog) {
		_, installed := st.Records[name]
		_, runs := e.Svc.Catalog[name].RecommendedFor(host)
		if installed && withInstalled || runs && !installed && !e.Svc.Catalog[name].Hidden {
			names = append(names, name)
		}
	}
	return names
}
