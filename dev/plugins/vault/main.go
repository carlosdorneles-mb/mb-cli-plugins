// Command vault is the vault plugin of the mb CLI: environment variables per
// project.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"sync"
	"sync/atomic"
	"syscall"

	"vault/internal/commands"
	"vault/internal/executor"
	"vault/internal/mbkit"
	"vault/internal/onepassword"
	"vault/internal/project"
	"vault/internal/seal"
	"vault/internal/store"
	"vault/internal/trust"
)

type command func(ctx context.Context, e commands.Env, args []string) error

// Each name has its script in run/; exec is the one of mb_run_command.
var registry = map[string]command{
	"new":     commands.New,
	"encrypt": commands.Encrypt,
	"list":    commands.List,
	"show":    commands.Show,
	"names":   commands.Names,
	"set":     commands.Set,
	"unset":   commands.Unset,
	"edit":    commands.Edit,
	"use":     commands.Use,
	"trust":   commands.Trust,
	"remove":  commands.Remove,
	"exec":    executor.Run,
}

// newEnv builds what the commands need from the environment mb gives the
// plugin and the project of the current folder.
func newEnv(ctx context.Context, getenv func(string) string, stdout, stderr io.Writer, w watcher) (commands.Env, error) {
	data := getenv("MB_PLUGIN_DATA")
	if data == "" {
		// Without it, personal vaults would land under the current folder.
		return commands.Env{}, errors.New("MB_PLUGIN_DATA is not set")
	}
	dir, err := os.Getwd()
	if err != nil {
		return commands.Env{}, err
	}
	p, err := project.Find(ctx, dir)
	if err != nil {
		return commands.Env{}, err
	}
	s := store.New(data, p)
	errFile, ok := stderr.(*os.File)
	errTerminal := ok && mbkit.IsTerminal(errFile)
	return commands.Env{
		Store: s, Trust: trust.New(s.ProjectDir()),
		Keys: seal.Keys{Dir: data, Get: mbkit.StoreGet, Set: mbkit.StoreSet},
		Out:  stdout, Err: stderr, Getenv: getenv, Stdin: os.Stdin,
		Confirm: mbkit.Confirm, Select: mbkit.Select, Input: mbkit.Input, Password: mbkit.Password,
		Interactive: mbkit.Interactive, ErrTerminal: errTerminal, HoldInterrupt: w.hold, StopSignals: w.stop, Log: mbkit.Log,
	}, nil
}

// watcher controls the signals that cancel the command.
type watcher struct {
	// hold keeps Ctrl+C and SIGQUIT from canceling until release is called.
	hold func() (release func())
	// stop gives the signals back to how the process got them. One that came
	// before has already canceled when it returns.
	stop func()
}

// watchSignals is signal.NotifyContext with the signals of the keyboard, Ctrl+C
// and SIGQUIT, that can be held.
func watchSignals(parent context.Context) (context.Context, watcher) {
	signals := make(chan os.Signal, 4)
	signal.Notify(signals, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGQUIT)
	return watch(parent, signals)
}

func watch(parent context.Context, signals chan os.Signal) (context.Context, watcher) {
	ctx, cancel := context.WithCancel(parent)
	var held atomic.Int32
	done := make(chan struct{})
	go func() {
		defer close(done)
		for s := range signals {
			keyboard := s == syscall.SIGINT || s == syscall.SIGQUIT
			if !keyboard || held.Load() == 0 {
				cancel()
			}
		}
	}()
	return ctx, watcher{
		hold: func() func() {
			held.Add(1)
			return func() { held.Add(-1) }
		},
		stop: sync.OnceFunc(func() {
			signal.Stop(signals)
			close(signals)
			<-done
		}),
	}
}

func main() {
	// op runs this one, with the values it read in the environment.
	if len(os.Args) == 2 && os.Args[1] == onepassword.RefsCommand {
		if err := onepassword.PrintRefs(os.Environ(), os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	ctx, w := watchSignals(context.Background())
	code := run(ctx, os.Args[1:], os.Getenv, os.Stdout, os.Stderr, w)
	w.stop()
	os.Exit(code)
}

// run returns 0 on success, 130 when the person leaves a question or stops the
// command and 1 on a no or any failure. 2, 126 and 127 belong to mb, and only
// exec, whose failures say with executor.ExitError which one it is, uses them.
func run(ctx context.Context, args []string, getenv func(string) string, stdout, stderr io.Writer, w watcher) int {
	// In completion mode stdout carries only candidates and nothing may run.
	if getenv("MB_COMPLETE") != "" {
		if e, err := newEnv(ctx, getenv, stdout, stderr, w); err == nil {
			commands.Complete(e)
		}
		return 0
	}
	switch {
	case len(args) == 0:
		fmt.Fprintln(stderr, "missing command")
		return 1
	case registry[args[0]] == nil:
		// Not repeated: a word typed out of place may be a value.
		fmt.Fprintln(stderr, "unknown command")
		return 1
	}
	e, err := newEnv(ctx, getenv, stdout, stderr, w)
	switch {
	case err == nil:
		err = registry[args[0]](ctx, e, args[1:])
	case args[0] == "exec":
		err = &executor.ExitError{Code: executor.CodeRefused, Err: err}
	}
	var exit *executor.ExitError
	var kept *commands.KeptError
	canceled := errors.Is(err, mbkit.ErrCanceled) || errors.Is(err, context.Canceled)
	switch {
	case err == nil:
		return 0
	// Who cancels knows it, but not where the text went.
	case canceled && !errors.As(err, &kept):
		return 130
	case errors.Is(err, mbkit.ErrDeclined):
		return 1
	}
	// An error can carry a path of the repository.
	mbkit.Log("error", commands.OneLine(err.Error()))
	if canceled || ctx.Err() != nil {
		return 130
	}
	if errors.As(err, &exit) {
		return exit.Code
	}
	return 1
}
