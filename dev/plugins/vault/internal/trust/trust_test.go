package trust

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
)

func approved(t *testing.T, tr *Trust, name, content string) bool {
	t.Helper()
	ok, err := tr.Approved(name, []byte(content))
	if err != nil {
		t.Fatal(err)
	}
	return ok
}

func approve(t *testing.T, tr *Trust, name, content string) {
	t.Helper()
	if err := tr.Approve(context.Background(), name, []byte(content)); err != nil {
		t.Error(err)
	}
}

func TestApprove(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "projects", "app-1")
	tr := New(dir)
	const first, second = "env:\n  A: zzvalue\n", "env:\n  A: zzvaluf\n"

	if approved(t, tr, "dev", first) {
		t.Error("new content is approved")
	}
	approve(t, tr, "dev", first)
	// Another instance: the approval is on disk.
	tr = New(dir)
	if !approved(t, tr, "dev", first) {
		t.Error("approved content is not approved")
	}
	if approved(t, tr, "dev", second) {
		t.Error("a changed byte is approved")
	}
	if approved(t, tr, "local", first) {
		t.Error("dev approves local")
	}
	approve(t, tr, "dev", second)
	approve(t, tr, "dev", second)
	if !approved(t, tr, "dev", first) || !approved(t, tr, "dev", second) {
		t.Error("an approved content was forgotten")
	}

	path := filepath.Join(dir, "trust.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "zzvalu") {
		t.Errorf("trust.json holds content: %s", data)
	}
	// Two hashes: the repeated approval is stored once.
	if got := strings.Count(string(data), `"`); got != 6 {
		t.Errorf("trust.json = %s", data)
	}
	for path, want := range map[string]fs.FileMode{path: 0o600, dir: 0o700} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != want {
			t.Errorf("mode of %s = %o, want %o", path, got, want)
		}
	}
}

func TestParallelApprovalsAreAllKept(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	var wg sync.WaitGroup
	for i := range 12 {
		wg.Go(func() { approve(t, New(dir), "dev", strconv.Itoa(i)) })
	}
	wg.Wait()
	for i := range 12 {
		if !approved(t, New(dir), "dev", strconv.Itoa(i)) {
			t.Errorf("approval %d was lost", i)
		}
	}
}

func TestBrokenFile(t *testing.T) {
	t.Parallel()
	tests := map[string]func(path string) error{
		"not JSON":    func(p string) error { return os.WriteFile(p, []byte("{"), 0o600) },
		"empty":       func(p string) error { return os.WriteFile(p, nil, 0o600) },
		"null":        func(p string) error { return os.WriteFile(p, []byte("null"), 0o600) },
		"other shape": func(p string) error { return os.WriteFile(p, []byte(`{"dev":true}`), 0o600) },
		// A folder cannot be read, whoever runs the test.
		"unreadable": func(p string) error { return os.Mkdir(p, 0o700) },
	}
	for name, breakIt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			path := filepath.Join(dir, "trust.json")
			if err := breakIt(path); err != nil {
				t.Fatal(err)
			}
			before, _ := os.ReadFile(path)
			tr := New(dir)
			if ok, err := tr.Approved("dev", []byte("x")); ok || err == nil {
				t.Errorf("Approved = %v, %v; want an error", ok, err)
			}
			if err := tr.Approve(context.Background(), "dev", []byte("x")); err == nil {
				t.Error("Approve replaced a file it cannot read")
			}
			if after, _ := os.ReadFile(path); string(after) != string(before) {
				t.Errorf("file changed from %q to %q", before, after)
			}
		})
	}
}
