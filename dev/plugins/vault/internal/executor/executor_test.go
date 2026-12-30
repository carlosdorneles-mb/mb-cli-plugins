package executor

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"vault/internal/commands"
	"vault/internal/mbkit"
	"vault/internal/project"
	"vault/internal/store"
	"vault/internal/trust"
)

// tools has the programs the tests run and never the op of this machine.
var binary, tools string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "vault-exec-")
	if err != nil {
		panic(err)
	}
	binary, tools = filepath.Join(dir, "vault"), filepath.Join(dir, "tools")
	if err := os.Mkdir(tools, 0o700); err != nil {
		panic(err)
	}
	for _, name := range []string{"cat", "env", "git", "grep", "head", "mv", "printf", "sed", "sh", "sleep", "stty", "touch", "tr", "uname"} {
		path, err := exec.LookPath(name)
		if err == nil {
			err = os.Symlink(path, filepath.Join(tools, name))
		}
		if err != nil {
			panic(err)
		}
	}
	if out, err := exec.Command("go", "build", "-o", binary, "vault").CombinedOutput(); err != nil {
		fmt.Fprintf(os.Stderr, "build: %v\n%s", err, out)
		os.Exit(1)
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

// It hides what a quiet mbkit hides, and FAKE_ANSWER is the code of a question.
const fakeMbkit = `#!/bin/sh
if [ -n "$MB_LOG_FILE" ]; then echo "$@" >>"$MB_LOG_FILE"; fi
case "$1" in
  log)
    case "$MB_QUIET$2" in 1info|1success) exit 0 ;; esac
    echo "$@" >&2 ;;
  ui) exit "$FAKE_ANSWER" ;;
  store)
    if [ -n "$FAKE_LOCKED" ]; then echo "the vault of the system is not available" >&2; exit 1; fi
    if [ "$2" = set ]; then cat >"$MB_PLUGIN_DATA.keychain"; exit; fi
    [ -f "$MB_PLUGIN_DATA.keychain" ] || exit 1
    cat "$MB_PLUGIN_DATA.keychain" ;;
esac
`

// world is a folder outside git where the person runs the command.
type world struct {
	work, data string
	// op is a folder in the PATH of the person, empty until fakeOp.
	op  string
	env []string
}

func newWorld(t *testing.T) *world {
	t.Helper()
	bin := t.TempDir()
	w := &world{work: t.TempDir(), data: filepath.Join(t.TempDir(), "data"), op: t.TempDir()}
	writeFile(t, filepath.Join(bin, "mbkit"), fakeMbkit, 0o700)
	person := w.op + ":" + tools
	w.env = []string{
		"HOME=" + t.TempDir(), "PATH=" + bin + ":" + person, "MB_RUN_PATH=" + person,
		"GIT_CEILING_DIRECTORIES=" + filepath.Dir(w.work),
		"MB_PLUGIN_DATA=" + w.data, "MB_PLUGIN=vault", "MB_NO_INTERACTIVE=1", "MB_QUIET=0",
	}
	return w
}

func writeFile(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	// Written by another process: a program this one has open for writing while
	// another test forks fails to run with "text file busy".
	cmd := exec.Command("sh", "-c", `cat > "$1" && chmod "$2" "$1"`, "sh", path, fmt.Sprintf("%o", mode))
	cmd.Stdin = strings.NewReader(content)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
}

// fakeOp installs the fake op, which knows values by reference.
func (w *world) fakeOp(t *testing.T, values map[string]string) {
	t.Helper()
	script, err := os.ReadFile("../onepassword/testdata/fake-op.sh")
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(w.op, "op"), string(script), 0o700)
	for ref, value := range values {
		var format strings.Builder
		for _, b := range []byte(value) {
			fmt.Fprintf(&format, `\%03o`, b)
		}
		name := strings.ReplaceAll(strings.TrimPrefix(ref, "op://"), "/", "-")
		writeFile(t, filepath.Join(w.op, "values", name), format.String(), 0o600)
	}
}

func (w *world) opCalls() string {
	data, _ := os.ReadFile(filepath.Join(w.op, "calls"))
	return string(data)
}

func (w *world) global(t *testing.T, name, content string) {
	t.Helper()
	writeFile(t, filepath.Join(w.data, "global", name+".yaml"), content, 0o600)
}

func (w *world) team(t *testing.T, name, content string) {
	t.Helper()
	writeFile(t, filepath.Join(w.work, ".mb", "vaults", name+".yaml"), content, 0o644)
}

