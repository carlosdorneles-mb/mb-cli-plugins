package verify

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"software/internal/catalog"
)

type fakeRunner struct {
	calls  []Cmd
	stdout string
	err    error
}

func (f *fakeRunner) Run(_ context.Context, c Cmd) (string, error) {
	f.calls = append(f.calls, c)
	return f.stdout, f.err
}

func TestCheck_Command_Match(t *testing.T) {
	t.Parallel()
	r := &fakeRunner{stdout: "tool version 1.2.3 (build 9)\n"}
	v := catalog.Verify{Type: "command", Bin: "tool"}
	if err := Check(context.Background(), r, v, Target{Bin: "/x/tool"}, "", "", "1.2.3"); err != nil {
		t.Fatal(err)
	}
	want := []Cmd{{Name: "/x/tool", Args: []string{"--version"}}}
	if !reflect.DeepEqual(r.calls, want) {
		t.Fatalf("calls = %+v, want %+v", r.calls, want)
	}
}

func TestCheck_Command_CustomArgs(t *testing.T) {
	t.Parallel()
	r := &fakeRunner{stdout: "v2.0.1\n"}
	v := catalog.Verify{Type: "command", Bin: "tool", Args: []string{"version", "-s"}}
	if err := Check(context.Background(), r, v, Target{Bin: "/x/tool"}, "", "", "2.0.1"); err != nil {
		t.Fatal(err)
	}
	if got := r.calls[0].Args; !reflect.DeepEqual(got, []string{"version", "-s"}) {
		t.Fatalf("args = %v", got)
	}
}

func TestCheck_Command_Mismatch(t *testing.T) {
	t.Parallel()
	r := &fakeRunner{stdout: "tool 1.2.4\n"}
	err := Check(context.Background(), r, catalog.Verify{Type: "command", Bin: "tool"}, Target{Bin: "/x/tool"}, "", "", "1.2.3")
	if err == nil || err.Error() != "version mismatch: installed 1.2.4, expected 1.2.3" {
		t.Fatalf("err = %v", err)
	}
}

func TestCheck_Command_VersionOnStderr(t *testing.T) {
	t.Parallel()
	r := &stderrRunner{stdout: "", stderr: "tool 3.4.5\n"}
	if err := Check(context.Background(), r, catalog.Verify{Type: "command", Bin: "tool"}, Target{Bin: "/x/tool"}, "", "", "3.4.5"); err != nil {
		t.Fatal(err)
	}
}

// stderrRunner mimics tools (java, ssh) that print the version to stderr; the
// runner contract joins stderr into the returned text only for these cases.
type stderrRunner struct{ stdout, stderr string }

func (s *stderrRunner) Run(context.Context, Cmd) (string, error) { return s.stdout, nil }
func (s *stderrRunner) RunBoth(context.Context, Cmd) (string, string, error) {
	return s.stdout, s.stderr, nil
}

func TestCheck_Dpkg_UsesDpkgDebF(t *testing.T) {
	t.Parallel()
	r := &fakeRunner{stdout: "1.2.3-1\n"}
	err := Check(context.Background(), r, catalog.Verify{Type: "dpkg"}, Target{Deb: "/tmp/a.deb"}, "", "pkg", "1.2.3-1")
	if err != nil {
		t.Fatal(err)
	}
	want := []Cmd{{Name: "dpkg-deb", Args: []string{"-f", "/tmp/a.deb", "Version"}}}
	if !reflect.DeepEqual(r.calls, want) {
		t.Fatalf("calls = %+v", r.calls)
	}
}

func TestCheck_Dpkg_Mismatch(t *testing.T) {
	t.Parallel()
	r := &fakeRunner{stdout: "1.2.4-1\n"}
	err := Check(context.Background(), r, catalog.Verify{Type: "dpkg"}, Target{Deb: "/tmp/a.deb"}, "", "pkg", "1.2.3-1")
	if err == nil || err.Error() != "version mismatch: installed 1.2.4-1, expected 1.2.3-1" {
		t.Fatalf("err = %v", err)
	}
}

func TestCheck_Brew_ParsesListVersions(t *testing.T) {
	t.Parallel()
	r := &fakeRunner{stdout: "jq 1.7.1\n"}
	if err := Check(context.Background(), r, catalog.Verify{Type: "brew"}, Target{}, "jq", "", "1.7.1"); err != nil {
		t.Fatal(err)
	}
	want := []Cmd{{Name: "brew", Args: []string{"list", "--versions", "jq"}}}
	if !reflect.DeepEqual(r.calls, want) {
		t.Fatalf("calls = %+v", r.calls)
	}
}

