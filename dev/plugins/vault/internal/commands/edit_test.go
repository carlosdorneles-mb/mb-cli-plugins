package commands

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"vault/internal/mbkit"
	"vault/internal/store"
)

func modeOf(t *testing.T, path string) os.FileMode {
	t.Helper()
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info.Mode().Perm()
}

// drafts returns the folders that edit left next to the vault.
func (f *fixture) drafts(typ store.Type) []string {
	found, _ := filepath.Glob(filepath.Join(filepath.Dir(f.env.Store.Path(typ, "dev")), ".edit-*"))
	return found
}

// editor makes the script the editor; $1 is the file to edit.
func (f *fixture) editor(t *testing.T, script string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "editor.sh")
	if err := os.WriteFile(path, []byte(script+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	f.vars["EDITOR"] = "sh " + path
	f.env.Interactive = func() bool { return true }
}

var keptPath = regexp.MustCompile(`your text is kept in (\S+\.yaml)`)

// A text that could not be saved is still there, and the error says where.
func TestEditKeepsWhatItCannotSave(t *testing.T) {
	t.Parallel()
	const changed = `printf 'env:\n  A: "2"\n' > "$1"; `
	const text = "env:\n  A: \"2\"\n"
	for name, tt := range map[string]struct {
		script, text string
		answer       error
		cause        string
		is           error
	}{
		"changed meanwhile": {changed + `echo "env: {}" > "$(dirname "$(dirname "$1")")/dev.yaml"`, text, nil, "changed while", nil},
		"editor fails":      {changed + `exit 3`, text, nil, "exit status 3", nil},
		"editor canceled":   {changed + `kill -INT $$`, text, nil, "", mbkit.ErrCanceled},
		"too large":         {`head -c 1048577 /dev/zero > "$1"`, strings.Repeat("\x00", 1<<20+1), nil, "larger", nil},
		"nobody to ask":     {`echo BAD: x > "$1"`, "BAD: x\n", mbkit.ErrNoTerminal, "not saved", nil},
		"question canceled": {`echo BAD: x > "$1"`, "BAD: x\n", mbkit.ErrCanceled, "", mbkit.ErrCanceled},
		// Saved by replacing the file, with the mode of the umask.
		"replaced": {`printf 'env:\n  A: "2"\n' > "$1.new"; chmod 644 "$1.new"; mv "$1.new" "$1"; exit 3`, text, nil, "exit status 3", nil},
	} {
		for _, typ := range allTypes {
			f := setup(t)
			f.editor(t, tt.script)
			f.answer(tt.answer)
			f.write(t, typ, "dev", "env:\n  A: \"1\"\n")
			err := Edit(context.Background(), f.env, []string{"dev"})
			if err == nil || !strings.Contains(err.Error(), tt.cause) || tt.is != nil && !errors.Is(err, tt.is) {
				t.Errorf("%s, %s: %v", name, typ, err)
				continue
			}
			found := keptPath.FindStringSubmatch(err.Error())
			if found == nil {
				t.Errorf("%s, %s: the error does not say where the text is: %v", name, typ, err)
				continue
			}
			if got, err := os.ReadFile(found[1]); err != nil || string(got) != tt.text {
				t.Errorf("%s, %s: kept %d bytes, %v", name, typ, len(got), err)
			}
			if dir := filepath.Dir(found[1]); modeOf(t, found[1]) != 0o600 || modeOf(t, dir) != 0o700 || !slices.Equal(f.drafts(typ), []string{dir}) {
				t.Errorf("%s, %s: modes %o and %o, left %q", name, typ, modeOf(t, found[1]), modeOf(t, dir), f.drafts(typ))
			}
			ignore, _ := os.ReadFile(filepath.Join(filepath.Dir(found[1]), ".gitignore"))
			if typ == store.Team && string(ignore) != "*\n" {
				t.Errorf("%s: git sees the kept text", name)
			}
		}
	}
}

func TestEditStoppedKeepsTheText(t *testing.T) {
	t.Parallel()
	f := setup(t)
	f.write(t, store.Personal, "dev", "env: {}\n")
	ready := filepath.Join(t.TempDir(), "ready")
	f.editor(t, `echo "env: {A: b}" > "$1"; touch `+ready+`; exec sleep 30`)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		for _, err := os.Stat(ready); err != nil && ctx.Err() == nil; _, err = os.Stat(ready) {
			time.Sleep(5 * time.Millisecond)
		}
		cancel()
	}()
	err := Edit(ctx, f.env, []string{"dev"})
	if !errors.Is(err, context.Canceled) || keptPath.FindString(err.Error()) == "" {
		t.Errorf("stopped: %v", err)
	}
	if len(f.drafts(store.Personal)) != 1 || f.read(t, store.Personal, "dev") != "env: {}\n" {
		t.Errorf("left %q, vault %q", f.drafts(store.Personal), f.read(t, store.Personal, "dev"))
	}
}