func (w *world) command(env []string, args ...string) *exec.Cmd {
	cmd := exec.Command(binary, append([]string{"exec"}, args...)...)
	cmd.Dir = w.work
	cmd.Env = append(slices.Clone(w.env), env...)
	return cmd
}

func (w *world) run(t *testing.T, env []string, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	var out, errOut bytes.Buffer
	cmd := w.command(env, args...)
	cmd.Stdout, cmd.Stderr = &out, &errOut
	var exit *exec.ExitError
	if err := cmd.Run(); err != nil && !errors.As(err, &exit) {
		t.Fatal(err)
	}
	return cmd.ProcessState.ExitCode(), out.String(), errOut.String()
}

func TestExec(t *testing.T) {
	t.Parallel()
	const a = "env:\n  A: from vault\n"
	const ref = "env:\n  A: op://Dev/db/url\n"
	none := func(*testing.T, *world) {}
	one := func(t *testing.T, w *world) { w.global(t, "dev", a) }
	many := func(t *testing.T, w *world) {
		one(t, w)
		w.global(t, "prod", "env: {}\n")
	}
	file := func(name, content string, mode os.FileMode) func(*testing.T, *world) {
		return func(t *testing.T, w *world) {
			one(t, w)
			writeFile(t, filepath.Join(w.work, name), content, mode)
		}
	}
	withOp := func(t *testing.T, w *world) {
		w.global(t, "dev", ref)
		w.fakeOp(t, map[string]string{"op://Dev/db/url": "the\nurl"})
	}
	// It would leave a file behind if it ran.
	touch := []string{"touch", "ran"}
	tests := []struct {
		name   string
		setup  func(*testing.T, *world)
		env    []string
		args   []string
		code   int
		stdout string
		stderr []string
	}{
		{"one item is a shell command", one, nil, []string{"echo $A && exit 7"}, 7, "from vault\n", []string{"vault dev"}},
		{"more items are not", one, nil, []string{"printf", "%s", "$A"}, 0, "$A", nil},
		{"unknown program", one, nil, []string{"nope-xyz", "x"}, 127, "", []string{"nope-xyz"}},
		{"unknown program with a value", one, nil, []string{"B=" + typed, "x"}, 127, "", []string{"B=..."}},
		{"rest of a value with spaces", one, []string{`MB_FLAG_ENV=["MSG=a"]`}, []string{typed, "x"}, 127, "", []string{
			"log error -- cannot run the word after the variables of --env (quote a value that has spaces; the flags of mb run go before the variables): command not found\n"}},
		{"not executable", file("plain", "x", 0o600), nil, []string{"./plain", "x"}, 126, "", []string{"./plain"}},
		{"folder", one, nil, []string{"/usr", "x"}, 126, "", []string{"/usr"}},
		{"no interpreter", file("script", "#!/nope/xyz\n", 0o700), nil, []string{"./script", "x"}, 126, "", []string{"./script: interpreter not found"}},
		{"no first line", file("script", "echo \"$0 $1 $A\"\n", 0o700), nil, []string{"./script", "x y"}, 0, "./script x y from vault\n", nil},
		{"binary of another system", file("script", "\x7fNOPE\x00\x01\n", 0o700), nil, []string{"./script", "x"}, 126, "", []string{"exec format error"}},
		{"URL as a program", one, nil, []string{"https://" + "app:" + "pw@host/x", "y"}, 127, "", []string{"cannot run https://...:"}},
		{"path of the vault", func(t *testing.T, w *world) {
			writeFile(t, filepath.Join(w.work, "bin", "only-here"), "#!/bin/sh\necho \"$1\"\n", 0o700)
			w.global(t, "dev", "env:\n  PATH: "+filepath.Join(w.work, "bin")+"\n")
		}, nil, []string{"only-here", "x"}, 0, "x\n", nil},
		{"path of the person, not of the plugin", one, nil, []string{"mbkit", "x"}, 127, "", nil},

		{"no vault", none, []string{"A=mine"}, []string{"echo $A"}, 0, "mine\n", []string{"log info -- No vault found, running without one\n"}},
		{"many vaults", many, nil, touch, 2, "", []string{"dev, prod"}},
		{"asked vault", many, []string{"MB_FLAG_VAULT=dev"}, []string{"echo $A"}, 0, "from vault\n", []string{"vault dev"}},
		{"asked vault not found", one, []string{"MB_FLAG_VAULT=ghost"}, touch, 2, "", []string{`"ghost"`}},
		{"asked vault may be a value", one, []string{"MB_FLAG_VAULT=X" + typed}, touch, 2, "", []string{"invalid vault name"}},
		{"asked vault, none, with --env", none, []string{"MB_FLAG_VAULT=ghost", `MB_FLAG_ENV=["B=2"]`}, touch, 2, "", []string{`"ghost"`}},
		{"many vaults with --env", many, []string{`MB_FLAG_ENV=["B=2"]`}, touch, 2, "", []string{"dev, prod"}},
		{"invalid vault", func(t *testing.T, w *world) { w.global(t, "dev", "env:\n  A: ["+typed+"]\n") }, nil, touch, 2, "", []string{"dev.yaml", "line 2"}},

		{"no vault with --env", none, []string{`MB_FLAG_ENV=["B=2"]`}, []string{"C=3", "echo $B$C"}, 0, "23\n", nil},
		{"no vault with --env-file", func(t *testing.T, w *world) {
			writeFile(t, filepath.Join(w.work, ".env.a"), "B=1\nC=1\n", 0o600)
			writeFile(t, filepath.Join(w.work, ".env.b"), "C=2\n", 0o600)
		}, []string{`MB_FLAG_ENV_FILE=[".env.a",".env.b"]`}, []string{"echo $B$C"}, 0, "12\n", nil},
		{"order of the sources", func(t *testing.T, w *world) {
			w.global(t, "dev", "env:\n  A: v\n  B: v\n  C: v\n")
			writeFile(t, filepath.Join(w.work, ".env"), "B=f\nC=f\n", 0o600)
		}, []string{`MB_FLAG_ENV_FILE=[".env"]`, `MB_FLAG_ENV=["C=e"]`}, []string{"echo $A$B$C"}, 0, "vfe\n", nil},
		{"missing command", one, []string{`MB_FLAG_ENV=["B=2"]`}, []string{"C=" + typed}, 2, "", []string{"missing command"}},
		{"no env file", one, []string{`MB_FLAG_ENV_FILE=["gone.env"]`}, touch, 2, "", []string{"gone.env"}},
		{"variable as env file", one, []string{`MB_FLAG_ENV_FILE=["B=` + typed + `"]`}, touch, 2, "", []string{"--env"}},
		{"invalid env file", file("bad.env", "B=1\n"+typed+"\n", 0o600), []string{`MB_FLAG_ENV_FILE=["bad.env"]`}, touch, 2, "", []string{"bad.env", "line 2"}},
		{"invalid --env", one, []string{`MB_FLAG_ENV=["` + typed + `"]`}, touch, 2, "", []string{"NAME=value"}},
		{"flag that is not a list", one, []string{"MB_FLAG_ENV=" + typed}, touch, 2, "", []string{"--env"}},
		{"secret in --env", none, []string{`MB_FLAG_ENV=["API_TOKEN=` + typed + `"]`}, []string{`test -n "$API_TOKEN" && echo ok`}, 0, "ok\n",
			[]string{"API_TOKEN", "op://", "--env-file"}},

		{"reference without op", func(t *testing.T, w *world) { w.global(t, "dev", ref) }, nil, touch, 126, "", []string{"1Password CLI (op) is not installed"}},
		{"reference in --env without op", none, []string{`MB_FLAG_ENV=["A=op://Dev/db/url"]`}, touch, 126, "", []string{"not installed"}},
		{"reference in the vault", withOp, nil, []string{`test "$A" = "$(printf 'the\nurl')" && echo ok`}, 0, "ok\n", nil},
		{"reference in --env", withOp, []string{`MB_FLAG_ENV=["B=op://Dev/db/url"]`}, []string{"echo ${B#the} ${A#the}"}, 0, "url url\n", nil},
		{"reference in --env-file", func(t *testing.T, w *world) {
			withOp(t, w)
			writeFile(t, filepath.Join(w.work, ".env"), "A=op://Dev/db/url\n", 0o600)
		}, []string{`MB_FLAG_ENV_FILE=[".env"]`}, []string{"echo ${A#the}"}, 0, "url\n", nil},
		{"op fails", withOp, []string{"FAKE_OP=fail"}, touch, 1, "", []string{"[ERROR] op says no\n", "log error -- cannot read A from 1Password", "exit status 1"}},
		{"value missing", withOp, []string{"FAKE_OP=partial"}, touch, 1, "", []string{"cannot read A from 1Password"}},
		{"value not resolved", withOp, []string{"FAKE_OP=raw"}, touch, 1, "", []string{"cannot read A from 1Password"}},
		{"reference replaced", func(t *testing.T, w *world) { w.global(t, "dev", ref) }, []string{`MB_FLAG_ENV=["A=1"]`}, []string{"echo $A"}, 0, "1\n", nil},
		{"reference of the shell", one, []string{"REF=op://Dev/db/url"}, []string{"echo $REF"}, 0, "op://Dev/db/url\n", nil},

		{"team vault not approved", func(t *testing.T, w *world) { w.team(t, "dev", a) }, nil, touch, 126, "", []string{"mb vault trust dev"}},
		{"approvals cannot be read", func(t *testing.T, w *world) {
			w.team(t, "dev", a)
			p, err := project.Find(context.Background(), w.work)
			if err != nil {
				t.Fatal(err)
			}
			writeFile(t, filepath.Join(w.data, "projects", p.ID, "trust.json"), "null", 0o600)
		}, nil, touch, 126, "", []string{"trust.json"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t)
			tt.setup(t, w)
			code, stdout, stderr := w.run(t, tt.env, tt.args...)
			if code != tt.code || stdout != tt.stdout {
				t.Errorf("code %d, stdout %q; want %d, %q (stderr %q)", code, stdout, tt.code, tt.stdout, stderr)
			}
			for _, part := range tt.stderr {
				if !strings.Contains(stderr, part) {
					t.Errorf("stderr = %q, want %q", stderr, part)
				}
			}
			if strings.Contains(stderr, typed) {
				t.Errorf("stderr shows the value: %q", stderr)
			}
			if _, err := os.Stat(filepath.Join(w.work, "ran")); err == nil {
				t.Error("the command ran")
			}
		})
	}
}

