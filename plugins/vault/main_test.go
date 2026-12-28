package main

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

type result struct {
	code           int
	stdout, stderr string
}

var noSignals = watcher{hold: func() func() { return func() {} }, stop: func() {}}

func check(t *testing.T, env map[string]string, args []string, want result) {
	t.Helper()
	var out, errOut strings.Builder
	code := run(context.Background(), args, func(k string) string { return env[k] }, &out, &errOut, noSignals)
	if got := (result{code, out.String(), errOut.String()}); got != want {
		t.Errorf("run(%q, %v) = %+v, want %+v", args, env, got, want)
	}
}

func TestRun(t *testing.T) {
	t.Parallel()
	for name := range registry {
		// No data folder: the TAB stays silent.
		check(t, map[string]string{"MB_COMPLETE": "vault"}, []string{name}, result{})
	}
	check(t, nil, nil, result{1, "", "missing command\n"})
	// A word that is not a command may be a value typed out of place, so it is not repeated.
	check(t, nil, []string{"zzvalue"}, result{1, "", "unknown command\n"})
}

// Not parallel: it changes the process environment and folder.
func TestRunReads(t *testing.T) {
	bin, data, work := t.TempDir(), t.TempDir(), t.TempDir()
	logged := filepath.Join(bin, "logged")
	script := "#!/bin/sh\nprintf '%s ' \"$@\" >> " + logged + "\n"
	if err := os.WriteFile(filepath.Join(bin, "mbkit"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(git, filepath.Join(bin, "git")); err != nil {
		t.Fatal(err)
	}
	// Without the op of this machine.
	t.Setenv("PATH", bin)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(work))
	t.Chdir(work)
	if err := os.MkdirAll(filepath.Join(work, ".mb", "vaults"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, ".mb", "vaults", "dev.yaml"), []byte("env:\n  A: b\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{"MB_PLUGIN_DATA": data}
	check(t, env, []string{"list"}, result{0, "NAME  TYPE  DEFAULT\ndev   team  -\n", ""})
	check(t, env, []string{"show"}, result{0, "VARIABLE  VALUE  FROM\nA         b      team\n", ""})
	check(t, map[string]string{"MB_PLUGIN_DATA": data, "MB_COMPLETE": "vault"}, []string{"show"}, result{0, "dev\n", ""})

	check(t, env, []string{"set", "dev", "B", "2"}, result{})
	check(t, env, []string{"unset", "dev", "A"}, result{})
	check(t, env, []string{"show", "dev"}, result{0, "VARIABLE  VALUE  FROM\nB         2      team\n", ""})
	check(t, map[string]string{"MB_PLUGIN_DATA": data, "MB_FLAG_TYPE": "personal"}, []string{"new", "mine"}, result{})
	check(t, env, []string{"use", "mine"}, result{})
	check(t, env, []string{"remove", "mine"}, result{})
	check(t, env, []string{"list"}, result{0, "NAME  TYPE  DEFAULT\ndev   team  -\n", ""})

	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if code := run(canceled, []string{"list"}, func(k string) string { return env[k] }, io.Discard, io.Discard, noSignals); code != 130 {
		t.Errorf("canceled: code %d, want 130", code)
	}

	// Errors go to the log of mb.
	check(t, env, []string{"show", "ghost"}, result{code: 1})
	check(t, nil, []string{"list"}, result{code: 1})
	// If it ran, it would take the place of this process and fail the tests.
	check(t, nil, []string{"exec", "exit 3"}, result{code: 126})
	check(t, map[string]string{"MB_PLUGIN_DATA": data, "MB_FLAG_VAULT": "ghost"}, []string{"exec", "exit 3"}, result{code: 2})
	got, err := os.ReadFile(logged)
	if err != nil {
		t.Fatal(err)
	}
	for _, part := range []string{`log error -- vault "ghost" not found`, `MB\_PLUGIN\_DATA is not set`} {
		if !strings.Contains(string(got), part) {
			t.Errorf("log = %q, want %q", got, part)
		}
	}
}

// Not parallel: the signals go to the whole process.
func TestSignals(t *testing.T) {
	send := func(s syscall.Signal) {
		t.Helper()
		if err := syscall.Kill(os.Getpid(), s); err != nil {
			t.Fatal(err)
		}
	}
	for _, s := range []syscall.Signal{syscall.SIGINT, syscall.SIGQUIT, syscall.SIGTERM} {
		ctx, w := watchSignals(context.Background())
		release := w.hold()
		send(syscall.SIGINT)
		send(syscall.SIGQUIT)
		select {
		case <-ctx.Done():
			t.Error("a held Ctrl+C or SIGQUIT canceled")
		case <-time.After(100 * time.Millisecond):
		}
		if s != syscall.SIGTERM {
			release()
		}
		send(s) // SIGTERM gets through even when held
		select {
		case <-ctx.Done():
		case <-time.After(5 * time.Second):
			t.Errorf("%v did not cancel", s)
		}
		w.stop()
		w.stop() // after exec failed
	}
}

// A signal delivered just before stop is not lost, whether or not the watch had
// the time to read it.
func TestStopSignals(t *testing.T) {
	t.Parallel()
	for range 200 {
		signals := make(chan os.Signal, 1)
		ctx, w := watch(context.Background(), signals)
		signals <- syscall.SIGINT
		w.stop()
		if ctx.Err() == nil {
			t.Fatal("a signal was lost")
		}
	}
}
