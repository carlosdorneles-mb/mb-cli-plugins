package atomicfile

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLock(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "private")
	path := filepath.Join(dir, "lock")
	unlock, err := Lock(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]os.FileMode{path: 0o600, dir: 0o700} {
		if info, err := os.Stat(path); err != nil || info.Mode().Perm() != want {
			t.Errorf("%s: %v, %v; want mode %o", path, info, err, want)
		}
	}

	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := Lock(canceled, path); !errors.Is(err, context.Canceled) {
		t.Errorf("busy and canceled: %v", err)
	}
	got := make(chan error, 1)
	go func() {
		unlock, err := Lock(ctx, path)
		if err == nil {
			unlock()
		}
		got <- err
	}()
	select {
	case err := <-got:
		t.Fatalf("did not wait: %v", err)
	case <-time.After(50 * time.Millisecond):
	}
	unlock()
	select {
	case err := <-got:
		if err != nil {
			t.Error(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the lock was not given back")
	}

	// Nothing to wait for.
	if unlock, err = Lock(canceled, path); err != nil {
		t.Fatalf("free and canceled: %v", err)
	}
	unlock()

	link := filepath.Join(dir, "link")
	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}
	if _, err := Lock(ctx, link); err == nil {
		t.Error("followed a link")
	}
}
