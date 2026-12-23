package mbkit

import (
	"context"
	"os"
	"os/exec"
	"time"
)

// Sudo reports whether "sudo -n" can run now. "mbkit sudo" asks for the
// password when it is needed and there is a terminal, and says why when sudo
// cannot be used.
func Sudo(ctx context.Context) bool {
	cmd := exec.CommandContext(ctx, "mbkit", "sudo", "--reason", "System packages are installed and removed with sudo.")
	cmd.Stdin, cmd.Stderr = os.Stdin, os.Stderr
	// An interrupt lets sudo give the terminal back; a kill would leave it
	// without echo.
	cmd.Cancel = func() error { return cmd.Process.Signal(os.Interrupt) }
	cmd.WaitDelay = 2 * time.Second
	return cmd.Run() == nil
}
