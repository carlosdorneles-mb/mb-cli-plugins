package mbkit

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

// storeKey is where the key of the vaults is in the vault of the system.
const storeKey = "vault/key"

// StoreGet returns the key from the vault of the system. ok is false only when
// mbkit is sure that there is none.
func StoreGet(ctx context.Context) (value string, ok bool, err error) {
	out, message, err := store(ctx, "", "get", storeKey, "--secret")
	var exit *exec.ExitError
	// Exit 1 is both no value and a failure, and only the failure has a message.
	if errors.As(err, &exit) && exit.ExitCode() == 1 && message == "" {
		return "", false, nil
	}
	if err != nil {
		return "", false, storeError(ctx, "read the key from", message, err)
	}
	return strings.TrimSuffix(out, "\n"), true, nil
}

// StoreSet keeps the key in the vault of the system, until it is removed.
func StoreSet(ctx context.Context, value string) error {
	_, message, err := store(ctx, value, "set", storeKey, "--secret", "--no-expiry")
	if err != nil {
		return storeError(ctx, "keep the key in", message, err)
	}
	return nil
}

func store(ctx context.Context, stdin string, args ...string) (out, message string, err error) {
	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, "mbkit", append([]string{"store"}, args...)...)
	// The details of --verbose would look like the message of a failure.
	cmd.Env = append(os.Environ(), "MB_VERBOSE=", "MB_QUIET=1")
	// Never the input of the plugin, which is of the command of the person.
	cmd.Stdin, cmd.Stdout, cmd.Stderr = strings.NewReader(stdin), &stdout, &stderr
	cmd.Cancel = func() error { return cmd.Process.Signal(os.Interrupt) }
	cmd.WaitDelay = 2 * time.Second
	err = cmd.Run()
	return stdout.String(), strings.TrimSpace(stderr.String()), err
}

func storeError(ctx context.Context, action, message string, err error) error {
	var exit *exec.ExitError
	if ctx.Err() != nil || errors.As(err, &exit) && exit.ExitCode() == 130 {
		return ErrCanceled
	}
	if message == "" {
		message = err.Error()
	}
	return fmt.Errorf("cannot %s the vault of the system: %s", action, message)
}
