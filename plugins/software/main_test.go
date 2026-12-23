package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"software/internal/store"
	"software/internal/verify"
)

func TestRun_UnknownCommand_Exits1(t *testing.T) {
	t.Parallel()

	var out, errb bytes.Buffer
	code := run(context.Background(), []string{"nope"}, func(string) string { return "" }, &out, &errb)

	if code != 1 {
		t.Fatalf("exit code = %d, want 1", code)
	}
	if !strings.Contains(errb.String(), `unknown command "nope"`) {
		t.Fatalf("stderr = %q, want unknown command message", errb.String())
	}
}

func TestRun_CompletionModeBypassesCommands(t *testing.T) {
	t.Parallel()

	env := func(k string) string {
		if k == "MB_COMPLETE" {
			return "software"
		}
		return ""
	}
	var out, errb bytes.Buffer
	code := run(context.Background(), []string{"install"}, env, &out, &errb)

	if code != 0 {
		t.Fatalf("exit code = %d, want 0 (stderr %q)", code, errb.String())
	}
	if out.Len() != 0 {
		t.Fatalf("stdout = %q, want empty", out.String())
	}
}

const testCatalog = `name: tool
description: A tool
kind: cli
recommended: "1.0"
versions:
  "1.0":
    source: apt
    package: tool
    bin: [tool]
`

// writeEnv builds a plugin dir with one catalog entry and an empty data dir.
func writeEnv(t *testing.T) func(string) string {
	t.Helper()
	root := t.TempDir()
	cat := filepath.Join(root, "plugin", "catalog")
	if err := os.MkdirAll(cat, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cat, "tool.yaml"), []byte(testCatalog), 0o644); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{
		"HOME":           filepath.Join(root, "home"),
		"MB_PLUGIN_DIR":  filepath.Join(root, "plugin"),
		"MB_PLUGIN_DATA": filepath.Join(root, "data"),
	}
	return func(k string) string { return env[k] }
}

func withComplete(base func(string) string, arg string) func(string) string {
	return func(k string) string {
		if k == "MB_COMPLETE" {
			return arg
		}
		return base(k)
	}
}

func TestNewService_FromEnv(t *testing.T) {
	t.Parallel()

	svc, err := newService(writeEnv(t))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := svc.Catalog["tool"]; !ok {
		t.Fatalf("catalog = %v, want tool", svc.Catalog)
	}
	if svc.Layout.Data == "" || svc.Runner == nil {
		t.Fatalf("service not wired: %+v", svc)
	}
	for _, missing := range []string{"MB_PLUGIN_DIR", "MB_PLUGIN_DATA", "HOME"} {
		base := writeEnv(t)
		_, err := newService(func(k string) string {
			if k == missing {
				return ""
			}
			return base(k)
		})
		if err == nil || !strings.Contains(err.Error(), missing) {
			t.Errorf("without %s: err = %v", missing, err)
		}
	}
}

func TestRun_ListInstalledInfo(t *testing.T) {
	t.Parallel()

	env := writeEnv(t)
	var out, errb bytes.Buffer
	if code := run(context.Background(), []string{"list"}, env, &out, &errb); code != 0 {
		t.Fatalf("list code = %d, stderr %q", code, errb.String())
	}
	if !strings.Contains(out.String(), "tool") {
		t.Fatalf("list = %q", out.String())
	}
	out.Reset()
	if code := run(context.Background(), []string{"installed"}, env, &out, &errb); code != 0 || out.String() != "No software installed.\n" {
		t.Fatalf("installed code = %d out %q", code, out.String())
	}
	out.Reset()
	if code := run(context.Background(), []string{"info", "tool"}, env, &out, &errb); code != 0 || !strings.Contains(out.String(), "A tool") {
		t.Fatalf("info code = %d out %q", code, out.String())
	}
	out.Reset()
	errb.Reset()
	if code := run(context.Background(), []string{"info", "../x"}, env, &out, &errb); code != 1 || out.Len() != 0 {
		t.Fatalf("info ../x code = %d out %q", code, out.String())
	}
}

