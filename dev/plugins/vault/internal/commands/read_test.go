package commands

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"vault/internal/mbkit"
	"vault/internal/project"
	"vault/internal/seal"
	"vault/internal/store"
	"vault/internal/trust"
)

type fixture struct {
	env      Env
	out, err *strings.Builder
	vars     map[string]string
	asked    []string // options of each question
	logged   []string // level, message and attributes of each line
	held     int
	keychain fakeKeychain
}

// fakeKeychain stands for the vault of the system.
type fakeKeychain struct {
	mu    sync.Mutex
	value string
	err   error
}

func (k *fakeKeychain) get(context.Context) (string, bool, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.value, k.value != "" && k.err == nil, k.err
}

func (k *fakeKeychain) set(_ context.Context, value string) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.err == nil {
		k.value = value
	}
	return k.err
}

// Without a terminal, unless a test replaces Select.
func setup(t *testing.T) *fixture {
	t.Helper()
	data := filepath.Join(t.TempDir(), "data")
	s := store.New(data, project.Project{Root: t.TempDir(), ID: "app-1"})
	f := &fixture{out: &strings.Builder{}, err: &strings.Builder{}, vars: map[string]string{}}
	f.env = Env{
		Store: s, Trust: trust.New(s.ProjectDir()), Keys: seal.Keys{Dir: data, Get: f.keychain.get, Set: f.keychain.set}, Out: f.out, Err: f.err,
		Getenv: func(k string) string { return f.vars[k] },
		Select: func(_ context.Context, _ string, options []string) (string, error) {
			f.asked = options
			return "", mbkit.ErrNoTerminal
		},
		Confirm:     func(context.Context, string) error { return mbkit.ErrNoTerminal },
		Input:       func(context.Context, string, string) (string, error) { return "", mbkit.ErrNoTerminal },
		Password:    func(context.Context, string) (string, error) { return "", mbkit.ErrNoTerminal },
		Interactive: func() bool { return false },
		ErrTerminal: true,
		HoldInterrupt: func() func() {
			f.held++
			return func() { f.held-- }
		},
		Stdin: strings.NewReader(""),
		Log: func(level, msg string, attrs ...string) {
			f.logged = append(f.logged, strings.Join(append([]string{level, msg}, attrs...), " "))
		},
	}
	return f
}

func (f *fixture) write(t *testing.T, typ store.Type, name, content string) {
	t.Helper()
	if err := f.env.Store.Write(typ, name, []byte(content)); err != nil {
		t.Fatal(err)
	}
}

func (f *fixture) setDefault(t *testing.T, name string) {
	t.Helper()
	if err := f.env.Store.SetDefault(name); err != nil {
		t.Fatal(err)
	}
}

func TestChoose(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := setup(t)
	choose := func(asked, want string) {
		t.Helper()
		if got, err := Choose(ctx, f.env, asked); err != nil || got != want {
			t.Errorf("Choose(%q) = %q, %v; want %q", asked, got, err, want)
		}
	}
	fail := func(asked, part string) error {
		t.Helper()
		got, err := Choose(ctx, f.env, asked)
		if err == nil || got != "" || !strings.Contains(err.Error(), part) {
			t.Errorf("Choose(%q) = %q, %v; want an error with %q", asked, got, err, part)
		}
		return err
	}

	if err := fail("", "mb vault new"); !errors.Is(err, ErrNoVault) {
		t.Errorf("no vault: %v", err)
	}
	fail("ghost", `"ghost"`)

	// The only one, counted once across types.
	f.write(t, store.Team, "dev", "env: {}\n")
	f.write(t, store.Personal, "dev", "env: {}\n")
	choose("", "dev")

	f.write(t, store.Global, "prod", "env: {}\n")
	err := fail("", "dev, prod")
	if !errors.Is(err, ErrManyVaults) || !strings.Contains(err.Error(), "--vault") {
		t.Errorf("many without a terminal: %v", err)
	}
	if !slices.Equal(f.asked, []string{"dev", "prod"}) {
		t.Errorf("options = %q", f.asked)
	}

	f.setDefault(t, "prod")
	choose("", "prod")
	choose("dev", "dev") // asked wins over the default
	fail("ghost", `"ghost"`)
	// What is not a name may be a value typed out of place.
	if err := fail("S3cr3t!", "invalid vault name"); strings.Contains(err.Error(), "S3cr3t") {
		t.Errorf("error repeats what was typed: %v", err)
	}

	f.setDefault(t, "gone")
	fail("", `"gone"`)

	f.setDefault(t, "")
	f.env.Select = func(context.Context, string, []string) (string, error) { return "prod", nil }
	choose("", "prod")
	f.env.Select = func(context.Context, string, []string) (string, error) { return "", mbkit.ErrCanceled }
	if _, err := Choose(ctx, f.env, ""); !errors.Is(err, mbkit.ErrCanceled) {
		t.Errorf("canceled question: %v", err)
	}
}

