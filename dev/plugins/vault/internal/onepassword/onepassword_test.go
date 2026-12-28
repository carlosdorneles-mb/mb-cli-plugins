package onepassword

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"vault/internal/store"
)

// tools has the programs the fake op needs and never the op of this machine.
var tools string

// The test binary is also the plugin that op runs.
func TestMain(m *testing.M) {
	if len(os.Args) == 2 && os.Args[1] == RefsCommand {
		if err := PrintRefs(os.Environ(), os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	var err error
	if tools, err = os.MkdirTemp("", "vault-op-"); err != nil {
		panic(err)
	}
	for _, name := range []string{"sh", "env", "sed", "cat", "tr", "head"} {
		path, err := exec.LookPath(name)
		if err == nil {
			err = os.Symlink(path, filepath.Join(tools, name))
		}
		if err != nil {
			panic(err)
		}
	}
	code := m.Run()
	os.RemoveAll(tools)
	os.Exit(code)
}

// fakeOp is a folder with the fake op in it.
type fakeOp struct{ dir string }

func newOp(t *testing.T) fakeOp {
	t.Helper()
	op := fakeOp{t.TempDir()}
	// Copied by another process: a program this one has open for writing while
	// another test forks fails to run with "text file busy".
	script := `cp testdata/fake-op.sh "$1/op" && chmod 700 "$1/op" && mkdir "$1/values"`
	if out, err := exec.Command("sh", "-c", script, "sh", op.dir).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	return op
}

func (o fakeOp) has(t *testing.T, ref, value string) {
	t.Helper()
	var format strings.Builder
	for _, b := range []byte(value) {
		fmt.Fprintf(&format, `\%03o`, b)
	}
	name := strings.ReplaceAll(strings.TrimPrefix(ref, "op://"), "/", "-")
	if err := os.WriteFile(filepath.Join(o.dir, "values", name), []byte(format.String()), 0o600); err != nil {
		t.Fatal(err)
	}
}

func (o fakeOp) read(name string) string {
	data, _ := os.ReadFile(filepath.Join(o.dir, name))
	return string(data)
}

func (o fakeOp) base(more ...string) []string {
	return append([]string{"PATH=" + o.dir + ":" + tools, "HOME=" + o.dir}, more...)
}

func self(t *testing.T) string {
	t.Helper()
	path, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return path
}

func ref(name, value, account string) store.Resolved {
	return store.Resolved{Name: name, Value: value, Account: account, From: store.Team}
}

func TestResolve(t *testing.T) {
	t.Parallel()
	const a, b, c = "op://Dev/a/x", "op://Dev/b/x", "op://My Vault/c/x"
	odd := "line 1\n\"two\" 'three' $HOME \\ \xff\n\n"
	run := "run --no-masking "
	tests := []struct {
		name  string
		vars  []store.Resolved
		calls []string
	}{
		{"nothing to read", []store.Resolved{ref("L", "1", "acme")}, nil},
		{"no account", []store.Resolved{ref("A", a, ""), ref("L", "1", "acme")}, []string{run + "-- "}},
		{"one account", []store.Resolved{ref("A", a, "acme"), ref("B", b, "acme"), ref("C", c, "acme")}, []string{run + "--account acme -- "}},
		{"two accounts", []store.Resolved{ref("A", a, "acme"), ref("B", b, "other"), ref("C", c, "acme")},
			[]string{run + "--account acme -- ", run + "--account other -- "}},
		{"account and none", []store.Resolved{ref("A", a, "acme"), ref("B", b, "")}, []string{run + "--account acme -- ", run + "-- "}},
		{"one reference twice", []store.Resolved{ref("A", a, ""), ref("B", a, "")}, []string{run + "-- "}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			op := newOp(t)
			values := map[string]string{a: odd, b: "", c: "third"}
			for reference, value := range values {
				op.has(t, reference, value)
			}
			want := slices.Clone(tt.vars)
			for i, v := range want {
				if value, ok := values[v.Value]; ok {
					want[i].Value = value
				}
			}
			before := slices.Clone(tt.vars)
			got, err := Resolve(context.Background(), self(t), op.base(), tt.vars)
			if err != nil || !slices.Equal(got, want) {
				t.Errorf("got %+v, %v; want %+v", got, err, want)
			}
			if !slices.Equal(tt.vars, before) {
				t.Error("the variables given were changed")
			}
			var calls string
			for _, call := range tt.calls {
				calls += call + self(t) + " " + RefsCommand + "\n"
			}
			if got := op.read("calls"); got != calls {
				t.Errorf("calls = %q, want %q", got, calls)
			}
		})
	}
}

func TestResolveFails(t *testing.T) {
	t.Parallel()
	const secret = "zz" + "value"
	const reference = "op://Dev/" + "zz" + "item/x"
	// The index of each variable in the list.
	const first, second = `{"i":0,"v":"enp2YWx1ZQ=="}`, `{"i":2,"v":"enp2YWx1ZQ=="}`
	answer := func(items ...string) []string {
		return []string{"FAKE_OP=answer", "FAKE_OP_ANSWER=[" + strings.Join(items, ",") + "]"}
	}
	tests := []struct {
		name string
		env  []string
		want []string
	}{
		{"op fails", []string{"FAKE_OP=fail"}, []string{"exit status 1", "cannot read A, B from"}},
		{"op fails after the answer", []string{"FAKE_OP=late"}, []string{"exit status 3", "cannot read A, B from"}},
		{"a value is missing", []string{"FAKE_OP=partial"}, []string{"cannot read A from"}},
		{"not resolved", []string{"FAKE_OP=raw"}, []string{"cannot read A, B from"}},
		{"too long", []string{"FAKE_OP=flood"}, []string{"too long"}},
		{"nothing", []string{"FAKE_OP=answer"}, []string{"cannot read A, B from"}},
		{"not a list", []string{"FAKE_OP=answer", "FAKE_OP_ANSWER=" + secret}, []string{"cannot read A, B from"}},
		{"text after the list", []string{"FAKE_OP=answer", "FAKE_OP_ANSWER=[" + first + "," + second + "]" + secret}, []string{"cannot read A, B from"}},
		{"unknown index", answer(first, second, `{"i":1,"v":""}`), []string{"cannot read A, B from"}},
		{"repeated index", answer(first, first, second), []string{"cannot read A, B from"}},
		{"no value in an item", answer(first, `{"i":2}`), []string{"cannot read B from"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			op := newOp(t)
			op.has(t, reference, secret)
			vars := []store.Resolved{ref("A", reference, ""), ref("L", "1", ""), ref("B", reference, "")}
			got, err := resolve(context.Background(), self(t), op.base(tt.env...), vars, func() bool { return false })
			if err == nil || got != nil || errors.Is(err, context.Canceled) || errors.Is(err, ErrNotInstalled) {
				t.Fatalf("got %v, %v", got, err)
			}
			for _, part := range tt.want {
				if !strings.Contains(err.Error(), part) {
					t.Errorf("error = %q, want %q", err, part)
				}
			}
			for _, part := range []string{secret, "zz" + "item", "enp2", "VS Code"} {
				if strings.Contains(err.Error(), part) {
					t.Errorf("error = %q shows %q", err, part)
				}
			}
			if n := strings.Count(op.read("calls"), "\n"); n != 1 {
				t.Errorf("%d calls", n)
			}
		})
	}
}

// The cause measured on Linux: without new privileges op cannot reach the app.
func TestResolveNoNewPrivs(t *testing.T) {
	t.Parallel()
	op := newOp(t)
	op.has(t, "op://Dev/a/x", "1")
	vars := []store.Resolved{ref("A", "op://Dev/a/x", "")}
	restricted := func() bool { return true }
	_, err := resolve(context.Background(), self(t), op.base("FAKE_OP=fail"), vars, restricted)
	if err == nil || !strings.Contains(err.Error(), "terminal outside VS Code") {
		t.Errorf("error = %v", err)
	}
	if _, err := resolve(context.Background(), self(t), op.base(), vars, restricted); err != nil {
		t.Errorf("it is only a hint: %v", err)
	}
}

func TestResolveEnvironment(t *testing.T) {
	t.Parallel()
	op := newOp(t)
	op.has(t, "op://Dev/a/x", "1")
	base := op.base("KEPT=1", "OP_ACCOUNT=acme", "X=op://a/b/c", "Y=see op://a/b/c", "MB_FLAG_ENV=[]", "MB_VAULT_REF_0=old", "MB_VAULT_REF_9=old")
	vars := []store.Resolved{ref("A", "op://Dev/a/x", ""), ref("LD_PRELOAD", "/vault.so", ""), ref("PATH", "/vault", "")}
	if _, err := Resolve(context.Background(), self(t), base, vars); err != nil {
		t.Fatal(err)
	}
	got := "\n" + op.read("environ")
	for _, line := range []string{"KEPT=1", "OP_ACCOUNT=acme", "MB_VAULT_REF_0=op://Dev/a/x", base[0]} {
		if !strings.Contains(got, "\n"+line+"\n") {
			t.Errorf("no %s in %q", line, got)
		}
	}
	for _, part := range []string{"\nX=", "\nY=", "MB_FLAG_", "=old", "vault.so", "\nPATH=/vault\n"} {
		if strings.Contains(got, part) {
			t.Errorf("%q in %q", part, got)
		}
	}
}

func TestResolveFindsOp(t *testing.T) {
	op, planted := newOp(t), newOp(t)
	op.has(t, "op://Dev/a/x", "1")
	vars := []store.Resolved{ref("A", "op://Dev/a/x", "")}
	// Neither the current folder nor the PATH of this process.
	t.Chdir(planted.dir)
	t.Setenv("PATH", planted.dir)
	folder := t.TempDir()
	if err := os.Mkdir(filepath.Join(folder, "op"), 0o700); err != nil {
		t.Fatal(err)
	}
	path := "PATH=:.:" + folder + ":" + tools
	if _, err := Resolve(context.Background(), self(t), []string{path}, vars); !errors.Is(err, ErrNotInstalled) {
		t.Errorf("no op: %v", err)
	}
	if _, err := Resolve(context.Background(), self(t), nil, vars); !errors.Is(err, ErrNotInstalled) {
		t.Errorf("no PATH: %v", err)
	}
	if _, err := Resolve(context.Background(), self(t), []string{path + ":" + op.dir}, vars); err != nil {
		t.Error(err)
	}
	if got := planted.read("calls"); got != "" {
		t.Errorf("the planted op ran: %q", got)
	}
	if got := ErrNotInstalled.Error(); !strings.Contains(got, "1Password CLI (op) is not installed") {
		t.Errorf("message = %q", got)
	}
}

func TestResolveCanceled(t *testing.T) {
	t.Parallel()
	op := newOp(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	vars := []store.Resolved{ref("A", "op://Dev/a/x", "")}
	if _, err := Resolve(ctx, self(t), op.base(), vars); !errors.Is(err, context.Canceled) {
		t.Errorf("error = %v", err)
	}
	if got := op.read("calls"); got != "" {
		t.Errorf("calls = %q", got)
	}
}

func TestPrintRefs(t *testing.T) {
	t.Parallel()
	var out bytes.Buffer
	environ := []string{"A=1", "MB_VAULT_REF_1=a=\xff\n", "MB_VAULT_REFS=x", "MB_VAULT_REF_0="}
	if err := PrintRefs(environ, &out); err != nil || out.String() != `[{"i":1,"v":"YT3/Cg=="},{"i":0,"v":""}]`+"\n" {
		t.Errorf("printed %q, %v", out.String(), err)
	}
	out.Reset()
	if err := PrintRefs([]string{"MB_VAULT_REF_zz=1"}, &out); err == nil || out.Len() > 0 {
		t.Errorf("bad index: %q, %v", out.String(), err)
	}
}
