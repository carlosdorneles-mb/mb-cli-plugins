package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"syscall"

	"software/internal/catalog"
	"software/internal/commands"
	"software/internal/installer"
	"software/internal/mbkit"
	"software/internal/store"
	"software/internal/verify"
)

type command func(ctx context.Context, args []string) error

// newService builds the installer from the environment mb gives the plugin:
// the catalog ships inside the plugin, the state lives in its data folder.
func newService(getenv func(string) string) (*installer.Service, error) {
	dir := getenv("MB_PLUGIN_DIR")
	if dir == "" {
		return nil, errors.New("MB_PLUGIN_DIR is not set")
	}
	layout, err := store.NewLayout(getenv)
	if err != nil {
		return nil, err
	}
	cat, err := catalog.Load(os.DirFS(filepath.Join(dir, "catalog")))
	if err != nil {
		return nil, err
	}
	var problems []error
	for _, name := range sortedKeys(cat) {
		problems = append(problems, catalog.Validate(cat[name])...)
	}
	if err := errors.Join(problems...); err != nil {
		return nil, fmt.Errorf("invalid catalog: %w", err)
	}
	osName, osVersion := hostOS(runtime.GOOS, os.ReadFile, verify.ExecRunner{})
	return &installer.Service{
		OS: osName, OSVersion: osVersion,
		Catalog:  cat,
		Layout:   layout,
		Runner:   verify.ExecRunner{},
		Platform: catalog.Current(),
		CanSudo:  installer.DefaultCanSudo,
		Log:      mbkit.Log,
	}, nil
}

// hostOS names the running system the way the catalog does. What cannot be
// read comes back empty, and then only versions without an os limit install.
func hostOS(goos string, readFile func(string) ([]byte, error), r verify.Runner) (name, version string) {
	if goos == "darwin" {
		out, err := r.Run(context.Background(), verify.Cmd{Name: "/usr/bin/sw_vers", Args: []string{"-productVersion"}})
		if err != nil {
			return "macos", ""
		}
		return "macos", strings.TrimSpace(out)
	}
	data, err := readFile("/etc/os-release")
	if err != nil {
		return "", ""
	}
	for _, line := range strings.Split(string(data), "\n") {
		key, val, _ := strings.Cut(strings.TrimSpace(line), "=")
		val = strings.Trim(val, `"'`)
		switch key {
		case "ID":
			name = val
		case "VERSION_ID":
			version = val
		}
	}
	return name, version
}

func sortedKeys(m map[string]catalog.Software) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// registry maps each manifest command to its handler.
func registry(getenv func(string) string, stdout, stderr io.Writer) map[string]command {
	withService := func(fn func(context.Context, commands.Env, []string) error) command {
		return func(ctx context.Context, args []string) error {
			svc, err := newService(getenv)
			if err != nil {
				return err
			}
			return fn(ctx, commands.Env{
				Svc: svc, Out: stdout, Err: stderr, Getenv: getenv,
				Color: commands.ColorEnabled(getenv, stdout), Links: commands.LinksEnabled(getenv, stdout),
				Choose: mbkit.Filter, Confirm: mbkit.Confirm,
			}, args)
		}
	}
	// installed only needs the state file; a broken catalog costs it the
	// revoked and not-in-catalog notes, not the whole listing.
	installed := func(ctx context.Context, args []string) error {
		env := commands.Env{Out: stdout, Err: stderr, Getenv: getenv}
		svc, err := newService(getenv)
		if err == nil {
			env.Svc = svc
			return commands.InstalledState(ctx, env, args, true)
		}
		layout, lerr := store.NewLayout(getenv)
		if lerr != nil {
			return err
		}
		fmt.Fprintf(stderr, "catalog unavailable: %v\n", err)
		env.Svc = &installer.Service{Layout: layout}
		return commands.InstalledState(ctx, env, args, false)
	}
	return map[string]command{
		"list":      withService(commands.List),
		"info":      withService(commands.Info),
		"install":   withService(commands.Install),
		"update":    withService(commands.Update),
		"installed": installed,
		"remove":    withService(commands.Remove),
	}
}

// complete prints the candidates for the software argument. The wrapper
// passes the command first, then the positionals already typed.
func complete(getenv func(string) string, args []string, stdout io.Writer) {
	if len(args) != 1 {
		return // only the first positional is a software name
	}
	var pick func(commands.Env) []string
	switch args[0] {
	case "install", "info", "update":
		pick = func(e commands.Env) []string { return commands.Complete(e, getenv("MB_COMPLETE")) }
	case "remove":
		// Only an installed software can be removed.
		pick = func(e commands.Env) []string {
			if getenv("MB_COMPLETE") != "software" {
				return nil
			}
			return commands.CompleteInstalled(e)
		}
	default:
		return
	}
	svc, err := newService(getenv)
	if err != nil {
		return // the TAB never shows an error
	}
	for _, c := range pick(commands.Env{Svc: svc, Out: stdout, Getenv: getenv}) {
		fmt.Fprintln(stdout, c)
	}
}

// exitSignals cancel the context instead of killing the process, so the
// deferred cleanup (the /tmp work dir, the staging folder) always runs. mb
// forwards SIGHUP (closed terminal) and SIGQUIT too, and Go's default action
// for both exits without running defers.
var exitSignals = []os.Signal{syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGQUIT}

func signalContext() (context.Context, context.CancelFunc) {
	return signal.NotifyContext(context.Background(), exitSignals...)
}

func main() {
	ctx, stop := signalContext()
	code := run(ctx, os.Args[1:], os.Getenv, os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

// run returns 0 on success, 130 when the person leaves a question, 1 without
// a message when the answer is no, both as mb does, and 1 on any failure: 2, 126 and 127 belong to mb and the shell, so the
// plugin never uses them.
func run(ctx context.Context, args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	// In completion mode stdout carries only candidates and nothing may run.
	if getenv("MB_COMPLETE") != "" {
		complete(getenv, args, stdout)
		return 0
	}
	if len(args) == 0 {
		fmt.Fprintln(stderr, "missing command")
		return 1
	}
	handler, ok := registry(getenv, stdout, stderr)[args[0]]
	if !ok {
		fmt.Fprintf(stderr, "unknown command %q\n", args[0])
		return 1
	}
	if err := handler(ctx, args[1:]); errors.Is(err, mbkit.ErrCanceled) {
		return 130
	} else if errors.Is(err, mbkit.ErrDeclined) {
		return 1
	} else if err != nil {
		mbkit.Log("error", err.Error())
		return 1
	}
	return 0
}