func TestList(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := setup(t)
	check := func(json bool, want string) {
		t.Helper()
		f.out.Reset()
		f.vars["MB_OUTPUT"] = ""
		if json {
			f.vars["MB_OUTPUT"] = "json"
		}
		if err := List(ctx, f.env, nil); err != nil {
			t.Fatal(err)
		}
		if f.out.String() != want {
			t.Errorf("list (json %v) = %q, want %q", json, f.out.String(), want)
		}
	}
	check(true, "[]\n")
	check(false, "No vaults. Create one with: mb vault new\n")

	f.write(t, store.Team, "dev", "env: {}\n")
	f.write(t, store.Personal, "dev", "env: {}\n")
	f.write(t, store.Global, "aws", "env: {}\n")
	f.setDefault(t, "dev")
	check(false, "NAME  TYPE           DEFAULT\n"+
		"aws   global         -\n"+
		"dev   team,personal  yes\n")
	check(true, `[{"name":"aws","types":["global"],"default":false},{"name":"dev","types":["team","personal"],"default":true}]`+"\n")

	if err := List(ctx, f.env, []string{"S3cr3t"}); err == nil || strings.Contains(err.Error(), "S3cr3t") {
		t.Errorf("list with an argument: %v", err)
	}
}

// A file that the person takes for a vault and the plugin does not.
func TestListWarnsAboutWrongNames(t *testing.T) {
	t.Parallel()
	f := setup(t)
	f.write(t, store.Team, "dev", "env: {}\n")
	dir := filepath.Dir(f.env.Store.Path(store.Team, "dev"))
	f.ok(t, List)
	if len(f.logged) != 0 {
		t.Errorf("logged = %q", f.logged)
	}
	for _, name := range []string{"dev.yml", "Dev.yaml", "my_vault.yaml", "X.YAML", "a\nb.yaml", ".hidden.yml", ".yaml", "README.md"} {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, "folder.yml"), 0o700); err != nil {
		t.Fatal(err)
	}
	want := "files Dev.yaml, X.YAML, ab.yaml, dev.yml, my_vault.yaml"
	for _, output := range []string{"", "json"} {
		f.logged = nil
		f.out.Reset()
		f.vars["MB_OUTPUT"] = output
		f.ok(t, List)
		if len(f.logged) != 1 || !strings.HasPrefix(f.logged[0], "warn ") || !strings.HasSuffix(f.logged[0], want) || !strings.Contains(f.logged[0], "<name>.yaml") {
			t.Errorf("logged = %q, want %q", f.logged, want)
		}
		if out := f.out.String(); strings.Contains(out, "yml") || strings.Contains(out, "my_vault") {
			t.Errorf("stdout = %q", out)
		}
	}

	f.logged = nil
	f.vars["MB_COMPLETE"] = "vault"
	Complete(f.env)
	if len(f.logged) != 0 {
		t.Errorf("the TAB logged %q", f.logged)
	}
}

// An AI client may call it: what it prints leaves the machine.
func TestNamesHasNoValue(t *testing.T) {
	t.Parallel()
	f := setup(t)
	f.write(t, store.Global, "dev", "env:\n  A: zzplain\n  API_TOKEN: zzsecret\n")
	f.write(t, store.Team, "dev", "env:\n  A: zzteam\n  DB_URL: op://zzvault/db/url\n")
	for output, want := range map[string]string{
		"":     "VARIABLE   FROM\nA          team\nAPI_TOKEN  global\nDB_URL     team\n",
		"json": `{"name":"dev","variables":[{"name":"A","from":"team"},{"name":"API_TOKEN","from":"global"},{"name":"DB_URL","from":"team"}]}` + "\n",
	} {
		f.out.Reset()
		f.vars["MB_OUTPUT"] = output
		if err := Names(context.Background(), f.env, []string{"dev"}); err != nil {
			t.Fatal(err)
		}
		if got := f.out.String(); got != want {
			t.Errorf("names (%q) = %q, want %q", output, got, want)
		}
	}
}

