package extract

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"software/internal/verify"
)

// fakeRunner records every command; fail picks the ones that return an error.
type fakeRunner struct {
	mu    sync.Mutex
	calls []verify.Cmd
	// ctxErrs[i] is the context error seen by calls[i].
	ctxErrs []error
	fail    func(c verify.Cmd) error
}

func (r *fakeRunner) Run(ctx context.Context, c verify.Cmd) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, c)
	r.ctxErrs = append(r.ctxErrs, ctx.Err())
	if r.fail != nil {
		return "", r.fail(c)
	}
	return "", nil
}

func TestDeb_RunsDpkgDebX(t *testing.T) {
	t.Parallel()
	r := &fakeRunner{}
	if err := Deb(context.Background(), r, "/tmp/x/app.deb", "/opt/dst"); err != nil {
		t.Fatal(err)
	}
	if len(r.calls) != 1 {
		t.Fatalf("calls = %v, want one", r.calls)
	}
	c := r.calls[0]
	if c.Name != "dpkg-deb" || strings.Join(c.Args, " ") != "-x /tmp/x/app.deb /opt/dst" {
		t.Fatalf("cmd = %s %v", c.Name, c.Args)
	}
}

func TestDeb_RefusesPathsThatLookLikeOptions(t *testing.T) {
	t.Parallel()
	tests := []struct{ name, src, dst string }{
		{"src", "-x", "/opt/dst"},
		{"dst", "/tmp/a.deb", "--help"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			r := &fakeRunner{}
			if err := Deb(context.Background(), r, tt.src, tt.dst); err == nil {
				t.Fatal("want an error")
			}
			if len(r.calls) != 0 {
				t.Fatalf("ran %v despite the bad path", r.calls)
			}
		})
	}
}

func TestDeb_RealDpkgDeb_ExtractsTree(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("dpkg-deb"); err != nil {
		t.Skip("dpkg-deb not in PATH")
	}
	pkg := t.TempDir()
	write := func(rel, body string, mode os.FileMode) {
		p := filepath.Join(pkg, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), mode); err != nil {
			t.Fatal(err)
		}
	}
	write("DEBIAN/control", "Package: tiny\nVersion: 1.2.3\nArchitecture: all\nMaintainer: t <t@example.com>\nDescription: tiny\n", 0o644)
	write("usr/bin/tiny", "#!/bin/sh\necho tiny\n", 0o755)
	deb := filepath.Join(t.TempDir(), "tiny.deb")
	if out, err := exec.Command("dpkg-deb", "-b", pkg, deb).CombinedOutput(); err != nil {
		t.Fatalf("dpkg-deb -b: %v: %s", err, out)
	}

	dst := filepath.Join(t.TempDir(), "out")
	if err := Deb(context.Background(), verify.ExecRunner{}, deb, dst); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(filepath.Join(dst, "usr", "bin", "tiny"))
	if err != nil || fi.Mode().Perm()&0o111 == 0 {
		t.Fatalf("usr/bin/tiny: %v, %v", fi, err)
	}
	if _, err := os.Stat(filepath.Join(dst, "DEBIAN")); err == nil {
		t.Fatal("control data must not be extracted")
	}
}
