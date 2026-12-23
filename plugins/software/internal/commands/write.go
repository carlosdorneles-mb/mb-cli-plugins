package commands

import (
	"context"
	"errors"
	"fmt"
	"io"

	"software/internal/installer"
)

// Install installs one software. --version (MB_FLAG_VERSION) picks a version
// and pins it.
func Install(ctx context.Context, e Env, args []string) error {
	var options []string
	if len(args) == 0 {
		st, err := e.Svc.Layout.LoadState()
		if err != nil {
			return err
		}
		options = offered(e, st, false)
	}
	name, err := nameArg(ctx, e, "install", args, options)
	if err != nil {
		return err
	}
	version := e.Getenv("MB_FLAG_VERSION")
	res, err := e.Svc.Install(ctx, installer.Request{Name: name, Version: version, Pin: version != ""})
	if err != nil {
		return err
	}
	printResult(e.Out, res)
	return nil
}

// Update moves one software, or every installed one, to the recommended
// version. --force (MB_FLAG_FORCE) reinstalls, pinned ones included.
func Update(ctx context.Context, e Env, args []string) error {
	if len(args) > 1 {
		return errors.New("usage: update [<software>] [--force]")
	}
	name := ""
	if len(args) == 1 {
		name = args[0]
	}
	results, err := e.Svc.Update(ctx, name, e.Getenv("MB_FLAG_FORCE") == "1")
	// What did succeed is printed even when another software failed.
	for _, r := range results {
		printResult(e.Out, r)
	}
	if err == nil && name == "" && len(results) == 0 {
		fmt.Fprintln(e.Out, "No software installed.")
	}
	return err
}

// Remove uninstalls one software. The manifest marks it destructive, so mb
// has already asked for confirmation (or got --yes). The plugin only asks
// which one, when no name was given.
func Remove(ctx context.Context, e Env, args []string) error {
	name, err := nameArg(ctx, e, "remove", args, CompleteInstalled(e))
	if err != nil {
		return err
	}
	if e.Svc.Log != nil {
		e.Svc.Log("debug", "Removal confirmed", "yes", e.Getenv("MB_YES"))
	}
	res, err := e.Svc.Remove(ctx, name)
	if err != nil {
		return err
	}
	if res.Changed {
		fmt.Fprintf(e.Out, "removed %s\n", res.Name)
	} else {
		fmt.Fprintf(e.Out, "forgot %s%s\n", res.Name, note(res.Reason))
	}
	return nil
}

func printResult(w io.Writer, r installer.Result) {
	switch {
	case r.Skipped:
		fmt.Fprintf(w, "skipped %s%s\n", r.Name, note(r.Reason))
	case !r.Changed:
		fmt.Fprintf(w, "%s is already at %s%s\n", r.Name, r.Version, note(r.Reason))
	case r.From != "" && r.From != r.Version:
		fmt.Fprintf(w, "updated %s %s -> %s%s\n", r.Name, r.From, r.Version, note(r.Reason))
	case r.From != "":
		fmt.Fprintf(w, "reinstalled %s %s%s\n", r.Name, r.Version, note(r.Reason))
	default:
		fmt.Fprintf(w, "installed %s %s%s\n", r.Name, r.Version, note(r.Reason))
	}
}

func note(reason string) string {
	if reason == "" {
		return ""
	}
	return " (" + reason + ")"
}
