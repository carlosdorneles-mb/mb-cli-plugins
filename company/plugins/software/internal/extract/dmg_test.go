package extract

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"software/internal/verify"
)

func dmgSrc(t *testing.T) string {
	t.Helper()
	return filepath.Join(t.TempDir(), "app.dmg")
}

func TestDmg_AttachesCopiesAndDetaches(t *testing.T) {
	t.Parallel()
	r := &fakeRunner{}
	src, apps := dmgSrc(t), t.TempDir()
	if err := Dmg(context.Background(), r, src, apps, "Tool"); err != nil {
		t.Fatal(err)
	}
	if len(r.calls) != 3 {
		t.Fatalf("calls = %v, want attach, ditto, detach", r.calls)
	}
	att, dit, det := r.calls[0], r.calls[1], r.calls[2]
	mnt := att.Args[len(att.Args)-2]
	if att.Name != "hdiutil" || strings.Join(att.Args[:4], " ") != "attach -nobrowse -readonly -mountpoint" || att.Args[len(att.Args)-1] != src {
		t.Fatalf("attach = %v", att)
	}
	if filepath.Dir(mnt) != filepath.Dir(src) {
		t.Fatalf("mount point %s is not a fresh folder next to the download", mnt)
	}
	if dit.Name != "ditto" || dit.Args[0] != filepath.Join(mnt, "Tool.app") || dit.Args[1] != filepath.Join(apps, "Tool.app") {
		t.Fatalf("ditto = %v", dit)
	}
	if det.Name != "hdiutil" || strings.Join(det.Args, " ") != "detach "+mnt {
		t.Fatalf("detach = %v", det)
	}
	if _, err := os.Stat(mnt); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("mount folder left behind: %v", err)
	}
}

func TestDmg_DetachesEvenWhenDittoFails(t *testing.T) {
	t.Parallel()
	r := &fakeRunner{fail: func(c verify.Cmd) error {
		if c.Name == "ditto" {
			return errors.New("ditto: disk full")
		}
		return nil
	}}
	err := Dmg(context.Background(), r, dmgSrc(t), t.TempDir(), "Tool")
	if err == nil || !strings.Contains(err.Error(), "disk full") {
		t.Fatalf("err = %v, want the ditto failure", err)
	}
	last := r.calls[len(r.calls)-1]
	if last.Name != "hdiutil" || last.Args[0] != "detach" {
		t.Fatalf("last call = %v, want hdiutil detach", last)
	}
}

func TestDmg_DetachesWhenContextIsCancelled(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	r := &fakeRunner{}
	r.fail = func(c verify.Cmd) error {
		if c.Name == "ditto" {
			cancel()
			return ctx.Err()
		}
		return nil
	}
	if err := Dmg(ctx, r, dmgSrc(t), t.TempDir(), "Tool"); err == nil {
		t.Fatal("want an error")
	}
	i := len(r.calls) - 1
	if r.calls[i].Args[0] != "detach" || r.ctxErrs[i] != nil {
		t.Fatalf("detach call = %v with ctx err %v, want it to run on a live context", r.calls[i], r.ctxErrs[i])
	}
}

func TestDmg_FailedAttachDoesNotDetach(t *testing.T) {
	t.Parallel()
	r := &fakeRunner{fail: func(verify.Cmd) error { return errors.New("hdiutil: bad image") }}
	src := dmgSrc(t)
	if err := Dmg(context.Background(), r, src, t.TempDir(), "Tool"); err == nil {
		t.Fatal("want an error")
	}
	if len(r.calls) != 1 {
		t.Fatalf("calls = %v, want only the attach", r.calls)
	}
}

func TestDmg_RefusesBadNamesAndExistingTarget(t *testing.T) {
	t.Parallel()
	apps := t.TempDir()
	if err := os.Mkdir(filepath.Join(apps, "Taken.app"), 0o755); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name, src, apps, app string
	}{
		{"separator", "/tmp/a.dmg", apps, "a/b"},
		{"dotdot", "/tmp/a.dmg", apps, ".."},
		{"suffix", "/tmp/a.dmg", apps, "Tool.app"},
		{"empty", "/tmp/a.dmg", apps, ""},
		{"dash src", "-a.dmg", apps, "Tool"},
		{"dash apps", "/tmp/a.dmg", "-apps", "Tool"},
		{"existing app", "/tmp/a.dmg", apps, "Taken"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			r := &fakeRunner{}
			if err := Dmg(context.Background(), r, tt.src, tt.apps, tt.app); err == nil {
				t.Fatal("want an error")
			}
			if len(r.calls) != 0 {
				t.Fatalf("ran %v despite the refusal", r.calls)
			}
		})
	}
}
