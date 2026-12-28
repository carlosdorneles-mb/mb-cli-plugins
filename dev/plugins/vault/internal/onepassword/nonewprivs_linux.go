package onepassword

import (
	"bytes"
	"os"
)

// noNewPrivs reports whether this process, and so op, cannot gain privileges. op
// is setgid, and the 1Password app only talks to it with that group.
func noNewPrivs() bool {
	status, err := os.ReadFile("/proc/self/status")
	return err == nil && hasNoNewPrivs(status)
}

func hasNoNewPrivs(status []byte) bool {
	return bytes.Contains(status, []byte("\nNoNewPrivs:\t1\n"))
}