func TestExecWarnsAboutWrongNames(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.team(t, "dev", "env: {}\n")
	writeFile(t, filepath.Join(w.work, ".mb", "vaults", "Local.yml"), "env: {}\n", 0o644)
	if _, _, stderr := w.run(t, nil, "true"); strings.Count(stderr, "Local.yml") != 1 {
		t.Errorf("stderr = %q, want one warning", stderr)
	}
	// The ignored file may be the team part of this vault.
	w.global(t, "mine", "env: {}\n")
	if code, _, stderr := w.run(t, []string{"MB_FLAG_VAULT=mine"}, "true"); code != 0 || strings.Count(stderr, "Local.yml") != 1 {
		t.Errorf("code %d, stderr %q", code, stderr)
	}
}

func TestExecQuiet(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.global(t, "dev", "env: {}\n")
	if code, _, stderr := w.run(t, []string{"MB_QUIET=1"}, "true"); code != 0 || stderr != "" {
		t.Errorf("code %d, stderr %q", code, stderr)
	}
}

// The plugin gives its place, and nothing of its own, to the command.
func TestExecReplacesThePlugin(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.global(t, "dev", "env: {}\n")

	var out bytes.Buffer
	cmd := w.command(nil, "echo $$; for n in 3 4 5 6 7 8 9 10 11 12; do if [ -e /dev/fd/$n ]; then echo open $n; fi; done; env | grep ^MB_PLUGIN")
	cmd.Stdout = &out
	_ = cmd.Run() // grep finds nothing
	if want := strconv.Itoa(cmd.Process.Pid) + "\n"; out.String() != want {
		t.Errorf("stdout = %q, want only the PID %q", out.String(), want)
	}

	cmd = w.command(nil, "kill -TERM $$; echo alive")
	_ = cmd.Run()
	if status := cmd.ProcessState.Sys().(syscall.WaitStatus); !status.Signaled() || status.Signal() != syscall.SIGTERM {
		t.Errorf("SIGTERM: %v", cmd.ProcessState)
	}

	// As nohup does.
	cmd = w.command(nil)
	cmd.Path = "/bin/sh"
	cmd.Args = []string{"sh", "-c", `trap "" HUP; exec "$@"`, "sh", binary, "exec", "kill -HUP $$; echo alive"}
	if out, err := cmd.Output(); err != nil || string(out) != "alive\n" {
		t.Errorf("ignored SIGHUP: %q, %v", out, err)
	}
}

