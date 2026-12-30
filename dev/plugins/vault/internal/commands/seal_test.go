package commands

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"vault/internal/mbkit"
	"vault/internal/store"
	"vault/internal/vault"
)

// secret makes Set ask for a value that must not end as plain text.
func (f *fixture) secret() {
	f.env.Password = func(context.Context, string) (string, error) { return typed, nil }
}

func TestSetWithoutAVaultOfTheSystem(t *testing.T) {
	t.Parallel()
	f := setup(t)
	f.write(t, store.Personal, "dev", "env: {}\n")
	f.secret()
	f.keychain.err = errors.New("no keychain here")
	f.refused(t, Set, []string{"dev", "API_TOKEN"}, "API_TOKEN", "not saved", "no keychain here", "op://")
	f.answer(mbkit.ErrDeclined)
	if err := Set(context.Background(), f.env, []string{"dev", "API_TOKEN"}); !errors.Is(err, mbkit.ErrDeclined) {
		t.Errorf("declined: %v", err)
	}
	if got := f.read(t, store.Personal, "dev"); got != "env: {}\n" {
		t.Errorf("saved %q", got)
	}
	f.answer(nil)
	f.ok(t, Set, "dev", "API_TOKEN")
	if !strings.Contains(f.read(t, store.Personal, "dev"), "API_TOKEN: "+typed) {
		t.Error("a yes did not save it")
	}
	f.ok(t, Set, "dev", "PORT", "3000") // does not need the key

	// Closing the window of the system is leaving, not a reason to ask for plain text.
	f.asked, f.keychain.err = nil, mbkit.ErrCanceled
	if err := Set(context.Background(), f.env, []string{"dev", "API_TOKEN"}); !errors.Is(err, mbkit.ErrCanceled) || len(f.asked) != 0 {
		t.Errorf("canceled: %v, asked %q", err, f.asked)
	}
}

