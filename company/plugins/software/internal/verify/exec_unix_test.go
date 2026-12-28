//go:build unix

package verify

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"testing"

	"software/internal/catalog"
)

func TestExecRunner_NonZeroExit_NamesCommandAndFirstStderrLine(t *testing.T) {
	t.Parallel()
	out, err := ExecRunner{}.Run(context.Background(), Cmd{Name: "sh", Args: []string{"-c", "echo out; echo err1 >&2; echo err2 >&2; exit 3"}})
	if err == nil {
		t.Fatal("want error")
	}
	msg := err.Error()
	if !strings.Contains(msg, "sh") || !strings.Contains(msg, "err1") || strings.Contains(msg, "err2") {
		t.Fatalf("err = %q", msg)
	}
	var ee *exec.ExitError
	if !errors.As(err, &ee) || ee.ExitCode() != 3 {
		t.Fatalf("exit error not preserved: %v", err)
	}
	if strings.TrimSpace(out) != "out" {
		t.Fatalf("stdout = %q", out)
	}
}

func TestExecRunner_EmptyStderrFailure_StillNamesCommand(t *testing.T) {
	t.Parallel()
	_, err := ExecRunner{}.Run(context.Background(), Cmd{Name: "sh", Args: []string{"-c", "exit 4"}})
	if err == nil || !strings.HasPrefix(err.Error(), "sh: ") || !strings.Contains(err.Error(), "exit status 4") {
		t.Fatalf("err = %v", err)
	}
}

func TestExecRunner_MissingBinary_NamesCommand(t *testing.T) {
	t.Parallel()
	_, err := ExecRunner{}.Run(context.Background(), Cmd{Name: "definitely-not-a-real-binary-xyz"})
	if err == nil || !strings.Contains(err.Error(), "definitely-not-a-real-binary-xyz") || !errors.Is(err, exec.ErrNotFound) {
		t.Fatalf("err = %v", err)
	}
}

func TestExecRunner_RunBoth_ReturnsStderr(t *testing.T) {
	t.Parallel()
	stdout, stderr, err := ExecRunner{}.RunBoth(context.Background(), Cmd{Name: "sh", Args: []string{"-c", "echo tool 7.8.9 >&2"}})
	if err != nil || stdout != "" || strings.TrimSpace(stderr) != "tool 7.8.9" {
		t.Fatalf("stdout=%q stderr=%q err=%v", stdout, stderr, err)
	}
}

func TestCheck_Command_VersionOnStderr_ExecRunner(t *testing.T) {
	t.Parallel()
	v := catalog.Verify{Type: "command", Bin: "x", Args: []string{"-c", "echo tool 7.8.9 >&2"}}
	if err := Check(context.Background(), ExecRunner{}, v, Target{Bin: "sh"}, "", "", "7.8.9"); err != nil {
		t.Fatal(err)
	}
}

func TestExecRunner_Env_ReachesChildAndKeepsParentEnvironment(t *testing.T) {
	t.Setenv("MB_TEST_PARENT", "parent")
	out, err := ExecRunner{}.Run(context.Background(), Cmd{
		Name: "sh", Args: []string{"-c", "echo $MB_TEST_X-$MB_TEST_PARENT"}, Env: []string{"MB_TEST_X=extra"},
	})
	if err != nil || strings.TrimSpace(out) != "extra-parent" {
		t.Fatalf("out=%q err=%v", out, err)
	}
}