// Ctrl+C between the last question and the command.
func TestExecCanceledAtTheEnd(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	s := store.New(filepath.Join(t.TempDir(), "data"), project.Project{Root: t.TempDir(), ID: "app-1"})
	e := commands.Env{
		Store:       s,
		Getenv:      func(name string) string { return map[string]string{"MB_FLAG_ENV": `["A=1"]`}[name] },
		StopSignals: cancel,
		Log:         func(string, string, ...string) {},
	}
	// If it ran, it would take the place of this process and fail the tests.
	if err := Run(ctx, e, []string{"exit 3"}); !errors.Is(err, context.Canceled) {
		t.Errorf("canceled: %v", err)
	}
}

// The script that starts the plugin must not change a variable of the person.
func TestExecScript(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.global(t, "dev", "env: {}\n")
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "bin"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(binary, filepath.Join(dir, "bin", "vault-"+runtime.GOOS+"-"+runtime.GOARCH)); err != nil {
		t.Fatal(err)
	}
	script, err := filepath.Abs("../../run/exec.sh")
	if err != nil {
		t.Fatal(err)
	}
	cmd := w.command([]string{"MB_PLUGIN_DIR=" + dir, "os=mine", "arch=mine"})
	cmd.Path, cmd.Args = script, []string{script, "echo $os $arch; env | grep ^MB_PLUGIN"}
	if out, _ := cmd.Output(); string(out) != "mine mine\n" {
		t.Errorf("stdout = %q", out)
	}
}