func TestRun_CompletionCandidates(t *testing.T) {
	t.Parallel()

	base := writeEnv(t)
	cases := []struct {
		name string
		args []string
		want string
	}{
		{"install", []string{"install"}, "tool\n"},
		{"info", []string{"info"}, "tool\n"},
		{"update", []string{"update"}, "tool\n"},
		{"remove lists installed, none yet", []string{"remove"}, ""},
		{"second positional", []string{"info", "tool"}, ""},
		{"unknown command", []string{"nope"}, ""},
		{"no command", nil, ""},
		{"list takes no argument", []string{"list"}, ""},
	}
	for _, c := range cases {
		var out, errb bytes.Buffer
		code := run(context.Background(), c.args, withComplete(base, "software"), &out, &errb)
		if code != 0 || out.String() != c.want || errb.Len() != 0 {
			t.Errorf("%s: code %d out %q err %q, want %q", c.name, code, out.String(), errb.String(), c.want)
		}
	}
	// A broken environment still exits 0 with nothing printed.
	var out, errb bytes.Buffer
	broken := func(k string) string {
		if k == "MB_COMPLETE" {
			return "software"
		}
		return ""
	}
	if code := run(context.Background(), []string{"install"}, broken, &out, &errb); code != 0 || out.Len() != 0 || errb.Len() != 0 {
		t.Errorf("broken env: code %d out %q err %q", code, out.String(), errb.String())
	}
}

// breakCatalog makes the catalog invalid: the file name differs from its name.
func breakCatalog(t *testing.T, env func(string) string) {
	t.Helper()
	p := filepath.Join(env("MB_PLUGIN_DIR"), "catalog", "tool.yaml")
	if err := os.WriteFile(p, []byte("name: other\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func seedState(t *testing.T, env func(string) string) {
	t.Helper()
	l, err := store.NewLayout(env)
	if err != nil {
		t.Fatal(err)
	}
	st := store.State{Records: map[string]store.Record{"tool": {Name: "tool", Version: "1.0", Scope: "user", Source: "apt"}}}
	if err := l.SaveState(st); err != nil {
		t.Fatal(err)
	}
}

func TestRun_InstalledDegradesOnBadCatalog(t *testing.T) {
	t.Parallel()
	env := writeEnv(t)
	seedState(t, env)
	breakCatalog(t, env)
	var out, errb bytes.Buffer
	if code := run(context.Background(), []string{"installed"}, env, &out, &errb); code != 0 {
		t.Fatalf("code = %d, stderr %q", code, errb.String())
	}
	if !strings.Contains(out.String(), "tool") || strings.Contains(out.String(), "not in catalog") {
		t.Errorf("stdout = %q, want the row without catalog notes", out.String())
	}
	if !strings.HasPrefix(errb.String(), "catalog unavailable: ") {
		t.Errorf("stderr = %q", errb.String())
	}
}

func TestRun_ListAndInfoFailOnBadCatalog(t *testing.T) {
	t.Parallel()
	for _, args := range [][]string{{"list"}, {"info", "tool"}} {
		env := writeEnv(t)
		breakCatalog(t, env)
		var out, errb bytes.Buffer
		if code := run(context.Background(), args, env, &out, &errb); code != 1 || out.Len() != 0 {
			t.Errorf("%v: code %d out %q", args, code, out.String())
		}
	}
}

func TestRun_WriteCommandsAreWired(t *testing.T) {
	t.Parallel()

	env := writeEnv(t)
	var out, errb bytes.Buffer
	if code := run(context.Background(), []string{"update"}, env, &out, &errb); code != 0 || out.String() != "No software installed.\n" {
		t.Fatalf("update code = %d out %q err %q", code, out.String(), errb.String())
	}
	for _, args := range [][]string{{"remove", "tool"}, {"install"}} {
		out.Reset()
		if code := run(context.Background(), args, env, &out, &errb); code != 1 || out.Len() != 0 {
			t.Fatalf("%v: code = %d out %q", args, code, out.String())
		}
	}
	for _, name := range []string{"install", "update", "remove"} {
		h := registry(env, &out, &errb)[name]
		if err := h(context.Background(), []string{"../x"}); err == nil || err.Error() == "not implemented" {
			t.Fatalf("%s: err = %v", name, err)
		}
	}
}

type fixedRunner string

func (r fixedRunner) Run(context.Context, verify.Cmd) (string, error) { return string(r), nil }

func TestHostOS(t *testing.T) {
	t.Parallel()
	read := func(string) ([]byte, error) {
		return []byte("PRETTY_NAME=\"Ubuntu 24.04.5 LTS\"\nVERSION_ID=\"24.04\"\nID=ubuntu\nID_LIKE=debian\n"), nil
	}
	if n, v := hostOS("linux", read, nil); n != "ubuntu" || v != "24.04" {
		t.Errorf("linux = %q %q", n, v)
	}
	if n, v := hostOS("darwin", nil, fixedRunner("14.7.1\n")); n != "macos" || v != "14.7.1" {
		t.Errorf("darwin = %q %q", n, v)
	}
}
