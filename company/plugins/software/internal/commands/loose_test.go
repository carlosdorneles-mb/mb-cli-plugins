package commands

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"software/internal/mbkit"
	"software/internal/verify"
)

// echoRunner answers what the one-line script c.Name would echo. Running a file
// just written fails with "text file busy" when a parallel test forks meanwhile.
type echoRunner struct{}

func (echoRunner) Run(_ context.Context, c verify.Cmd) (string, error) {
	script, err := os.ReadFile(c.Name)
	if err != nil {
		return "", err
	}
	_, said, _ := strings.Cut(string(script), "echo ")
	return said, nil
}

// withLoose is served 1 and 2 with a copy of tool at have, a plain file in
// Bin that this plugin did not put there.
func withLoose(t *testing.T, have string) (f *fixture, path string) {
	t.Helper()
	f = served(t, "2", "1", "2", "3")
	entry := f.svc.Catalog["tool"]
	entry.VersionCommand = []string{"tool"}
	f.svc.Catalog["tool"] = entry
	f.svc.Runner = echoRunner{}
	path = filepath.Join(f.svc.Layout.Bin, "tool")
	f.svc.LookPath = func(string) (string, error) {
		if _, err := os.Stat(path); err != nil {
			return "", exec.ErrNotFound
		}
		return path, nil
	}
	if err := os.MkdirAll(f.svc.Layout.Bin, 0o755); err != nil {
		t.Fatal(err)
	}
	writeLoose(t, path, have)
	return f, path
}