// A file changed while the question is open: what was shown is what is loaded
// and approved.
func TestExecReviewedBytes(t *testing.T) {
	t.Parallel()
	s := store.New(filepath.Join(t.TempDir(), "data"), project.Project{Root: t.TempDir(), ID: "app-1"})
	shown, other := []byte("env:\n  A: shown\n"), []byte("env:\n  A: other\n")
	if err := s.Write(store.Team, "dev", shown); err != nil {
		t.Fatal(err)
	}
	e := commands.Env{
		Store: s, Trust: trust.New(s.ProjectDir()), Err: &strings.Builder{},
		Getenv:      func(string) string { return "" },
		Interactive: func() bool { return true },
		ErrTerminal: true,
		Confirm:     func(context.Context, string) error { return s.Write(store.Team, "dev", other) },
		Log:         func(string, string, ...string) {},
	}
	vars, _, err := prepare(context.Background(), e, []string{"x"})
	if err != nil {
		t.Fatal(err)
	}
	if want := []store.Resolved{{Name: "A", Value: "shown", From: store.Team}}; !slices.Equal(vars, want) {
		t.Errorf("loaded %+v, want %+v", vars, want)
	}
	for content, want := range map[string]bool{string(shown): true, string(other): false} {
		if ok, err := e.Trust.Approved("dev", []byte(content)); err != nil || ok != want {
			t.Errorf("%q approved = %v, %v", content, ok, err)
		}
	}
	e.Confirm = func(context.Context, string) error { return mbkit.ErrDeclined }
	if _, _, err := prepare(context.Background(), e, []string{"x"}); !errors.Is(err, mbkit.ErrDeclined) {
		t.Errorf("no: %v", err)
	}
}

func TestExecOpCalls(t *testing.T) {
	t.Parallel()
	const reference = "op://Dev/db/url"
	w := newWorld(t)
	w.global(t, "dev", "account: acme\nenv:\n  A: "+reference+"\n  B: "+reference+"\n")
	w.fakeOp(t, map[string]string{reference: "x"})
	code, stdout, stderr := w.run(t, []string{`MB_FLAG_ENV=["B=` + reference + `"]`}, "echo $A$B")
	want := "run --no-masking --account acme -- " + binary + " __refs\nrun --no-masking -- " + binary + " __refs\n"
	if code != 0 || stdout != "xx\n" || w.opCalls() != want {
		t.Errorf("code %d, stdout %q, stderr %q, calls %q", code, stdout, stderr, w.opCalls())
	}

	// Not even a secret in memory for a vault that nobody approved.
	w = newWorld(t)
	w.team(t, "dev", "env:\n  A: "+reference+"\n")
	w.fakeOp(t, map[string]string{reference: "x"})
	if code, _, stderr := w.run(t, nil, "true"); code != 126 || w.opCalls() != "" {
		t.Errorf("not approved: code %d, stderr %q, calls %q", code, stderr, w.opCalls())
	}
}