func TestEditAsksForTheNewSecrets(t *testing.T) {
	t.Parallel()
	const original = "env:\n  OLD_TOKEN: old\n  API_TOKEN: old\n  A: \"1\"\n"
	edited := "env:\n  OLD_TOKEN: old\n  API_TOKEN: " + typed + "\n  DB_URL: " + url + "\n  REF_TOKEN: op://a/b/c\n  A: \"2\"\n"
	for _, typ := range allTypes {
		start := func(before, after string) *fixture {
			f := setup(t)
			f.write(t, typ, "dev", before)
			path := filepath.Join(t.TempDir(), "text")
			if err := os.WriteFile(path, []byte(after), 0o600); err != nil {
				t.Fatal(err)
			}
			f.editor(t, "cat "+path+` > "$1"`)
			return f
		}
		if typ != store.Team {
			f := start(original, edited)
			f.answer(mbkit.ErrCanceled)
			f.ok(t, Edit, "dev")
			// What was already plain text stays: only mb vault encrypt changes it.
			got := f.read(t, typ, "dev")
			if len(f.asked) != 0 || strings.Contains(got, typed) || !strings.Contains(got, "OLD_TOKEN: old") {
				t.Errorf("%s: asked %q, saved %q", typ, f.asked, got)
			}
			if f.value(t, typ, "dev", "API_TOKEN") != typed || f.value(t, typ, "dev", "DB_URL") != url || f.value(t, typ, "dev", "A") != "2" {
				t.Errorf("%s: does not read back: %q", typ, got)
			}
			continue
		}

		f := start(original, edited)
		f.answer(mbkit.ErrDeclined)
		if err := Edit(context.Background(), f.env, []string{"dev"}); !errors.Is(err, mbkit.ErrDeclined) {
			t.Errorf("no: %v", err)
		}
		if f.read(t, typ, "dev") != original || len(f.drafts(typ)) != 0 {
			t.Errorf("a no saved or kept something: %q, %q", f.read(t, typ, "dev"), f.drafts(typ))
		}
		if len(f.asked) != 1 || !strings.Contains(f.asked[0], "secret in API_TOKEN, DB_URL.") {
			t.Errorf("asked = %q", f.asked)
		}
		f.leaks(t, "")

		f.write(t, typ, "dev", original)
		f.answer(nil)
		f.ok(t, Edit, "dev")
		if f.read(t, typ, "dev") != edited {
			t.Errorf("a yes saved %q", f.read(t, typ, "dev"))
		}

		// Nothing new to say yes to.
		f = start(edited, strings.Replace(edited, `"2"`, `"3"`, 1))
		f.answer(mbkit.ErrDeclined)
		f.ok(t, Edit, "dev")

		// Nothing is known of a file that cannot be read, so every secret is new.
		f = start("broken: x\n", original)
		f.answer(nil)
		f.ok(t, Edit, "dev")
		if len(f.asked) != 1 || !strings.Contains(f.asked[0], "OLD_TOKEN, API_TOKEN") {
			t.Errorf("repaired: asked = %q", f.asked)
		}
	}
}

func TestEditorIsNoShellLine(t *testing.T) {
	t.Parallel()
	opened := filepath.Join(t.TempDir(), "opened")
	for _, editor := range []string{
		"touch %s #x", "touch %s && true", "touch %s; true", "touch %s & true", "touch %s | cat", "touch %s < /dev/null", "touch %s > /dev/null",
		"(touch %s)", "touch %s `true`", "touch %s $(true)", "touch %s\ntrue", `touch %s "$(true)"`, "touch %s \"`true`\"",
		`touch %s "a" && true`, `touch %s \" && true`, `touch %s '\' && true`,
		// bash reads this one in its own way, and so could hide an operator.
		`touch %s $'\'' && true '`,
		// Open quotes would take the path of the file in.
		`touch %s 'a`, `touch %s "a`, `touch %s \`,
	} {
		f := setup(t)
		f.env.Interactive = func() bool { return true }
		f.write(t, store.Personal, "dev", "env: {}\n")
		f.vars["EDITOR"] = strings.Replace(editor, "%s", opened, 1)
		f.refused(t, Edit, []string{"dev"}, "EDITOR", "arguments")
		if err := Edit(context.Background(), f.env, []string{"dev"}); err == nil || strings.Contains(err.Error(), "touch") {
			t.Errorf("%q: %v", editor, err)
		}
		if _, err := os.Stat(opened); err == nil {
			t.Errorf("%q was run", editor)
			os.Remove(opened)
		}
	}

	dir := filepath.Join(t.TempDir(), "my (editor) & co")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(dir, "e.sh")
	if err := os.WriteFile(script, []byte(`for last; do :; done; printf 'env:\n  ARGS: "%s %s"\n' "$#" "$NAME" > "$last"`), 0o600); err != nil {
		t.Fatal(err)
	}
	for editor, want := range map[string]string{
		"sh '" + script + "' --wait": "2 ",
		`sh "` + script + `"`:        "1 ",
		"sh " + regexp.MustCompile(`[ ()&]`).ReplaceAllString(script, `\$0`): "1 ",
		"NAME=value sh '" + script + "' 'a;b' \"c|d\"":                       "3 value",
	} {
		f := setup(t)
		f.env.Interactive = func() bool { return true }
		f.write(t, store.Personal, "dev", "env: {}\n")
		f.vars["EDITOR"] = editor
		f.ok(t, Edit, "dev")
		if got := f.value(t, store.Personal, "dev", "ARGS"); got != want {
			t.Errorf("%q: ARGS = %q, want %q", editor, got, want)
		}
	}
}
