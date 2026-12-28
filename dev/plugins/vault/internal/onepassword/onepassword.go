// Package onepassword reads op:// references with the 1Password CLI. The values
// go from op to the plugin through a pipe and stay in memory.
package onepassword

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"vault/internal/mbkit"
	"vault/internal/store"
	"vault/internal/vault"
)

// RefsCommand is the hidden command of the plugin that op runs with the values
// in its environment. It calls PrintRefs.
const RefsCommand = "__refs"

const refPrefix = "MB_VAULT_REF_"

// An environment has a few megabytes at most, so no answer comes near this.
const maxAnswer = 16 << 20

// ErrNotInstalled means there is no op in the PATH of the person.
var ErrNotInstalled = errors.New("1Password CLI (op) is not installed: install it and run the command again")

// refValue is one item of what RefsCommand prints. V goes as base64, because a
// value may not be UTF-8.
type refValue struct {
	I int    `json:"i"`
	V []byte `json:"v"`
}

// Resolve returns vars with the values in place of the references, or an error
// when one is missing. base is the environment of the person, and self is the
// program that has RefsCommand. op runs once for each account.
func Resolve(ctx context.Context, self string, base []string, vars []store.Resolved) ([]store.Resolved, error) {
	return resolve(ctx, self, base, vars, noNewPrivs)
}

func resolve(ctx context.Context, self string, base []string, vars []store.Resolved, restricted func() bool) ([]store.Resolved, error) {
	var accounts []string
	byAccount := map[string][]int{}
	for i, v := range vars {
		if !vault.IsRef(v.Value) {
			continue
		}
		if !slices.Contains(accounts, v.Account) {
			accounts = append(accounts, v.Account)
		}
		byAccount[v.Account] = append(byAccount[v.Account], i)
	}
	if len(accounts) == 0 {
		return vars, nil
	}
	op, err := find(base)
	if err != nil {
		return nil, err
	}
	// op turns the echo off to ask for a password, and a Ctrl+C there leaves it off.
	defer mbkit.KeepTerminal()()
	defer mbkit.ShowWait("Waiting for 1Password...")()
	base = environ(base)
	out := slices.Clone(vars)
	for _, account := range accounts {
		indexes := byAccount[account]
		args := []string{"run", "--no-masking"}
		if account != "" {
			args = append(args, "--account", account)
		}
		env := slices.Clip(base)
		for _, i := range indexes {
			env = append(env, refPrefix+strconv.Itoa(i)+"="+vars[i].Value)
		}
		answer, err := run(ctx, op, append(args, "--", self, RefsCommand), env)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if mbkit.Interrupted(err) {
			return nil, context.Canceled
		}
		if err != nil {
			err = cannotRead(vars, indexes, err)
			if restricted() {
				err = fmt.Errorf("%w. This terminal keeps op away from the 1Password app (NoNewPrivs): run the command in a terminal outside VS Code", err)
			}
			return nil, err
		}
		if err := fill(out, indexes, answer); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// cannotRead names the variables and never the references, which say where a
// secret is.
func cannotRead(vars []store.Resolved, indexes []int, why error) error {
	var names []string
	for _, i := range indexes {
		names = append(names, vars[i].Name)
	}
	return fmt.Errorf("cannot read %s from 1Password: %w", strings.Join(names, ", "), why)
}

// run returns what op printed. op stays in the process group of the plugin: in
// another one it could not read the terminal nor get its Ctrl+C.
func run(ctx context.Context, op string, args, env []string) ([]byte, error) {
	var out answer
	cmd := exec.CommandContext(ctx, op, args...)
	cmd.Env, cmd.Stdout, cmd.Stderr = env, &out, os.Stderr
	if mbkit.Interactive() {
		cmd.Stdin = os.Stdin
		// What comes through a pipe is for the command, and op could take it for a
		// password.
		if !mbkit.IsTerminal(os.Stdin) {
			tty, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
			if err != nil {
				return nil, err
			}
			defer tty.Close()
			cmd.Stdin = tty
		}
	}
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	cmd.WaitDelay = 2 * time.Second
	err := cmd.Run()
	if out.tooLong {
		return nil, errors.New("the answer of op is too long")
	}
	if err != nil {
		return nil, fmt.Errorf("op failed: %w", err)
	}
	return out.data.Bytes(), nil
}

// answer keeps what op prints, up to maxAnswer.
type answer struct {
	data    bytes.Buffer
	tooLong bool
}

func (a *answer) Write(p []byte) (int, error) {
	if a.data.Len()+len(p) > maxAnswer {
		a.tooLong = true
		return 0, io.ErrShortWrite
	}
	return a.data.Write(p)
}

// fill puts the values of an answer in vars. The answer must have the value of
// each index and nothing else. The error of the JSON library is not shown: it
// can quote the text.
func fill(vars []store.Resolved, indexes []int, answer []byte) error {
	var items []refValue
	invalid := json.Unmarshal(answer, &items) != nil
	values := map[int]string{}
	for _, item := range items {
		if _, repeated := values[item.I]; repeated || !slices.Contains(indexes, item.I) {
			invalid = true
		}
		if item.V != nil {
			values[item.I] = string(item.V)
		}
	}
	missing := slices.Clone(indexes)
	if !invalid {
		missing = slices.DeleteFunc(missing, func(i int) bool {
			value, ok := values[i]
			return ok && !vault.IsRef(value)
		})
	}
	if len(missing) > 0 {
		return cannotRead(vars, missing, errors.New("op gave an incomplete answer"))
	}
	for i, value := range values {
		vars[i].Value = value
	}
	return nil
}

// find looks for op in the PATH of base. A relative folder there is left out: it
// would run an op of the repository.
func find(base []string) (string, error) {
	const executable = 1
	for _, entry := range base {
		path, ok := strings.CutPrefix(entry, "PATH=")
		if !ok {
			continue
		}
		for _, dir := range filepath.SplitList(path) {
			op := filepath.Join(dir, "op")
			info, err := os.Stat(op)
			if filepath.IsAbs(op) && err == nil && info.Mode().IsRegular() && syscall.Access(op, executable) == nil {
				return op, nil
			}
		}
	}
	return "", ErrNotInstalled
}

// environ is base for op, which reads every reference it finds in there: the
// ones the person exported are not for this command. A value of --env is in
// MB_FLAG_ENV.
func environ(base []string) []string {
	return slices.DeleteFunc(slices.Clone(base), func(entry string) bool {
		_, value, _ := strings.Cut(entry, "=")
		return strings.Contains(value, "op://") || strings.HasPrefix(entry, "MB_FLAG_") || strings.HasPrefix(entry, refPrefix)
	})
}

// PrintRefs writes the values of the MB_VAULT_REF_* variables of environ, and no
// other, for the plugin that asked op for them.
func PrintRefs(environ []string, w io.Writer) error {
	items := []refValue{}
	for _, entry := range environ {
		rest, ok := strings.CutPrefix(entry, refPrefix)
		if !ok {
			continue
		}
		index, value, _ := strings.Cut(rest, "=")
		i, err := strconv.Atoi(index)
		if err != nil {
			return errors.New("unexpected " + refPrefix + " variable")
		}
		items = append(items, refValue{i, []byte(value)})
	}
	return json.NewEncoder(w).Encode(items)
}