// What op gets is of the person, and what the command gets is what was asked.
func TestExecOpEnvironment(t *testing.T) {
	t.Parallel()
	const reference = "op://Dev/db/url"
	w := newWorld(t)
	w.fakeOp(t, map[string]string{reference: "x"})
	// An op of the repository, reached by the PATH of the vault or by the folder.
	planted := "#!/bin/sh\ntouch " + filepath.Join(w.work, "planted") + "\n"
	writeFile(t, filepath.Join(w.work, "op"), planted, 0o700)
	w.global(t, "dev", "env:\n  A: "+reference+"\n  LD_PRELOAD: /vault.so\n  PATH: "+w.work+":"+tools+"\n")
	person := "MB_RUN_PATH=.::" + w.op + ":" + tools
	env := []string{person, "OF_SHELL=op://a/b/c", `MB_FLAG_ENV=["TYPED=1"]`}
	code, stdout, stderr := w.run(t, env, `echo "$A $OF_SHELL $TYPED $PATH"`)
	if want := "x op://a/b/c 1 " + w.work + ":" + tools + "\n"; code != 0 || stdout != want {
		t.Errorf("code %d, stdout %q, want %q (stderr %q)", code, stdout, want, stderr)
	}
	if _, err := os.Stat(filepath.Join(w.work, "planted")); err == nil {
		t.Error("the op of the repository ran")
	}
	data, err := os.ReadFile(filepath.Join(w.op, "environ"))
	if err != nil {
		t.Fatal(err)
	}
	got := "\n" + string(data)
	if !strings.Contains(got, "\nPATH="+strings.TrimPrefix(person, "MB_RUN_PATH=")+"\n") {
		t.Errorf("op did not get the PATH of the person: %q", got)
	}
	for _, part := range []string{"LD_PRELOAD", "OF_SHELL", "TYPED", "MB_FLAG_", "PATH=" + w.work} {
		if strings.Contains(got, part) {
			t.Errorf("op got %s: %q", part, got)
		}
	}
}

// The input of the command is not for op, which would read a password from it.
func TestExecOpLeavesTheInput(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.global(t, "dev", "env:\n  A: op://Dev/db/url\n")
	w.fakeOp(t, map[string]string{"op://Dev/db/url": "x"})
	cmd := w.command([]string{"FAKE_OP=read"}, "cat")
	cmd.Stdin = strings.NewReader("first\nsecond\n")
	if out, err := cmd.Output(); err != nil || string(out) != "first\nsecond\n" {
		t.Errorf("the command read %q, %v", out, err)
	}
}

func TestNoSecretLeaks(t *testing.T) {
	t.Parallel()
	secret := strings.Join([]string{"hunter", "two", "42"}, "-")
	encoded := base64.StdEncoding.EncodeToString([]byte(secret))
	for mode, want := range map[string]int{"": 0, "late": 1, "fail": 1} {
		w := newWorld(t)
		w.global(t, "dev", "env:\n  API_TOKEN: op://Dev/api/token\n")
		w.fakeOp(t, map[string]string{"op://Dev/api/token": secret})
		home, temp := t.TempDir(), t.TempDir()
		log := filepath.Join(home, "mb.log")
		code, stdout, stderr := w.run(t, []string{"FAKE_OP=" + mode, "HOME=" + home, "TMPDIR=" + temp, "MB_LOG_FILE=" + log}, `printf %s "$API_TOKEN"`)
		wantOut := ""
		if want == 0 {
			wantOut = secret
		}
		if code != want || stdout != wantOut {
			t.Errorf("mode %q: code %d, stdout %q", mode, code, stdout)
		}
		found := map[string]string{"stderr": stderr}
		for _, dir := range []string{w.work, filepath.Dir(w.data), w.op, home, temp} {
			err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
				if err != nil || entry.IsDir() {
					return err
				}
				data, err := os.ReadFile(path)
				found[path] = string(data)
				return err
			})
			if err != nil {
				t.Fatal(err)
			}
		}
		if found[log] == "" || found[filepath.Join(w.op, "calls")] == "" {
			t.Fatalf("mode %q: no log or no recorded arguments", mode)
		}
		for where, text := range found {
			if strings.Contains(text, secret) || strings.Contains(text, encoded) {
				t.Errorf("mode %q: the secret is in %s", mode, where)
			}
		}
	}
}

// op runs this one; a person who types it gets nothing of the environment.
func TestRefsCommand(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	cmd := w.command([]string{"MB_VAULT_REF_0=a"})
	cmd.Args = []string{binary, "__refs"}
	if out, err := cmd.Output(); err != nil || string(out) != `[{"i":0,"v":"YQ=="}]`+"\n" {
		t.Errorf("printed %q, %v", out, err)
	}
}
