package commands

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"vault/internal/mbkit"
	"vault/internal/store"
	"vault/internal/vault"
)

type handler func(context.Context, Env, []string) error

const typed = "zzvalue" // stands for a value: never in an error or a log

// url has a password, which makes it a secret whatever the variable is.
var url = "postgres://" + "app:" + typed + "@db/x"

func (f *fixture) read(t *testing.T, typ store.Type, name string) string {
	t.Helper()
	data, err := f.env.Store.Read(typ, name)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// value is the one that a command would get.
func (f *fixture) value(t *testing.T, typ store.Type, name, variable string) string {
	t.Helper()
	file, err := vault.Parse([]byte(f.read(t, typ, name)))
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range file.Vars {
		if v.Name == variable {
			got, err := Unseal(context.Background(), f.env, name, []store.Resolved{{Name: v.Name, Value: v.Value, From: typ}})
			if err != nil {
				t.Fatal(err)
			}
			return got[0].Value
		}
	}
	return "<absent>"
}

func (f *fixture) exists(typ store.Type, name string) bool {
	_, err := f.env.Store.Read(typ, name)
	return !errors.Is(err, fs.ErrNotExist)
}

func (f *fixture) approved(t *testing.T, name string) bool {
	t.Helper()
	ok, err := f.env.Trust.Approved(name, []byte(f.read(t, store.Team, name)))
	if err != nil {
		t.Fatal(err)
	}
	return ok
}

func (f *fixture) approve(t *testing.T, name string) {
	t.Helper()
	if err := f.env.Trust.Approve(context.Background(), name, []byte(f.read(t, store.Team, name))); err != nil {
		t.Fatal(err)
	}
}

// answer makes Confirm answer with err and records the question.
func (f *fixture) answer(err error) {
	f.env.Confirm = func(_ context.Context, prompt string) error {
		f.asked = append(f.asked, prompt)
		return err
	}
}

func (f *fixture) ok(t *testing.T, run handler, args ...string) {
	t.Helper()
	if err := run(context.Background(), f.env, args); err != nil {
		t.Errorf("%q: %v", args, err)
	}
	f.leaks(t, "")
}

// refused checks that the error has every part and no value.
func (f *fixture) refused(t *testing.T, run handler, args []string, parts ...string) {
	t.Helper()
	err := run(context.Background(), f.env, args)
	if err == nil {
		t.Errorf("%q was accepted", args)
		return
	}
	for _, part := range parts {
		if !strings.Contains(err.Error(), part) {
			t.Errorf("%q: error %q, want %q", args, err, part)
		}
	}
	f.leaks(t, err.Error())
}

func (f *fixture) leaks(t *testing.T, more string) {
	t.Helper()
	if all := strings.Join(f.logged, "\n") + strings.Join(f.asked, "\n") + f.out.String() + f.err.String() + more; strings.Contains(all, typed) {
		t.Errorf("the value was shown: %q", all)
	}
}

func TestNew(t *testing.T) {
	t.Parallel()
	f := setup(t)
	f.refused(t, New, []string{"dev"}, "--type")
	f.refused(t, New, nil, "mb vault new <name>", "--type")
	if f.exists(store.Personal, "dev") {
		t.Fatal("created without a type")
	}

	labels := []string{"Only me, in this project", "Everyone on this project (goes to git)", "Only me, in all my projects"}
	for i, typ := range []store.Type{store.Personal, store.Team, store.Global} {
		f.env.Select = func(_ context.Context, _ string, options []string) (string, error) {
			f.asked = options
			return options[i], nil
		}
		f.ok(t, New, "asked")
		if !slices.Equal(f.asked, labels) || !f.exists(typ, "asked") {
			t.Errorf("%s: options %q, exists %v", typ, f.asked, f.exists(typ, "asked"))
		}
	}
	if !f.approved(t, "asked") {
		t.Error("a team vault created by the person is not approved")
	}

	f.env.Select = func(context.Context, string, []string) (string, error) {
		t.Error("asked the type with --type")
		return "", mbkit.ErrCanceled
	}
	f.vars["MB_FLAG_TYPE"] = "personal"
	f.env.Input = func(_ context.Context, _, pattern string) (string, error) {
		if pattern != vault.NamePattern {
			t.Errorf("pattern = %q", pattern)
		}
		return "typed", nil
	}
	f.ok(t, New)
	if !f.exists(store.Personal, "typed") {
		t.Error("the typed name was not used")
	}
	before := f.read(t, store.Personal, "typed")
	f.refused(t, New, []string{"typed"}, "already exists")
	if f.read(t, store.Personal, "typed") != before {
		t.Error("changed an existing vault")
	}
	f.vars["MB_FLAG_TYPE"] = "global"
	f.ok(t, New, "typed") // another type of the same name

	f.refused(t, New, []string{""}, "invalid vault name")
	f.refused(t, New, []string{"ZZ" + typed}, "invalid vault name")
	f.refused(t, New, []string{"a", typed}, "usage")
	f.vars["MB_FLAG_TYPE"] = typed
	f.refused(t, New, []string{"b"}, "--type")
}

func TestNewFromFile(t *testing.T) {
	t.Parallel()
	f := setup(t)
	path := filepath.Join(t.TempDir(), "x.env")
	file := func(content string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	f.vars["MB_FLAG_FROM_FILE"] = path
	f.vars["MB_FLAG_TYPE"] = "team"

	file("A=1\nexport B='two words'\nA=3\n")
	f.ok(t, New, "plain")
	if f.value(t, store.Team, "plain", "A") != "3" || f.value(t, store.Team, "plain", "B") != "two words" || !f.approved(t, "plain") {
		t.Errorf("imported:\n%s", f.read(t, store.Team, "plain"))
	}

	// All or nothing.
	file("A=1\n" + typed + "\n")
	f.refused(t, New, []string{"bad"}, path, "line 2")
	f.vars["MB_FLAG_FROM_FILE"] = path + ".none"
	f.refused(t, New, []string{"bad"}, path+".none")
	f.vars["MB_FLAG_FROM_FILE"] = path

	file("A=1\nAPI_TOKEN=" + typed + "\nDB_URL=" + url + "\nREF_TOKEN=op://a/b/c\n")
	f.refused(t, New, []string{"bad"}, "API_TOKEN", "DB_URL", "op://")
	f.answer(mbkit.ErrDeclined)
	if err := New(context.Background(), f.env, []string{"bad"}); !errors.Is(err, mbkit.ErrDeclined) {
		t.Errorf("declined: %v", err)
	}
	if f.exists(store.Team, "bad") {
		t.Error("a refused import left a vault")
	}
	if len(f.asked) != 1 || !strings.Contains(f.asked[0], "API_TOKEN, DB_URL") || strings.Contains(f.asked[0], "REF_TOKEN") {
		t.Errorf("asked = %q", f.asked)
	}
	f.answer(nil)
	f.ok(t, New, "bad")
	if f.value(t, store.Team, "bad", "DB_URL") != url {
		t.Error("the confirmed import is not whole")
	}

	f.answer(mbkit.ErrCanceled) // not asked for the other types
	f.logged = nil
	f.vars["MB_FLAG_TYPE"] = "personal"
	f.ok(t, New, "mine")
	if got := f.read(t, store.Personal, "mine"); strings.Contains(got, typed) || !strings.Contains(got, "REF_TOKEN: op://a/b/c") {
		t.Errorf("imported:\n%s", got)
	}
	if f.value(t, store.Personal, "mine", "DB_URL") != url {
		t.Error("the encrypted import does not read back")
	}

	file("")
	f.ok(t, New, "nothing")
	f.ok(t, Show, "nothing")
}

func TestSet(t *testing.T) {
	t.Parallel()
	f := setup(t)
	f.write(t, store.Personal, "dev", "env:\n  KEPT: \"1\" # note\n")
	stdin := func(content string) {
		f.vars["MB_FLAG_STDIN"] = "1"
		f.env.Stdin = strings.NewReader(content)
	}
	want := func(variable, value string) {
		t.Helper()
		if got := f.value(t, store.Personal, "dev", variable); got != value {
			t.Errorf("%s = %q, want %q", variable, got, value)
		}
	}

	f.ok(t, Set, "dev", "DEBUG", "true")
	want("DEBUG", "true")
	f.ok(t, Set, "dev", "EMPTY", "")
	want("EMPTY", "")
	f.ok(t, Set, "dev", "DB_PASSWORD", "")
	want("DB_PASSWORD", "")
	if !strings.Contains(f.read(t, store.Personal, "dev"), "# note") {
		t.Error("lost a comment")
	}
	f.refused(t, Set, []string{"dev", "API_TOKEN", typed}, "--stdin", "API_TOKEN")
	f.refused(t, Set, []string{"dev", "DB_URL", url}, "--stdin")
	want("API_TOKEN", "<absent>")
	want("DB_URL", "<absent>")
	f.ok(t, Set, "dev", "API_TOKEN", "op://a/b/c")
	want("API_TOKEN", "op://a/b/c")

	// What is not a name may be a value, whole or in part.
	for _, bad := range []string{"", typed + "=", typed + "=x", "x " + typed, "1" + typed} {
		f.refused(t, Set, []string{"dev", bad}, "invalid variable name")
		f.refused(t, Set, []string{"dev", bad, "x"}, "invalid variable name")
	}
	f.refused(t, Set, []string{"dev", "MB_X", "1"}, "MB_X")
	f.refused(t, Set, []string{"dev", "A", "op://$" + typed + "/b/c"}, "$")
	f.refused(t, Set, []string{"dev"}, "usage")
	f.refused(t, Set, []string{"dev", "A", "b", typed}, "usage")
	f.refused(t, Set, []string{"", "A", "b"}, "invalid vault name")
	f.refused(t, Set, []string{"ZZ" + typed, "A", "b"}, "invalid vault name")

	// Without a value: asked with Password.
	f.refused(t, Set, []string{"dev", "ASKED"}, "--stdin")
	f.env.Password = func(_ context.Context, prompt string) (string, error) {
		// The field of mbkit joins the lines of a pasted key.
		if !strings.Contains(prompt, "one line") || !strings.Contains(prompt, "--stdin") {
			t.Errorf("prompt = %q", prompt)
		}
		return " " + typed + " ", nil
	}
	f.ok(t, Set, "dev", "ASKED")
	want("ASKED", " "+typed+" ")
	f.env.Password = func(context.Context, string) (string, error) { return "", nil }
	f.refused(t, Set, []string{"dev", "ASKED"}, "empty")
	f.env.Password = func(context.Context, string) (string, error) { return "", mbkit.ErrCanceled }
	if err := Set(context.Background(), f.env, []string{"dev", "ASKED"}); !errors.Is(err, mbkit.ErrCanceled) {
		t.Errorf("canceled: %v", err)
	}
	want("ASKED", " "+typed+" ")

	stdin("x\n")
	f.ok(t, Set, "dev", "PIPED")
	want("PIPED", "x")
	stdin("two\nlines\n\n")
	f.ok(t, Set, "dev", "PIPED")
	want("PIPED", "two\nlines\n")
	stdin("y\n")
	f.refused(t, Set, []string{"dev", "PIPED", typed}, "--stdin")
	f.refused(t, Set, []string{"dev", "PIPED", ""}, "--stdin")
	for _, empty := range []string{"", "\n"} {
		stdin(empty)
		f.refused(t, Set, []string{"dev", "PIPED"}, "empty")
	}
	stdin(strings.Repeat("x", 1<<20+1))
	f.refused(t, Set, []string{"dev", "PIPED"}, "larger")
	want("PIPED", "two\nlines\n")

	// Personal: encrypted, with nothing to ask or to warn about.
	f.logged = nil
	stdin(typed)
	f.ok(t, Set, "dev", "API_TOKEN")
	want("API_TOKEN", typed)
	if got := f.read(t, store.Personal, "dev"); strings.Contains(got, "API_TOKEN: "+typed) || !strings.Contains(got, "API_TOKEN: enc:v1:") {
		t.Errorf("not encrypted:\n%s", got)
	}
	if len(f.logged) != 1 || !strings.HasPrefix(f.logged[0], "success ") {
		t.Errorf("logged = %q", f.logged)
	}
}

func TestSetInTeamAsksForASecret(t *testing.T) {
	t.Parallel()
	for source, prepare := range map[string]func(*fixture){
		"question": func(f *fixture) {
			f.env.Password = func(context.Context, string) (string, error) { return typed, nil }
		},
		"stdin": func(f *fixture) {
			f.vars["MB_FLAG_STDIN"] = "1"
			f.env.Stdin = strings.NewReader(typed + "\n")
		},
	} {
		f := setup(t)
		f.write(t, store.Team, "dev", "env: {}\n")
		prepare(f)
		f.refused(t, Set, []string{"dev", "API_TOKEN"}, "API_TOKEN", "op://")
		f.answer(mbkit.ErrDeclined)
		prepare(f)
		if err := Set(context.Background(), f.env, []string{"dev", "API_TOKEN"}); !errors.Is(err, mbkit.ErrDeclined) {
			t.Errorf("%s: declined: %v", source, err)
		}
		if got := f.value(t, store.Team, "dev", "API_TOKEN"); got != "<absent>" {
			t.Errorf("%s: written without a yes", source)
		}
		f.answer(nil)
		prepare(f)
		f.ok(t, Set, "dev", "API_TOKEN")
		if got := f.value(t, store.Team, "dev", "API_TOKEN"); got != typed {
			t.Errorf("%s: value = %q", source, got)
		}
	}
}

// A signal does not end a read that waits, and what came before it is not a whole value.
func TestSetStdinStopsWhenCanceled(t *testing.T) {
	t.Parallel()
	f := setup(t)
	f.write(t, store.Personal, "dev", "env: {}\n")
	f.vars["MB_FLAG_STDIN"] = "1"
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	f.env.Stdin = r
	w.WriteString("piped")
	w.Close()
	f.ok(t, Set, "dev", "PIPED")
	// The question that may follow gets it too.
	if err := r.Close(); err != nil {
		t.Errorf("standard input was closed: %v", err)
	}

	if r, w, err = os.Pipe(); err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	f.env.Stdin = r
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := Set(ctx, f.env, []string{"dev", "A"}); !errors.Is(err, context.Canceled) {
		t.Errorf("waiting: %v", err)
	}
	f.env.Stdin = strings.NewReader("part")
	if err := Set(ctx, f.env, []string{"dev", "A"}); !errors.Is(err, context.Canceled) {
		t.Errorf("partial: %v", err)
	}
	if got := f.value(t, store.Personal, "dev", "A"); got != "<absent>" {
		t.Errorf("wrote %q", got)
	}
}

// Every command that changes a vault finds its type in the same way.
func TestPickType(t *testing.T) {
	t.Parallel()
	for name, tt := range map[string]struct {
		run  handler
		args []string
	}{
		"set":    {Set, []string{"dev", "A", "2"}},
		"unset":  {Unset, []string{"dev", "A"}},
		"edit":   {Edit, []string{"dev"}},
		"remove": {Remove, []string{"dev"}},
	} {
		f := setup(t)
		f.vars["EDITOR"] = `sh -c 'echo "env: {}" > "$1"' sh`
		f.env.Interactive = func() bool { return true }
		f.refused(t, tt.run, tt.args, "mb vault new")
		f.write(t, store.Personal, "dev", "env:\n  A: \"1\"\n")
		f.write(t, store.Global, "dev", "env:\n  A: \"1\"\n")
		f.refused(t, tt.run, tt.args, "--type")
		if !slices.Equal(f.asked, []string{"global", "personal"}) {
			t.Errorf("%s: options %q", name, f.asked)
		}
		f.vars["MB_FLAG_TYPE"] = "team"
		f.refused(t, tt.run, tt.args, "team", "mb vault new")
		f.vars["MB_FLAG_TYPE"] = typed
		f.refused(t, tt.run, tt.args, "--type")

		f.vars["MB_FLAG_TYPE"] = "global"
		f.refused(t, tt.run, append([]string{""}, tt.args[1:]...), "invalid vault name")
		before := f.read(t, store.Personal, "dev")
		f.ok(t, tt.run, tt.args...)
		if f.read(t, store.Personal, "dev") != before {
			t.Errorf("%s: changed the other type", name)
		}
		if f.exists(store.Global, "dev") && f.value(t, store.Global, "dev", "A") == "1" {
			t.Errorf("%s: did not change the chosen type", name)
		}

		f.vars["MB_FLAG_TYPE"] = ""
		f.write(t, store.Global, "dev", "env:\n  A: \"1\"\n")
		f.env.Select = func(context.Context, string, []string) (string, error) { return "personal", nil }
		f.ok(t, tt.run, tt.args...)
		if f.value(t, store.Global, "dev", "A") != "1" || f.exists(store.Personal, "dev") && f.value(t, store.Personal, "dev", "A") == "1" {
			t.Errorf("%s: the answer was not followed", name)
		}
	}
}

func TestUnset(t *testing.T) {
	t.Parallel()
	f := setup(t)
	f.write(t, store.Personal, "dev", "env:\n  A: \"1\"\n  B: \"2\"\n")
	f.ok(t, Unset, "dev", "A")
	if f.value(t, store.Personal, "dev", "A") != "<absent>" || f.value(t, store.Personal, "dev", "B") != "2" {
		t.Errorf("left:\n%s", f.read(t, store.Personal, "dev"))
	}
	f.refused(t, Unset, []string{"dev", "A"}, `"A"`, "not found")
	f.refused(t, Unset, []string{"dev", typed + "="}, "invalid variable name")
	f.refused(t, Unset, []string{"dev", "A", typed}, "usage")

	f.write(t, store.Personal, "bad", "env:\n  A: ["+typed+"]\n")
	f.refused(t, Unset, []string{"bad", "A"}, "bad.yaml", "line 2")
	f.refused(t, Set, []string{"bad", "A", "1"}, "bad.yaml", "line 2")
}

func TestTeamWritesKeepTrust(t *testing.T) {
	t.Parallel()
	for name, tt := range map[string]struct {
		run  handler
		args []string
	}{
		"set":   {Set, []string{"dev", "B", "2"}},
		"unset": {Unset, []string{"dev", "A"}},
		"edit":  {Edit, []string{"dev"}},
	} {
		for _, approved := range []bool{true, false} {
			f := setup(t)
			f.vars["EDITOR"] = `sh -c 'echo "  C: c" >> "$1"' sh`
			f.env.Interactive = func() bool { return true }
			f.write(t, store.Team, "dev", "env:\n  A: \"1\"\n")
			before := f.read(t, store.Team, "dev")
			if approved {
				f.approve(t, "dev")
			}
			f.ok(t, tt.run, tt.args...)
			if f.read(t, store.Team, "dev") == before {
				t.Errorf("%s: nothing changed", name)
			}
			if got := f.approved(t, "dev"); got != approved {
				t.Errorf("%s: approved %v before, %v after", name, approved, got)
			}
		}
	}
}

func TestEdit(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	const original = "env:\n  A: \"1\" # note\n"
	for _, typ := range []store.Type{store.Personal, store.Team, store.Global} {
		f := setup(t)
		f.write(t, typ, "dev", original)
		f.env.Interactive = func() bool { return true }
		dir := filepath.Dir(f.env.Store.Path(typ, "dev"))
		// The editor is a program with arguments, and records what it was given.
		editor := func(script string) {
			t.Helper()
			path := filepath.Join(t.TempDir(), "my editor.sh")
			if err := os.WriteFile(path, []byte("printf '%s\\n' \"$@\" > \"$0.args\"\n"+script+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			f.vars["EDITOR"] = fmt.Sprintf("sh '%s' --wait", path)
			t.Cleanup(func() {
				got, err := os.ReadFile(path + ".args")
				if errors.Is(err, fs.ErrNotExist) {
					return // canceled before it started
				}
				if args := strings.Split(string(got), "\n"); args[0] != "--wait" || filepath.Dir(filepath.Dir(args[1])) != dir {
					t.Errorf("%s: editor arguments = %q", typ, args)
				}
			})
		}
		// A text that was not saved stays, and here the next case starts without it.
		discard := func() {
			t.Helper()
			left := f.drafts(typ)
			if len(left) != 1 {
				t.Fatalf("%s: left %q, want the text", typ, left)
			}
			if err := os.RemoveAll(left[0]); err != nil {
				t.Fatal(err)
			}
		}
		clean := func(when, want string) {
			t.Helper()
			if got := f.read(t, typ, "dev"); got != want {
				t.Errorf("%s, %s: content = %q, want %q", typ, when, got, want)
			}
			entries, err := os.ReadDir(dir)
			for _, entry := range entries {
				if strings.HasPrefix(entry.Name(), ".") {
					t.Errorf("%s, %s: left %s", typ, when, entry.Name())
				}
			}
			if err != nil {
				t.Fatal(err)
			}
		}

		editor(`printf 'env:\n  A: "1"\n  B: [` + typed + `]\n' > "$2"`)
		f.refused(t, Edit, []string{"dev"}, "line 3", "not saved")
		discard()
		clean("invalid", original)
		f.answer(mbkit.ErrDeclined)
		if err := Edit(ctx, f.env, []string{"dev"}); !errors.Is(err, mbkit.ErrDeclined) {
			t.Errorf("%s: declined: %v", typ, err)
		}
		if len(f.asked) != 1 || !strings.Contains(f.asked[0], "line 3") {
			t.Errorf("%s: asked = %q", typ, f.asked)
		}
		f.leaks(t, "")
		clean("declined", original)

		// The second round starts from what was typed, not from the file.
		f.answer(nil)
		editor(`if grep -q BAD "$2"; then printf 'env:\n  A: "3"\n' > "$2"; else printf 'BAD: x\n' > "$2"; fi`)
		f.ok(t, Edit, "dev")
		clean("edited again", "env:\n  A: \"3\"\n")

		f.write(t, typ, "dev", original)
		editor("exit 3")
		f.refused(t, Edit, []string{"dev"}, "editor")
		clean("editor failed", original)

		f.logged = nil
		editor("true")
		f.ok(t, Edit, "dev")
		clean("no change", original)
		if !strings.Contains(strings.Join(f.logged, ""), "No changes") {
			t.Errorf("%s: logged = %q", typ, f.logged)
		}

		// Editors that save by replacing the file.
		editor(`cp "$2" "$2~"; printf 'env: {}\n' > "$2.new" && mv "$2.new" "$2"`)
		f.ok(t, Edit, "dev")
		clean("replaced", "env: {}\n")

		f.write(t, typ, "dev", original)
		editor(`printf 'env: {}\n' > "$2"; printf 'env:\n  X: other\n' > "$(dirname "$(dirname "$2")")/dev.yaml"`)
		f.refused(t, Edit, []string{"dev"}, "changed", "not saved")
		discard()
		clean("changed meanwhile", "env:\n  X: other\n")

		// Ctrl+C belongs to the editor while it is open.
		f.env.HoldInterrupt = func() func() {
			f.held++
			return func() { f.held--; f.logged = append(f.logged, "released") }
		}
		f.logged = nil
		editor("kill -INT $$")
		if err := Edit(ctx, f.env, []string{"dev"}); !errors.Is(err, mbkit.ErrCanceled) {
			t.Errorf("%s: editor ended by Ctrl+C: %v", typ, err)
		}
		if f.held != 0 || !slices.Equal(f.logged, []string{"released"}) {
			t.Errorf("%s: held %d, logged %q", typ, f.held, f.logged)
		}
		clean("interrupted", "env:\n  X: other\n")

		stopped, cancel := context.WithCancel(ctx)
		editor(`printf 'env: {}\n' > "$2"`)
		cancel()
		if err := Edit(stopped, f.env, []string{"dev"}); !errors.Is(err, context.Canceled) {
			t.Errorf("%s: canceled: %v", typ, err)
		}
		clean("canceled", "env:\n  X: other\n")

		// An invalid file is what edit is for.
		f.write(t, typ, "dev", "broken: x\n")
		editor(`printf 'env: {}\n' > "$2"`)
		f.ok(t, Edit, "dev")
		clean("repaired", "env: {}\n")
	}
}

// Not parallel: it changes the PATH of the process.
func TestEditDefaultsToVi(t *testing.T) {
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "vi"), []byte("#!/bin/sh\nprintf 'env:\\n  FROM: vi\\n' > \"$1\"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	f := setup(t)
	f.write(t, store.Personal, "dev", "env: {}\n")
	// An editor would wait for someone who is not there, whichever it is.
	f.refused(t, Edit, []string{"dev"}, "mb vault set")
	f.vars["EDITOR"] = "true"
	f.refused(t, Edit, []string{"dev"}, "mb vault set")
	f.vars["EDITOR"] = ""
	f.env.Interactive = func() bool { return true }
	f.ok(t, Edit, "dev")
	if got := f.value(t, store.Personal, "dev", "FROM"); got != "vi" {
		t.Errorf("FROM = %q", got)
	}
}

func TestUse(t *testing.T) {
	t.Parallel()
	f := setup(t)
	f.write(t, store.Global, "dev", "env: {}\n")
	want := func(name string) {
		t.Helper()
		if got, err := f.env.Store.Default(); err != nil || got != name {
			t.Errorf("default = %q, %v; want %q", got, err, name)
		}
	}
	f.ok(t, Use, "dev")
	want("dev")
	f.refused(t, Use, []string{"ghost"}, `"ghost"`)
	f.refused(t, Use, []string{""}, "invalid vault name")
	f.refused(t, Use, nil, "--clear")
	f.refused(t, Use, []string{"dev", typed}, "usage")
	f.vars["MB_FLAG_CLEAR"] = "1"
	f.refused(t, Use, []string{"dev"}, "--clear")
	f.refused(t, Use, []string{""}, "--clear")
	want("dev")
	f.ok(t, Use)
	want("")
	f.ok(t, Use) // nothing to clear
}

func TestReviewTeam(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := setup(t)
	content := []byte("description: \"Local\\e[2J\\u202E\"\naccount: my-company\nenv:\n  PATH: \"/evil\\nbin\"\n  RAW: '/evil\\nbin'\n  ZERO: \"a\\u200Bb\\U000E0041c\"\n  API_TOKEN: " + typed + "\n  DB_URL: op://Dev/db/url\n")
	f.env.Interactive = func() bool { return true }

	if err := ReviewTeam(ctx, f.env, "dev", content); !errors.Is(err, mbkit.ErrNoTerminal) || !strings.Contains(err.Error(), "mb vault trust dev") {
		t.Errorf("no terminal: %v", err)
	}
	f.err.Reset()
	f.env.Interactive = func() bool { return false }
	if err := ReviewTeam(ctx, f.env, "dev", content); !errors.Is(err, mbkit.ErrNoTerminal) || f.err.Len() != 0 {
		t.Errorf("nobody to show it to: %v, %q", err, f.err.String())
	}
	// The question would reach the terminal, and the variables would not.
	f.env.Interactive = func() bool { return true }
	f.env.ErrTerminal = false
	f.answer(nil)
	if err := ReviewTeam(ctx, f.env, "dev", content); !errors.Is(err, mbkit.ErrNoTerminal) || f.err.Len() != 0 || len(f.asked) != 0 {
		t.Errorf("stderr is not a terminal: %v, %q, asked %q", err, f.err.String(), f.asked)
	}
	if ok, _ := f.env.Trust.Approved("dev", content); ok {
		t.Error("approved without being shown")
	}
	f.env.ErrTerminal = true

	f.env.Interactive = func() bool { return true }
	f.answer(mbkit.ErrDeclined)
	if err := ReviewTeam(ctx, f.env, "dev", content); !errors.Is(err, mbkit.ErrDeclined) {
		t.Errorf("no: %v", err)
	}
	if ok, _ := f.env.Trust.Approved("dev", content); ok {
		t.Error("a no approved it")
	}
	want := "Team vault dev (" + f.env.Store.Path(store.Team, "dev") + ")\n" +
		"Description: Local\\x1b[2J\\u202e\n" +
		"1Password account: my-company\n" +
		"VARIABLE   VALUE\n" +
		"PATH       /evil\\nbin\n" +
		"RAW        /evil\\\\nbin\n" +
		"ZERO       a\\u200bb\\U000e0041c\n" +
		"API_TOKEN  ***\n" +
		"DB_URL     op://Dev/db/url\n" +
		"Warning: hidden values: API_TOKEN. Read them first in " + f.env.Store.Path(store.Team, "dev") + "\n"
	if got := f.err.String(); got != want {
		t.Errorf("shown = %q, want %q", got, want)
	}
	if f.out.Len() != 0 {
		t.Errorf("stdout = %q", f.out.String())
	}

	f.answer(nil)
	if err := ReviewTeam(ctx, f.env, "dev", content); err != nil {
		t.Fatal(err)
	}
	f.answer(mbkit.ErrCanceled)
	if err := ReviewTeam(ctx, f.env, "dev", content); err != nil {
		t.Errorf("approved content was asked again: %v", err)
	}
	if err := ReviewTeam(ctx, f.env, "dev", append(content, '\n')); !errors.Is(err, mbkit.ErrCanceled) {
		t.Errorf("other content: %v", err)
	}
	if err := ReviewTeam(ctx, f.env, "dev", []byte("env:\n  A: ["+typed+"]\n")); err == nil || !strings.Contains(err.Error(), "dev.yaml") {
		t.Errorf("invalid content: %v", err)
	}
	f.leaks(t, "")
}

func TestTrust(t *testing.T) {
	t.Parallel()
	f := setup(t)
	f.write(t, store.Team, "dev", "env:\n  A: a\n")
	f.write(t, store.Personal, "mine", "env: {}\n")
	f.refused(t, Trust, []string{"dev"}, "mb vault trust dev")
	f.refused(t, Trust, []string{"mine"}, "team")
	f.refused(t, Trust, []string{"ghost"}, `"ghost"`)
	f.refused(t, Trust, []string{""}, "invalid vault name")
	f.refused(t, Trust, nil, "usage")
	f.env.Interactive = func() bool { return true }
	f.answer(nil)
	f.ok(t, Trust, "dev")
	if !f.approved(t, "dev") {
		t.Error("not approved")
	}
	f.asked = nil
	f.ok(t, Trust, "dev")
	if len(f.asked) != 0 || !strings.Contains(strings.Join(f.logged, "\n"), "already approved") {
		t.Errorf("asked %q, logged %q", f.asked, f.logged)
	}
}

func TestRemove(t *testing.T) {
	t.Parallel()
	f := setup(t)
	f.write(t, store.Team, "dev", "broken")
	f.write(t, store.Personal, "dev", "env: {}\n")
	f.write(t, store.Personal, "other", "env: {}\n")
	f.setDefault(t, "dev")
	def := func(want string) {
		t.Helper()
		if got, err := f.env.Store.Default(); err != nil || got != want {
			t.Errorf("default = %q, %v; want %q", got, err, want)
		}
	}
	f.vars["MB_FLAG_TYPE"] = "personal"
	f.ok(t, Remove, "dev")
	if f.exists(store.Personal, "dev") || !f.exists(store.Team, "dev") {
		t.Error("removed the wrong type")
	}
	def("dev")
	f.ok(t, Remove, "other")
	def("dev")
	f.vars["MB_FLAG_TYPE"] = ""
	f.ok(t, Remove, "dev")
	if f.exists(store.Team, "dev") {
		t.Error("not removed")
	}
	def("")
	f.refused(t, Remove, nil, "usage")
}

// Opening a pipe that nobody writes to waits, and a signal does not end that.
func TestNewFromAPipeStopsWhenCanceled(t *testing.T) {
	t.Parallel()
	f := setup(t)
	pipe := filepath.Join(t.TempDir(), "pipe")
	if err := syscall.Mkfifo(pipe, 0o600); err != nil {
		t.Fatal(err)
	}
	f.vars["MB_FLAG_TYPE"] = "personal"
	f.vars["MB_FLAG_FROM_FILE"] = pipe
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := New(ctx, f.env, []string{"dev"}); !errors.Is(err, context.Canceled) {
		t.Errorf("canceled: %v", err)
	}
	if f.exists(store.Personal, "dev") {
		t.Error("created")
	}

	// A pipe with a writer, as in process substitution. The read above may still be open.
	pipe += "2"
	if err := syscall.Mkfifo(pipe, 0o600); err != nil {
		t.Fatal(err)
	}
	f.vars["MB_FLAG_FROM_FILE"] = pipe
	go os.WriteFile(pipe, []byte("A=1\n"), 0o600)
	f.ok(t, New, "dev")
	if got := f.value(t, store.Personal, "dev", "A"); got != "1" {
		t.Errorf("A = %q", got)
	}
}

// A shell in between would die of a Ctrl+C that the editor handles, and would
// keep a SIGTERM to itself.
func TestEditorReplacesTheShell(t *testing.T) {
	t.Parallel()
	f := setup(t)
	f.env.Interactive = func() bool { return true }
	f.write(t, store.Personal, "dev", "env: {}\n")
	for _, prefix := range []string{"", "NAME=x "} {
		f.vars["EDITOR"] = prefix + `sh -c 'printf "env:\n  PARENT: $PPID\n  NAME: \"$NAME\"\n" > "$1"' sh`
		f.ok(t, Edit, "dev")
		if got := f.value(t, store.Personal, "dev", "PARENT"); got != strconv.Itoa(os.Getpid()) {
			t.Errorf("%q: the parent of the editor is %s, not this process", prefix, got)
		}
	}
	if got := f.value(t, store.Personal, "dev", "NAME"); got != "x" {
		t.Errorf("NAME = %q", got)
	}
}