func TestLostKey(t *testing.T) {
	t.Parallel()
	f := setup(t)
	f.write(t, store.Personal, "dev", "env: {}\n")
	f.secret()
	f.ok(t, Set, "dev", "OLD_TOKEN")
	before := f.read(t, store.Personal, "dev")
	f.keychain.value = ""
	f.refused(t, Set, []string{"dev", "NEW_TOKEN"}, "terminal", "create a new one")
	f.answer(mbkit.ErrDeclined)
	if err := Set(context.Background(), f.env, []string{"dev", "NEW_TOKEN"}); !errors.Is(err, mbkit.ErrDeclined) {
		t.Errorf("declined: %v", err)
	}
	if f.keychain.value != "" || f.read(t, store.Personal, "dev") != before {
		t.Error("a no changed something")
	}
	f.answer(nil)
	f.ok(t, Set, "dev", "NEW_TOKEN")
	if f.value(t, store.Personal, "dev", "NEW_TOKEN") != typed {
		t.Error("the new secret does not read back")
	}
	_, merged, err := variables(context.Background(), f.env, []string{"dev"}, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Unseal(context.Background(), f.env, "dev", merged); err == nil || !strings.Contains(err.Error(), "mb vault set dev OLD_TOKEN --type personal") {
		t.Errorf("old secret: %v", err)
	}
}

func TestUnseal(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := setup(t)
	f.write(t, store.Global, "dev", "env: {}\n")
	f.secret()
	f.ok(t, Set, "dev", "API_TOKEN")
	file, _ := vault.Parse([]byte(f.read(t, store.Global, "dev")))
	sealed := file.Vars[0].Value

	vars := []store.Resolved{{Name: "API_TOKEN", Value: sealed, From: store.Global}, {Name: "PORT", Value: "1", From: store.Team}, {Name: "TYPED", Value: sealed}}
	got, err := Unseal(ctx, f.env, "dev", vars)
	if err != nil || got[0].Value != typed || got[1].Value != "1" || got[2].Value != sealed || vars[0].Value != sealed {
		t.Errorf("unsealed = %v, %v", got, err)
	}
	for part, v := range map[string]store.Resolved{
		"team vault":   {Name: "API_TOKEN", Value: sealed, From: store.Team},
		"copied":       {Name: "OTHER", Value: sealed, From: store.Global},
		"mb vault set": {Name: "API_TOKEN", Value: vault.SealedPrefix + "x", From: store.Global},
	} {
		if _, err := Unseal(ctx, f.env, "dev", []store.Resolved{v}); err == nil || !strings.Contains(err.Error(), part) || !strings.Contains(err.Error(), v.Name) {
			t.Errorf("%s: %v", part, err)
		}
	}
	// A vault with nothing encrypted never opens the one of the system.
	f.keychain.err = errors.New("locked")
	if _, err := Unseal(ctx, f.env, "dev", vars[1:]); err != nil {
		t.Errorf("without secrets: %v", err)
	}
	if _, err := Unseal(ctx, f.env, "dev", vars); err == nil || strings.Contains(err.Error(), "mb vault set") {
		t.Errorf("locked: %v", err)
	}
}

func TestSealedIsMasked(t *testing.T) {
	t.Parallel()
	f := setup(t)
	f.write(t, store.Personal, "dev", "env:\n  PLAIN_NAME: "+vault.SealedPrefix+"abc:def\n")
	f.keychain.err = errors.New("must not be read")
	f.ok(t, Show, "dev")
	if out := f.out.String(); strings.Contains(out, "abc:def") || !strings.Contains(out, "***") {
		t.Errorf("show = %q", out)
	}
}

func TestEditEncryptedValues(t *testing.T) {
	t.Parallel()
	f := setup(t)
	f.write(t, store.Personal, "dev", "env: {}\n")
	f.secret()
	f.ok(t, Set, "dev", "API_TOKEN")
	before := f.read(t, store.Personal, "dev")
	edit := func(script string) {
		t.Helper()
		f.editor(t, script)
	}
	f.editor(t, `printf '  PORT: "1"\n' >> "$1"`)
	f.ok(t, Edit, "dev")
	if f.value(t, store.Personal, "dev", "API_TOKEN") != typed {
		t.Error("an edit of another variable changed the secret")
	}
	before = f.read(t, store.Personal, "dev")
	edit(`sed 's/API_TOKEN/MOVED_TOKEN/' "$1" > "$1.n" && mv "$1.n" "$1"`)
	f.refused(t, Edit, []string{"dev"}, "MOVED_TOKEN", "type the secret itself", "your text is kept in")
	if f.read(t, store.Personal, "dev") != before {
		t.Error("saved a value that does not open")
	}

	f = setup(t)
	f.write(t, store.Team, "dev", "env: {}\n")
	f.answer(nil)
	f.editor(t, `printf 'env:\n  A_TOKEN: `+vault.SealedPrefix+`x:y\n' > "$1"`)
	f.refused(t, Edit, []string{"dev"}, "team vault")
}

func TestEncrypt(t *testing.T) {
	t.Parallel()
	const before = "# mine\nenv:\n  PORT: \"1\" # note\n  API_TOKEN: " + typed + "\n  REF_TOKEN: op://a/b/c\n"
	for _, typ := range []store.Type{store.Personal, store.Global} {
		f := setup(t)
		f.write(t, typ, "dev", before)
		f.keychain.err = errors.New("locked")
		f.refused(t, Encrypt, []string{"dev"}, "locked")
		if f.read(t, typ, "dev") != before {
			t.Error("a failure changed the vault")
		}
		f.keychain.err = nil
		f.ok(t, Encrypt, "dev")
		got := f.read(t, typ, "dev")
		if strings.Contains(got, typed) || !strings.Contains(got, "# note") || !strings.Contains(got, "REF_TOKEN: op://a/b/c") {
			t.Errorf("encrypted:\n%s", got)
		}
		if f.value(t, typ, "dev", "API_TOKEN") != typed {
			t.Error("does not read back")
		}
		f.logged = nil
		f.ok(t, Encrypt, "dev")
		if f.read(t, typ, "dev") != got || !slices.Equal(f.logged, []string{"info No plain text secret in vault dev"}) {
			t.Errorf("twice: logged %q", f.logged)
		}
		// Nothing of the secret stays in the folder of the plugin.
		err := filepath.WalkDir(f.env.Keys.Dir, func(path string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			data, err := os.ReadFile(path)
			if strings.Contains(string(data), typed) || strings.Contains(string(data), f.keychain.value) {
				t.Errorf("%s has the secret or the key", path)
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	f := setup(t)
	f.write(t, store.Team, "dev", before)
	f.refused(t, Encrypt, []string{"dev"}, "op://")
	f.refused(t, Encrypt, nil, "usage")
}