func TestShow(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := setup(t)
	f.write(t, store.Global, "dev", "env:\n  A: global\n  API_TOKEN: zzsecret\n")
	f.write(t, store.Team, "dev", "env:\n  A: team\n  DB_URL: op://Dev/db/url\n")
	f.write(t, store.Personal, "dev", "env:\n  EMPTY: \"\"\n")
	show := func(json bool, args ...string) string {
		t.Helper()
		f.out.Reset()
		f.vars["MB_OUTPUT"] = ""
		if json {
			f.vars["MB_OUTPUT"] = "json"
		}
		if err := Show(ctx, f.env, args); err != nil {
			t.Fatal(err)
		}
		return f.out.String()
	}

	want := "VARIABLE   VALUE            FROM\n" +
		"A          team             team\n" +
		"API_TOKEN  ***              global\n" +
		"DB_URL     op://Dev/db/url  team\n" +
		"EMPTY                       personal\n"
	if got := show(false, "dev"); got != want {
		t.Errorf("show = %q, want %q", got, want)
	}
	want = `{"name":"dev","variables":[` +
		`{"name":"A","value":"team","from":"team","secret":false},` +
		`{"name":"API_TOKEN","value":"***","from":"global","secret":true},` +
		`{"name":"DB_URL","value":"op://Dev/db/url","from":"team","secret":false},` +
		`{"name":"EMPTY","value":"","from":"personal","secret":false}]}` + "\n"
	if got := show(true); got != want {
		t.Errorf("show --json = %s, want %s", got, want)
	}

	f.logged = nil
	show(true)
	show(false, "dev")
	if want := []string{"info Vault dev"}; !slices.Equal(f.logged, want) {
		t.Errorf("logged = %q, want %q", f.logged, want)
	}
	if err := Show(ctx, f.env, []string{""}); err == nil || !strings.Contains(err.Error(), "invalid vault name") {
		t.Errorf("show with an empty name: %v", err)
	}

	f.write(t, store.Personal, "dev", "env:\n  A: \"a\\u202Eb\\u2066c\\u200Fd\\u061Ce\"\n")
	if got := show(false, "dev"); !strings.Contains(got, "abcde") {
		t.Errorf("show with bidirectional controls = %q", got)
	}
	if got := show(true, "dev"); !strings.Contains(got, `"a\u202eb\u2066c\u200fd\u061ce"`) {
		t.Errorf("show --json with bidirectional controls = %q", got)
	}

	// Zero-width space, soft hyphen, byte order mark and a tag, which takes two units in JSON.
	f.write(t, store.Personal, "dev", "env:\n  A: \"a\\u200Bb\\u00ADc\\uFEFFd\\U000E0041e\"\n")
	if got := show(false, "dev"); !strings.Contains(got, "abcde") {
		t.Errorf("show with invisible characters = %q", got)
	}
	if got := show(true, "dev"); !strings.Contains(got, `"a\u200bb\u00adc\ufeffd\udb40\udc41e"`) {
		t.Errorf("show --json with invisible characters = %q", got)
	}

	// Newline, tab, escape, DEL and a C1 control.
	f.write(t, store.Personal, "dev", "env:\n  A: \"a\\nb\\tc\\e[31md\\x7Fe\\x9Bf\"\n")
	if got := show(false); !strings.Contains(got, "abc[31mdef") {
		t.Errorf("show with controls = %q", got)
	}
	got := show(true)
	if !strings.Contains(got, `"a\nb\tc\u001b[31md\u007fe\u009bf"`) {
		t.Errorf("show --json with controls = %q", got)
	}

	f.write(t, store.Team, "empty", "description: nothing yet\n")
	if got := show(true, "empty"); got != `{"name":"empty","variables":[]}`+"\n" {
		t.Errorf("empty vault = %q", got)
	}

	f.write(t, store.Team, "bad", "env:\n  API_TOKEN: [zzsecret]\n")
	err := Show(ctx, f.env, []string{"bad"})
	if err == nil || !strings.Contains(err.Error(), "bad.yaml") || strings.Contains(err.Error(), "zzsecret") {
		t.Errorf("show of an invalid file: %v", err)
	}
	if err := Show(ctx, f.env, []string{"dev", "S3cr3t"}); err == nil || strings.Contains(err.Error(), "S3cr3t") {
		t.Errorf("show with two arguments: %v", err)
	}
}

func TestComplete(t *testing.T) {
	t.Parallel()
	f := setup(t)
	f.vars["MB_COMPLETE"] = "vault"
	f.write(t, store.Team, "dev", "env: {}\n")
	f.write(t, store.Personal, "dev", "env: {}\n")
	f.write(t, store.Global, "aws", "env: {}\n")
	Complete(f.env)
	if got := f.out.String(); got != "aws\ndev\n" {
		t.Errorf("complete = %q", got)
	}

	f.out.Reset()
	f.vars["MB_COMPLETE"] = "variable"
	Complete(f.env)
	if f.out.Len() != 0 {
		t.Errorf("complete of another target = %q", f.out.String())
	}

	// A folder that cannot be read: nothing, not even what was found before.
	f.vars["MB_COMPLETE"] = "vault"
	f.env.Store = store.New("/dev/null/data", project.Project{Root: t.TempDir(), ID: "app-1"})
	Complete(f.env)
	if f.out.Len() != 0 || f.err.Len() != 0 {
		t.Errorf("complete on error = %q, %q", f.out.String(), f.err.String())
	}
}
