// Package mbkit asks and logs through the mbkit binary, so the plugin looks
// like mb and its lines follow --quiet and --verbose and land in mb.log.
package mbkit

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"
)

var (
	// ErrCanceled is the person leaving the question with Esc or Ctrl+C.
	ErrCanceled = errors.New("canceled")
	// ErrDeclined is the person answering no.
	ErrDeclined = errors.New("declined")
	// ErrNoTerminal means nobody can be asked.
	ErrNoTerminal = errors.New("no terminal to ask in")
)

// Confirm asks a yes or no question; a no is ErrDeclined.
func Confirm(ctx context.Context, prompt string) error {
	_, err := ask(ctx, "confirm", "--", prompt)
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 {
		return ErrDeclined
	}
	return err
}

// Select asks for one of options.
func Select(ctx context.Context, prompt string, options []string) (string, error) {
	return ask(ctx, append([]string{"select", prompt, "--"}, options...)...)
}

// Input asks for one line of text, again and again until it matches pattern.
func Input(ctx context.Context, prompt, pattern string) (string, error) {
	return ask(ctx, "input", "--pattern", pattern, "--", prompt)
}

// Password asks for a value without showing it.
func Password(ctx context.Context, prompt string) (string, error) {
	return ask(ctx, "password", "--", prompt)
}

// Interactive reports whether there is someone to ask.
func Interactive() bool {
	if os.Getenv("MB_NO_INTERACTIVE") == "1" {
		return false
	}
	tty, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		return false
	}
	tty.Close()
	return true
}

// ask returns what "mbkit ui" printed, byte for byte but the final newline:
// spaces can be part of a password.
func ask(ctx context.Context, args ...string) (string, error) {
	// Checked here because the message mbkit prints without a terminal talks
	// about its own --default flag, which means nothing to who ran the plugin.
	if !Interactive() {
		return "", ErrNoTerminal
	}

	cmd := exec.CommandContext(ctx, "mbkit", append([]string{"ui"}, args...)...)
	cmd.Stdin, cmd.Stderr = os.Stdin, os.Stderr
	// An interrupt lets mbkit give the terminal back; a kill would leave it raw.
	cmd.Cancel = func() error { return cmd.Process.Signal(os.Interrupt) }
	cmd.WaitDelay = 2 * time.Second
	out, err := cmd.Output()
	var exit *exec.ExitError
	switch {
	case errors.As(err, &exit) && exit.ExitCode() == 130, ctx.Err() != nil:
		return "", ErrCanceled
	case err != nil:
		return "", fmt.Errorf("ask with mbkit: %w", err)
	}
	return strings.TrimSuffix(string(out), "\n"), nil
}

// Interrupted reports whether err is of a program that Ctrl+C ended, or that says
// so with its exit code.
func Interrupted(err error) bool {
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		return false
	}
	status, ok := exit.Sys().(syscall.WaitStatus)
	return ok && status.Signaled() && status.Signal() == syscall.SIGINT || exit.ExitCode() == 128+int(syscall.SIGINT)
}

// mbkit reads these as style in a message, and a name or a path can have them.
var plain = strings.NewReplacer(`\`, `\\`, "*", `\*`, "_", `\_`, "~", `\~`, "`", "\\`")

// logArgs builds the mbkit command line. attrs alternate key, value; a
// trailing key without a value is dropped.
func logArgs(level, msg string, attrs []string) []string {
	// The message may start with "--", a flag named in an error for example.
	args := []string{"log", level, "--", plain.Replace(msg)}
	for i := 0; i+1 < len(attrs); i += 2 {
		args = append(args, attrs[i]+"="+attrs[i+1])
	}
	return args
}

// Log runs "mbkit log". Outside data goes in attrs, and never a value of a
// variable.
func Log(level, msg string, attrs ...string) {
	cmd := exec.Command("mbkit", logArgs(level, msg, attrs)...)
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	// A failed log never fails the plugin.
	_ = cmd.Run()
}
