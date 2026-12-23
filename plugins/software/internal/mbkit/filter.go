package mbkit

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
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

// Filter asks for one of options with "mbkit ui filter", a list searched by
// typing.
func Filter(ctx context.Context, prompt string, options []string) (string, error) {
	return ask(ctx, append([]string{"filter", prompt, "--"}, options...)...)
}

// Multiselect asks for one or more of options, none with a space in it, with
// "mbkit ui multiselect".
func Multiselect(ctx context.Context, prompt string, options []string) ([]string, error) {
	out, err := ask(ctx, append([]string{"multiselect", prompt, "--min", "1", "--"}, options...)...)
	return strings.Fields(out), err
}

// Confirm asks a yes or no question; a no is ErrDeclined.
func Confirm(ctx context.Context, prompt string) error {
	return confirm(ctx, "--", prompt)
}

// ConfirmYes is Confirm with yes already picked, so Enter accepts.
func ConfirmYes(ctx context.Context, prompt string) error {
	return confirm(ctx, "--default", "yes", "--", prompt)
}

func confirm(ctx context.Context, args ...string) error {
	_, err := ask(ctx, append([]string{"confirm"}, args...)...)
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 {
		return ErrDeclined
	}
	return err
}

func ask(ctx context.Context, args ...string) (string, error) {
	// Checked here because the message mbkit prints without a terminal talks
	// about its own --default flag, which means nothing to who ran the plugin.
	if os.Getenv("MB_NO_INTERACTIVE") == "1" {
		return "", ErrNoTerminal
	}
	tty, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		return "", ErrNoTerminal
	}
	tty.Close()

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
	return strings.TrimSpace(string(out)), nil
}
