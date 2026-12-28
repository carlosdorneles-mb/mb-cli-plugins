package mbkit

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestLogArgs(t *testing.T) {
	t.Parallel()
	got := logArgs("info", "--msg", []string{"a", "1", "dangling"})
	want := []string{"log", "info", "--", "--msg", "a=1"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("logArgs = %q, want %q", got, want)
	}
}

// mbkit reads some characters of a message as style.
func TestLogArgsKeepTheText(t *testing.T) {
	t.Parallel()
	got := logArgs("info", "Saved __A__ in /a/*b*/~~c~~/`d`\\", []string{"file", "__x__"})
	want := []string{"log", "info", "--", "Saved \\_\\_A\\_\\_ in /a/\\*b\\*/\\~\\~c\\~\\~/\\`d\\`\\\\", "file=__x__"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("logArgs = %q, want %q", got, want)
	}
}

func TestIsTerminal(t *testing.T) {
	t.Parallel()
	null, err := os.OpenFile(os.DevNull, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer null.Close()
	file, err := os.Create(filepath.Join(t.TempDir(), "x"))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if IsTerminal(null) || IsTerminal(file) {
		t.Error("a file or the null device is a terminal")
	}
	if tty, err := os.OpenFile("/dev/tty", os.O_RDWR, 0); err == nil {
		defer tty.Close()
		if !IsTerminal(tty) {
			t.Error("the terminal is not one")
		}
	}
}

func TestAsk(t *testing.T) {
	ctx := context.Background()
	t.Setenv("MB_NO_INTERACTIVE", "1")
	if _, err := Password(ctx, "Value?"); !errors.Is(err, ErrNoTerminal) {
		t.Errorf("Password with MB_NO_INTERACTIVE = %v", err)
	}
	if Interactive() {
		t.Error("Interactive with MB_NO_INTERACTIVE")
	}
	tty, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		t.Skip("no controlling terminal")
	}
	tty.Close()

	dir := t.TempDir()
	args := filepath.Join(dir, "args")
	fake := func(script string) {
		if err := os.WriteFile(filepath.Join(dir, "mbkit"), []byte("#!/bin/sh\n"+script+"\n"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("MB_NO_INTERACTIVE", "0")
	t.Setenv("PATH", dir)

	// The answer is a value: only the newline mbkit adds comes off.
	fake(`printf '%s ' "$@" > ` + args + `; printf '  pass word  \n'`)
	if got, err := Password(ctx, "Value?"); err != nil || got != "  pass word  " {
		t.Errorf("Password = %q, %v", got, err)
	}
	if got, _ := os.ReadFile(args); strings.TrimSpace(string(got)) != "ui password -- Value?" {
		t.Errorf("password args = %q", got)
	}
	if _, err := Select(ctx, "Which?", []string{"a", "b"}); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(args); strings.TrimSpace(string(got)) != "ui select Which? -- a b" {
		t.Errorf("select args = %q", got)
	}

	if _, err := Input(ctx, "Name?", "^a$"); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(args); strings.TrimSpace(string(got)) != "ui input --pattern ^a$ -- Name?" {
		t.Errorf("input args = %q", got)
	}

	fake("exit 1")
	if err := Confirm(ctx, "Sure?"); !errors.Is(err, ErrDeclined) {
		t.Errorf("Confirm no = %v", err)
	}
	fake("exit 130")
	if err := Confirm(ctx, "Sure?"); !errors.Is(err, ErrCanceled) {
		t.Errorf("Confirm canceled = %v", err)
	}
}
