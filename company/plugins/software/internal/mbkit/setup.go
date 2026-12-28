package mbkit

import (
	"context"
	"os"
	"os/exec"
	"time"
)

// RunSetup runs a program in the person's terminal, since it may show progress
// or ask something. Its output goes to stderr: stdout is the plugin's result.
func RunSetup(ctx context.Context, program string, args []string) error {
	cmd := exec.CommandContext(ctx, program, args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stderr, os.Stderr
	cmd.Cancel = func() error { return cmd.Process.Signal(os.Interrupt) }
	cmd.WaitDelay = 10 * time.Second
	err := cmd.Run()
	if ctx.Err() != nil {
		return ErrCanceled
	}
	return err
}
