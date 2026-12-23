// Package verify checks that what was installed is the version that was
// asked for. Its result decides whether an install is rolled back.
package verify

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"software/internal/catalog"
)

// Cmd is one process to run. Name and Args are passed to exec as-is; there is
// never a shell between them and the program. Env is added to the inherited
// environment, never a replacement for it.
type Cmd struct {
	Dir  string
	Env  []string
	Name string
	Args []string
	// WaitDelay bounds the wait for children that keep the output open after
	// the process ends or ctx is done. Zero waits for them, as an installer
	// needs.
	WaitDelay time.Duration
}

// Runner runs a command and returns its stdout.
type Runner interface {
	Run(ctx context.Context, c Cmd) (stdout string, err error)
}

// bothRunner lets Check fall back to stderr for tools that print their
// version there. It is optional so a Runner stays a one-method interface.
type bothRunner interface {
	RunBoth(ctx context.Context, c Cmd) (stdout, stderr string, err error)
}

// ExecRunner runs commands with os/exec.
type ExecRunner struct{}

// Run implements Runner.
func (e ExecRunner) Run(ctx context.Context, c Cmd) (string, error) {
	out, _, err := e.RunBoth(ctx, c)
	return out, err
}

// RunBoth implements bothRunner. On failure the error carries the command name
// and the first line of stderr only: stderr can be long, and the environment
// may hold secrets, so neither is echoed back whole.
func (ExecRunner) RunBoth(ctx context.Context, c Cmd) (string, string, error) {
	cmd := exec.CommandContext(ctx, c.Name, c.Args...)
	cmd.Dir = c.Dir
	cmd.WaitDelay = c.WaitDelay
	if len(c.Env) > 0 {
		cmd.Env = append(os.Environ(), c.Env...)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		first, _, _ := strings.Cut(strings.TrimSpace(stderr.String()), "\n")
		first = strings.TrimSpace(first)
		if first == "" {
			return stdout.String(), stderr.String(), fmt.Errorf("%s: %w", c.Name, err)
		}
		return stdout.String(), stderr.String(), fmt.Errorf("%s: %w: %s", c.Name, err, first)
	}
	return stdout.String(), stderr.String(), nil
}

// Target holds the paths Check may inspect: the extracted executable, the
// downloaded .deb and the copied .app.
type Target struct{ Bin, Deb, App string }

var versionRe = regexp.MustCompile(`\d+(\.\d+)+[\w.+~-]*`)

const excerptMax = 200

// Matches reports whether found equals want after dropping one leading "v".
func Matches(found, want string) bool {
	return strings.TrimPrefix(found, "v") == strings.TrimPrefix(want, "v")
}

// Check runs the fixed command for v.Type and compares the installed version
// with want. Only v.Args comes from the catalog; every program name and
// remaining argument is fixed here, so a catalog cannot run arbitrary tools.
func Check(ctx context.Context, r Runner, v catalog.Verify, t Target, formula, pkg, want string) error {
	var found string
	switch v.Type {
	case "command":
		if t.Bin == "" {
			return errors.New("verify command: no executable to run")
		}
		var err error
		if found, err = CommandVersion(ctx, r, Cmd{Name: t.Bin, Args: v.Args}); err != nil {
			return err
		}
	case "dpkg":
		out, err := r.Run(ctx, Cmd{Name: "dpkg-deb", Args: []string{"-f", t.Deb, "Version"}})
		if err != nil {
			return fmt.Errorf("verify version: %w", err)
		}
		if found = strings.TrimSpace(out); found == "" {
			return noVersion(out)
		}
		// Debian's epoch (6:8.12.2) only orders packages, and a catalog version
		// cannot carry one.
		if _, rest, ok := strings.Cut(found, ":"); ok {
			found = rest
		}
		// The revision a packager adds is not part of the vendor's version.
		if strings.HasPrefix(found, want+"-") {
			return nil
		}
	case "brew":
		out, err := r.Run(ctx, Cmd{Name: "brew", Args: []string{"list", "--versions", formula}})
		if err != nil {
			return fmt.Errorf("verify version: %w", err)
		}
		fields := strings.Fields(out)
		if len(fields) < 2 {
			return fmt.Errorf("brew formula %q is not installed: %w", formula, noVersion(out))
		}
		// brew lists every installed version; accept the wanted one if present.
		found = fields[1]
		for _, f := range fields[1:] {
			if Matches(f, want) {
				found = f
				break
			}
		}
	case "plist":
		var err error
		if found, err = AppVersion(ctx, r, t.App); err != nil {
			return err
		}
	default:
		return fmt.Errorf("unknown verify type %q", v.Type)
	}

	if !Matches(found, want) {
		return fmt.Errorf("version mismatch: installed %s, expected %s", found, want)
	}
	return nil
}

// CommandVersion runs c, with --version when it has no arguments, and returns
// the first version it prints.
func CommandVersion(ctx context.Context, r Runner, c Cmd) (string, error) {
	if len(c.Args) == 0 {
		c.Args = []string{"--version"}
	}
	out, errOut, err := runBoth(ctx, r, c)
	if err != nil {
		return "", fmt.Errorf("verify version: %w", err)
	}
	for _, s := range []string{out, errOut} {
		if found := versionRe.FindString(s); found != "" {
			return found, nil
		}
	}
	return "", noVersion(out + " " + errOut)
}

// AppVersion reads the version a macOS .app declares, without opening it.
func AppVersion(ctx context.Context, r Runner, app string) (string, error) {
	out, err := r.Run(ctx, Cmd{Name: "defaults", Args: []string{"read", app + "/Contents/Info", "CFBundleShortVersionString"}})
	if err != nil {
		return "", fmt.Errorf("verify version: %w", err)
	}
	if found := strings.TrimSpace(out); found != "" {
		return found, nil
	}
	return "", noVersion(out)
}

func runBoth(ctx context.Context, r Runner, c Cmd) (string, string, error) {
	if b, ok := r.(bothRunner); ok {
		return b.RunBoth(ctx, c)
	}
	out, err := r.Run(ctx, c)
	return out, "", err
}

// noVersion builds a one-line, length-capped excerpt so a verbose tool cannot
// flood the log and the cause is still visible.
func noVersion(out string) error {
	s := strings.Join(strings.Fields(out), " ")
	if len(s) > excerptMax {
		s = s[:excerptMax]
	}
	return fmt.Errorf("verify version: no version found in output: %q", s)
}
