package executor

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

// openTerminal returns the two sides of a new pseudo-terminal: the keyboard and
// screen, and the one a command uses.
func openTerminal(t *testing.T) (master, slave *os.File) {
	t.Helper()
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Skip(err)
	}
	t.Cleanup(func() { master.Close() })
	var number, unlock int32
	for request, arg := range map[uintptr]*int32{syscall.TIOCSPTLCK: &unlock, syscall.TIOCGPTN: &number} {
		if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, master.Fd(), request, uintptr(unsafe.Pointer(arg))); errno != 0 {
			t.Fatal(errno)
		}
	}
	slave, err = os.OpenFile(fmt.Sprintf("/dev/pts/%d", number), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { slave.Close() })
	return master, slave
}

func TestExecAnswer(t *testing.T) {
	t.Parallel()
	for answer, want := range map[string]int{"0": 0, "1": 1, "130": 130} {
		w := newWorld(t)
		w.team(t, "dev", "env:\n  A: \"1\"\n")
		_, terminal := openTerminal(t)
		cmd := w.command([]string{"MB_NO_INTERACTIVE=0", "FAKE_ANSWER=" + answer}, "touch", "ran")
		cmd.Stdin, cmd.Stdout, cmd.Stderr = terminal, terminal, terminal
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
		_ = cmd.Run()
		if got := cmd.ProcessState.ExitCode(); got != want {
			t.Errorf("answer %s: code %d", answer, got)
		}
		if _, err := os.Stat(filepath.Join(w.work, "ran")); (err == nil) != (want == 0) {
			t.Errorf("answer %s: ran = %v", answer, err == nil)
		}
	}
}

// The command starts with the signals as the plugin got them.
func TestExecSignalState(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.global(t, "dev", "env: {}\n")
	show := []string{"grep", "-E", "^Sig(Blk|Ign)", "/proc/self/status"}
	direct := w.command(nil)
	direct.Path, direct.Args = "/usr/bin/env", append([]string{"env"}, show...)
	want, err := direct.Output()
	if err != nil {
		t.Fatal(err)
	}
	got, err := w.command(nil, show...).Output()
	if err != nil || !bytes.Equal(got, want) || !bytes.Contains(got, []byte("SigBlk")) {
		t.Errorf("signals = %q, %v; want %q", got, err, want)
	}
}

// Ctrl+C while op waits for the unlock, with the echo of the terminal off.
func TestExecOpCanceled(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"wait", "stubborn"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t)
			w.global(t, "dev", "env:\n  A: op://Dev/db/url\n")
			w.fakeOp(t, nil)
			keyboard, terminal := openTerminal(t)
			before := settings(t, terminal)
			cmd := w.command([]string{"MB_NO_INTERACTIVE=0", "FAKE_OP=" + mode}, "touch", "ran")
			cmd.Stdin, cmd.Stdout, cmd.Stderr = terminal, terminal, terminal
			cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			pid := 0
			for deadline := time.Now().Add(10 * time.Second); pid == 0 && time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
				data, _ := os.ReadFile(filepath.Join(w.op, "pid"))
				pid, _ = strconv.Atoi(strings.TrimSpace(string(data)))
			}
			if pid == 0 {
				_ = cmd.Process.Kill()
				_ = cmd.Wait()
				t.Fatal("op did not start")
			}
			if settings(t, terminal) == before {
				t.Error("the fake op did not change the terminal")
			}
			if _, err := keyboard.Write([]byte{3}); err != nil {
				t.Fatal(err)
			}
			_ = cmd.Wait()
			if got := cmd.ProcessState.ExitCode(); got != 130 {
				t.Errorf("code %d", got)
			}
			if err := syscall.Kill(pid, 0); !errors.Is(err, syscall.ESRCH) {
				t.Errorf("op stayed behind: %v", err)
				_ = syscall.Kill(pid, syscall.SIGKILL)
			}
			if settings(t, terminal) != before {
				t.Error("the terminal was not left as it was")
			}
			if _, err := os.Stat(filepath.Join(w.work, "ran")); err == nil {
				t.Error("the command ran")
			}
		})
	}
}

// op asks in the terminal when the input of the command is a pipe.
func TestExecOpAsksInTheTerminal(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.global(t, "dev", "env:\n  A: op://Dev/db/url\n")
	w.fakeOp(t, map[string]string{"op://Dev/db/url": "x"})
	keyboard, terminal := openTerminal(t)
	if _, err := keyboard.WriteString("typed\n"); err != nil {
		t.Fatal(err)
	}
	// A read that nobody answers would never end.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, "exec", "cat")
	cmd.Dir, cmd.Env = w.work, append(slices.Clone(w.env), "MB_NO_INTERACTIVE=0", "FAKE_OP=read")
	cmd.WaitDelay = 2 * time.Second
	cmd.Stdin, cmd.Stderr = strings.NewReader("first\nsecond\n"), terminal
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 2}
	if out, err := cmd.Output(); err != nil || string(out) != "first\nsecond\n" {
		t.Errorf("the command read %q, %v", out, err)
	}
	if line, err := os.ReadFile(filepath.Join(w.op, "line")); err != nil || string(line) != "typed\n" {
		t.Errorf("op read %q, %v", line, err)
	}
}