func writeLoose(t *testing.T, path, have string) {
	t.Helper()
	if err := os.WriteFile(path, []byte("#!/bin/sh\necho tool "+have+".0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
}

func isLink(t *testing.T, path string) bool {
	t.Helper()
	fi, err := os.Lstat(path)
	return err == nil && fi.Mode()&os.ModeSymlink != 0
}

// recordLoose leaves the copy recorded and in place, as an update does with one it could not replace.
func recordLoose(t *testing.T, f *fixture) {
	t.Helper()
	if err := adoptLoose(context.Background(), f.env(), []string{"tool"}); err != nil {
		t.Fatal(err)
	}
}

func TestLoose_RecordedThenReplacedByUpdate(t *testing.T) {
	t.Parallel()
	f, path := withLoose(t, "1")
	recordLoose(t, f)
	out, err := listWith(t, f)
	if err != nil || !strings.Contains(out, "update available") || isLink(t, path) {
		t.Fatalf("list = %q, %v", out, err)
	}
	if rec, _ := f.record(t); rec.Version != "1.0" || !rec.Preexisting || len(rec.Links) != 1 {
		t.Fatalf("record = %+v", rec)
	}
	f.takeOut()
	if err := Update(context.Background(), f.env(), []string{"tool"}); err != nil {
		t.Fatal(err)
	}
	if got := f.takeOut(); got != "updated tool 1.0 -> 2\n" || !isLink(t, path) {
		t.Errorf("update = %q", got)
	}
	if rec, _ := f.record(t); rec.Version != "2" || rec.Preexisting || rec.Previous != "" {
		t.Errorf("record = %+v", rec)
	}
	if entries, _ := os.ReadDir(f.svc.Layout.Bin); len(entries) != 1 {
		t.Errorf("left in Bin: %v", entries)
	}
}

func TestLoose_EachCommandTakesItOver(t *testing.T) {
	t.Parallel()
	install := func(ctx context.Context, e Env) error { return Install(ctx, e, []string{"tool"}) }
	update := func(ctx context.Context, e Env) error { return Update(ctx, e, []string{"tool"}) }
	all := func(ctx context.Context, e Env) error { return Update(ctx, e, nil) }
	for _, c := range []struct {
		name, have string
		run        func(context.Context, Env) error
		replaced   bool
	}{
		{"install", "1", install, true},
		{"update", "1", update, true},
		{"update all", "1", all, true},
		{"install, up to date", "2", install, false},
		{"update, up to date", "2", update, false},
		{"update all, up to date", "2", all, false},
		{"update, newer", "3", update, false},
		{"update all, newer", "3", all, false},
	} {
		f, path := withLoose(t, c.have)
		if err := c.run(context.Background(), f.env()); err != nil {
			t.Errorf("%s: %v", c.name, err)
		}
		rec, _ := f.record(t)
		if isLink(t, path) != c.replaced || rec.Preexisting == c.replaced || rec.Version != "2" {
			t.Errorf("%s: replaced = %v, record = %+v", c.name, isLink(t, path), rec)
		}
		if out, _ := listWith(t, f); c.have == "3" && (!strings.Contains(out, "3.0") || !strings.Contains(out, "ok")) {
			t.Errorf("%s: list = %q", c.name, out)
		}
	}
}

func TestLoose_OwnUpdaterMovedToARevokedVersion(t *testing.T) {
	t.Parallel()
	f, path := withLoose(t, "2")
	recordLoose(t, f)
	entry := f.svc.Catalog["tool"]
	bad := entry.Versions["3"]
	bad.Revoked = true
	entry.Versions["3"] = bad // the tool prints 3.0
	writeLoose(t, path, "3")
	if out, _ := listWith(t, f); !strings.Contains(out, "revoked") {
		t.Errorf("list = %q", out)
	}
	if err := Update(context.Background(), f.env(), nil); err != nil || !isLink(t, path) {
		t.Errorf("update: %v, output %q", err, f.out.String())
	}
}

func TestLoose_LinkOrSilentFileIsLeftAlone(t *testing.T) {
	t.Parallel()
	for name, prepare := range map[string]func(path string) error{
		"link": func(path string) error {
			real := filepath.Join(filepath.Dir(filepath.Dir(path)), "elsewhere")
			if err := os.Rename(path, real); err != nil {
				return err
			}
			return os.Symlink(real, path)
		},
		"no version": func(path string) error { return os.WriteFile(path, []byte("#!/bin/sh\necho hi\n"), 0o755) },
	} {
		f, path := withLoose(t, "1")
		if err := prepare(path); err != nil {
			t.Fatal(err)
		}
		if _, err := listWith(t, f); err != nil {
			t.Fatal(err)
		}
		if err := Install(context.Background(), f.env(), []string{"tool"}); err == nil {
			t.Errorf("%s: install went over it", name)
		}
		if rec, ok := f.record(t); ok {
			t.Errorf("%s: record = %+v", name, rec)
		}
	}
}

func TestLoose_RemoveAsksBeforeDeletingTheOriginals(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, yes string
		answer    error
		asked     bool
		gone      bool
	}{
		{name: "yes", yes: "0", asked: true, gone: true},
		{name: "no", yes: "0", answer: mbkit.ErrDeclined, asked: true},
		{name: "no terminal", yes: "0", answer: mbkit.ErrNoTerminal, asked: true},
		{name: "--yes", yes: "1", gone: true},
	} {
		f, path := withLoose(t, "1")
		recordLoose(t, f)
		// A folder the person keeps where this plugin would install.
		mine := filepath.Join(f.svc.Layout.Opt, "tool", "mine")
		if err := os.MkdirAll(mine, 0o755); err != nil {
			t.Fatal(err)
		}
		e := f.withEnv(map[string]string{"MB_YES": c.yes})
		question := ""
		e.Confirm = func(_ context.Context, q string) error { question = q; return c.answer }
		err := Remove(context.Background(), e, []string{"tool"})
		_, statErr := os.Lstat(path)
		_, recorded := f.record(t)
		if (err == nil) != c.gone || os.IsNotExist(statErr) != c.gone || recorded == c.gone {
			t.Errorf("%s: err = %v, file = %v, recorded = %v", c.name, err, statErr, recorded)
		}
		if strings.Contains(question, path) != c.asked {
			t.Errorf("%s: question = %q", c.name, question)
		}
		if _, err := os.Stat(mine); err != nil {
			t.Errorf("%s: the person's folder is gone", c.name)
		}
	}
}
