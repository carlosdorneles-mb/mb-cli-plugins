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
	// ErrNoTerminal means nobody can be asked.
	ErrNoTerminal = errors.New("no terminal to ask in")
)

// Filter asks for one of options with "mbkit ui filter", a list searched by
// typing.
func Filter(ctx context.Context, prompt string, options []string) (string, error) {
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

	cmd := exec.CommandContext(ctx, "mbkit", append([]string{"ui", "filter", prompt, "--"}, options...)...)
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