// screen collects what a terminal shows.
type screen struct {
	mu   sync.Mutex
	text strings.Builder
}

func watchScreen(master *os.File) *screen {
	s := &screen{}
	go func() {
		buf := make([]byte, 4096)
		for {
			n, err := master.Read(buf)
			s.mu.Lock()
			s.text.Write(buf[:n])
			s.mu.Unlock()
			if err != nil {
				return
			}
		}
	}()
	return s
}

func (s *screen) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.text.String()
}

func eventually(what func() bool) bool {
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if what() {
			return true
		}
	}
	return false
}

func TestExecShowsTheWaitForOp(t *testing.T) {
	t.Parallel()
	const waiting = "Waiting for 1Password..."
	start := func(t *testing.T, env ...string) (*world, *exec.Cmd, *os.File, *screen) {
		w := newWorld(t)
		w.global(t, "dev", "env:\n  A: op://Dev/db/url\n")
		w.fakeOp(t, map[string]string{"op://Dev/db/url": "x"})
		keyboard, terminal := openTerminal(t)
		s := watchScreen(keyboard)
		cmd := w.command(append(env, "MB_NO_INTERACTIVE=0"), "printf", `the end\n`)
		cmd.Stdin, cmd.Stdout, cmd.Stderr = terminal, terminal, terminal
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = cmd.Process.Kill() })
		return w, cmd, keyboard, s
	}
	t.Run("until op answers", func(t *testing.T) {
		t.Parallel()
		_, cmd, keyboard, s := start(t, "FAKE_OP=read")
		if !eventually(func() bool { return strings.Count(s.String(), waiting) > 2 }) {
			t.Errorf("screen = %q", s)
		}
		_, _ = keyboard.WriteString("go\n")
		if err := cmd.Wait(); err != nil {
			t.Error(err)
		}
		if !eventually(func() bool { return strings.HasSuffix(s.String(), "\r\x1b[Kthe end\r\n") }) {
			t.Errorf("the line was not erased: %q", s)
		}
	})
	t.Run("not over a password", func(t *testing.T) {
		t.Parallel()
		w, cmd, keyboard, s := start(t, "FAKE_OP=wait")
		if !eventually(func() bool { _, err := os.Stat(filepath.Join(w.op, "pid")); return err == nil }) {
			t.Fatal("op did not start")
		}
		// A frame may have been on its way when the echo went off.
		time.Sleep(200 * time.Millisecond)
		before := s.String()
		time.Sleep(400 * time.Millisecond)
		if after := s.String(); after != before {
			t.Errorf("drawn after the echo went off: %q", strings.TrimPrefix(after, before))
		}
		_, _ = keyboard.Write([]byte{3})
		_ = cmd.Wait()
	})
	t.Run("quiet", func(t *testing.T) {
		t.Parallel()
		_, cmd, keyboard, s := start(t, "FAKE_OP=read", "MB_QUIET=1")
		time.Sleep(500 * time.Millisecond)
		_, _ = keyboard.WriteString("go\n")
		if err := cmd.Wait(); err != nil || strings.Contains(s.String(), waiting) {
			t.Errorf("%v, screen = %q", err, s)
		}
	})
}

// Who stops the edit still learns where the text went.
func TestEditStopped(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.global(t, "dev", "env: {}\n")
	ready, log := filepath.Join(w.work, "ready"), filepath.Join(w.work, "mb.log")
	script := filepath.Join(w.work, "editor.sh")
	writeFile(t, script, `echo "env: {A: b}" > "$1"; touch `+ready+`; exec sleep 60`, 0o600)
	_, terminal := openTerminal(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, "edit", "dev")
	cmd.Dir, cmd.Env = w.work, append(slices.Clone(w.env), "MB_NO_INTERACTIVE=0", "EDITOR=sh "+script, "MB_LOG_FILE="+log)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = terminal, terminal, terminal
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
	cmd.WaitDelay = 2 * time.Second
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	for _, err := os.Stat(ready); err != nil && ctx.Err() == nil; _, err = os.Stat(ready) {
		time.Sleep(10 * time.Millisecond)
	}
	_ = cmd.Process.Signal(syscall.SIGTERM)
	_ = cmd.Wait()
	if got := cmd.ProcessState.ExitCode(); got != 130 {
		t.Errorf("code %d", got)
	}
	logged, _ := os.ReadFile(log)
	kept, _ := filepath.Glob(filepath.Join(w.data, "global", ".edit-*", "dev.yaml"))
	if len(kept) != 1 || !strings.Contains(string(logged), "canceled; your text is kept in "+kept[0]) {
		t.Errorf("logged %q, kept %q", logged, kept)
	}
}

func settings(t *testing.T, terminal *os.File) (s syscall.Termios) {
	t.Helper()
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, terminal.Fd(), syscall.TCGETS, uintptr(unsafe.Pointer(&s))); errno != 0 {
		t.Fatal(errno)
	}
	return s
}