func TestCheck_Brew_NotInstalledIsError(t *testing.T) {
	t.Parallel()
	r := &fakeRunner{stdout: ""}
	err := Check(context.Background(), r, catalog.Verify{Type: "brew"}, Target{}, "jq", "", "1.7.1")
	if err == nil || !strings.Contains(err.Error(), "jq") {
		t.Fatalf("err = %v", err)
	}
}

func TestCheck_Plist_ReadsShortVersion(t *testing.T) {
	t.Parallel()
	r := &fakeRunner{stdout: "4.5.6\n"}
	if err := Check(context.Background(), r, catalog.Verify{Type: "plist"}, Target{App: "/Applications/X.app"}, "", "", "4.5.6"); err != nil {
		t.Fatal(err)
	}
	want := []Cmd{{Name: "defaults", Args: []string{"read", "/Applications/X.app/Contents/Info", "CFBundleShortVersionString"}}}
	if !reflect.DeepEqual(r.calls, want) {
		t.Fatalf("calls = %+v", r.calls)
	}
}

func TestCheck_NoVersionFoundIsError(t *testing.T) {
	t.Parallel()
	long := "no digits here\n" + strings.Repeat("x", 500)
	r := &fakeRunner{stdout: long}
	err := Check(context.Background(), r, catalog.Verify{Type: "command", Bin: "tool"}, Target{Bin: "/x/tool"}, "", "", "1.0.0")
	if err == nil || !strings.Contains(err.Error(), "no version found") {
		t.Fatalf("err = %v", err)
	}
	msg := err.Error()
	if strings.Contains(msg, "\n") {
		t.Fatalf("error must be single line: %q", msg)
	}
	if strings.Contains(msg, strings.Repeat("x", 201)) {
		t.Fatalf("excerpt not capped: %d chars", len(msg))
	}
	if !strings.Contains(msg, "no digits here") {
		t.Fatalf("excerpt missing: %q", msg)
	}
}

func TestCheck_RunnerError(t *testing.T) {
	t.Parallel()
	r := &fakeRunner{err: errors.New("boom")}
	err := Check(context.Background(), r, catalog.Verify{Type: "command", Bin: "tool"}, Target{Bin: "/x/tool"}, "", "", "1.0.0")
	if err == nil || !errors.Is(err, r.err) || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("err = %v", err)
	}
}

func TestCheck_UnknownTypeNeverRuns(t *testing.T) {
	t.Parallel()
	r := &fakeRunner{}
	err := Check(context.Background(), r, catalog.Verify{Type: "shell"}, Target{}, "", "", "1")
	if err == nil || !strings.Contains(err.Error(), "unknown verify type") || len(r.calls) != 0 {
		t.Fatalf("err = %v calls = %v", err, r.calls)
	}
}

func TestCheck_CommandWithoutBinIsError(t *testing.T) {
	t.Parallel()
	r := &fakeRunner{}
	err := Check(context.Background(), r, catalog.Verify{Type: "command"}, Target{}, "", "", "1")
	if err == nil || len(r.calls) != 0 {
		t.Fatalf("err = %v calls = %v", err, r.calls)
	}
}

func TestMatches_TrimsLeadingV(t *testing.T) {
	t.Parallel()
	cases := []struct {
		found, want string
		ok          bool
	}{
		{"v1.2.3", "1.2.3", true},
		{"1.2.3", "v1.2.3", true},
		{"1.2.3", "1.2.3", true},
		{"1.2.3", "1.2", false},
		{"1.2.30", "1.2.3", false},
		{"vv1.2.3", "1.2.3", false},
	}
	for _, c := range cases {
		if got := Matches(c.found, c.want); got != c.ok {
			t.Errorf("Matches(%q,%q)=%v want %v", c.found, c.want, got, c.ok)
		}
	}
}

func TestCheck_Dpkg_IgnoresThePackagerRevisionAndEpoch(t *testing.T) {
	t.Parallel()
	for found, ok := range map[string]bool{"1.2.3-245822": true, "6:1.2.3-1~noble1": true, "6:1.2.3": true, "6:1.2.4": false, "1.2.30": false, "1.2.3.1-1": false} {
		err := Check(context.Background(), &fakeRunner{stdout: found + "\n"}, catalog.Verify{Type: "dpkg"}, Target{Deb: "/tmp/a.deb"}, "", "pkg", "1.2.3")
		if (err == nil) != ok {
			t.Errorf("%s: err = %v", found, err)
		}
	}
}
