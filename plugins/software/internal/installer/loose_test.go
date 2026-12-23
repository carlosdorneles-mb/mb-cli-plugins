package installer

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"software/internal/catalog"
	"software/internal/store"
	"software/internal/verify"
)

// hookRunner runs the real commands, after before.
type hookRunner struct{ before func(verify.Cmd) }

func (r hookRunner) Run(ctx context.Context, c verify.Cmd) (string, error) {
	r.before(c)
	return verify.ExecRunner{}.Run(ctx, c)
}

func looseFixture(t *testing.T) (f *fixture, path, content string) {
	t.Helper()
	f = newFixture(t)
	f.addVersion("1.0.0", false)
	path, content = f.link("tool"), "#!/bin/sh\necho tool 0.9.0\n"
	if err := os.MkdirAll(f.layout.Bin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
		t.Fatal(err)
	}
	f.svc.Runner = hookRunner{func(verify.Cmd) {}}
	if res, err := f.svc.AdoptFiles("tool", "0.9.0"); err != nil || !res.Adopted {
		t.Fatalf("adopt = %+v, %v", res, err)
	}
	return f, path, content
}

func TestUpdate_LooseFilesComeBackWhenItFails(t *testing.T) {
	t.Parallel()
	for name, arrange := range map[string]func(*fixture){
		"state not saved": func(f *fixture) {
			f.svc.Runner = hookRunner{func(c verify.Cmd) {
				if strings.Contains(c.Name, ".staging-") {
					_ = os.Chmod(f.layout.Data, 0o500)
				}
			}}
			f.t.Cleanup(func() { _ = os.Chmod(f.layout.Data, 0o700) })
		},
		"bad download": func(f *fixture) {
			a := f.artifact("1.0.0")
			a.SHA256 = strings.Repeat("0", 64)
			f.setArtifact("1.0.0", a)
		},
		"folder of the person": func(f *fixture) {
			if err := os.MkdirAll(filepath.Join(f.layout.Opt, "tool", "mine"), 0o755); err != nil {
				f.t.Fatal(err)
			}
		},
	} {
		f, path, content := looseFixture(t)
		arrange(f)
		if _, err := f.update("tool", false); err == nil {
			t.Errorf("%s: no error", name)
		}
		fi, err := os.Lstat(path)
		if err != nil || !fi.Mode().IsRegular() {
			t.Errorf("%s: %s = %v, %v", name, path, fi, err)
			continue
		}
		if got, _ := os.ReadFile(path); string(got) != content {
			t.Errorf("%s: content = %q", name, got)
		}
		if entries, _ := os.ReadDir(f.layout.Bin); len(entries) != 1 {
			t.Errorf("%s: left in Bin: %v", name, entries)
		}
		if rec, ok := f.record(); !ok || !rec.Preexisting || rec.Version != "0.9.0" {
			t.Errorf("%s: record = %+v", name, rec)
		}
	}
}

// The state file is plain JSON: it must not turn remove into a way to delete
// any command in Bin.
func TestRemove_LooseRecordNamesOnlyItsCommands(t *testing.T) {
	t.Parallel()
	f, _, _ := looseFixture(t)
	other := f.link("other")
	if err := os.WriteFile(other, nil, 0o755); err != nil {
		t.Fatal(err)
	}
	rec, _ := f.record()
	rec.Links = append(rec.Links, other)
	if err := f.layout.SaveState(store.State{Records: map[string]store.Record{"tool": rec}}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Remove(context.Background(), "tool"); err == nil || !strings.Contains(err.Error(), "refusing") {
		t.Errorf("err = %v", err)
	}
	for _, p := range rec.Links {
		if _, err := os.Stat(p); err != nil {
			t.Error(err)
		}
	}
}

func TestRevokedVersion(t *testing.T) {
	t.Parallel()
	svc := &Service{Catalog: map[string]catalog.Software{"tool": {Versions: map[string]catalog.Version{
		"3": {Revoked: true}, "2.9.0": {Revoked: true}, "4.0": {Revoked: true}, "4": {},
		"16.16": {}, "16.16-0ubuntu0.1": {Revoked: true},
	}}}}
	for have, want := range map[string]string{
		"3": "3", "3.0": "3", "1:3.0-1": "", "3.1": "", "2.9": "2.9.0", "2.9.0": "2.9.0", "2.9.1": "",
		"4": "", "4.0": "4.0", "": "",
		"16.16-0ubuntu0.1": "16.16-0ubuntu0.1", "16.16-0ubuntu0.2": "", "1:16.16-0ubuntu0.1": "16.16-0ubuntu0.1", "16.16-0ubuntu0.1-1": "16.16-0ubuntu0.1", "30": "",
	} {
		if got := svc.RevokedVersion("tool", have); got != want {
			t.Errorf("RevokedVersion(%q) = %q, want %q", have, got, want)
		}
	}
}
