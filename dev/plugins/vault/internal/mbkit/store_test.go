package mbkit

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Not parallel: it changes the PATH of the process.
func TestStore(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	t.Setenv("PATH", dir+":/usr/bin:/bin")
	t.Setenv("MB_VERBOSE", "1")
	seen := filepath.Join(dir, "seen")
	fake := func(script string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, "mbkit"), []byte("#!/bin/sh\n"+script+"\n"), 0o700); err != nil {
			t.Fatal(err)
		}
	}

	fake(`echo zzkey`)
	if got, ok, err := StoreGet(ctx); got != "zzkey" || !ok || err != nil {
		t.Errorf("get = %q, %v, %v", got, ok, err)
	}
	// Verbose details are not the message of a failure.
	fake(`[ -z "$MB_VERBOSE" ] || echo details >&2; exit 1`)
	if _, ok, err := StoreGet(ctx); ok || err != nil {
		t.Errorf("no value = %v, %v", ok, err)
	}
	for name, script := range map[string]string{
		"locked": `echo "it is locked" >&2; exit 1`, "old mbkit": `echo "unknown command" >&2; exit 2`, "silent": `exit 2`,
	} {
		fake(script)
		if _, ok, err := StoreGet(ctx); ok || err == nil {
			t.Errorf("%s = %v, %v; want a failure", name, ok, err)
		}
	}
	fake(`exit 130`)
	if _, _, err := StoreGet(ctx); !errors.Is(err, ErrCanceled) {
		t.Errorf("canceled = %v", err)
	}
	if err := StoreSet(ctx, "zzkey"); !errors.Is(err, ErrCanceled) {
		t.Errorf("set canceled = %v", err)
	}

	fake(`{ echo "$@"; cat; } > ` + seen)
	if err := StoreSet(ctx, "zzkey"); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(seen)
	if args, stdin, _ := strings.Cut(string(data), "\n"); args != "store set vault/key --secret --no-expiry" || stdin != "zzkey" {
		t.Errorf("args %q, stdin %q", args, stdin)
	}
}
