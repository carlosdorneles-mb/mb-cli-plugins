package store

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func testLayout(t *testing.T) (Layout, string) {
	t.Helper()
	home := t.TempDir()
	env := map[string]string{"HOME": home, "MB_PLUGIN_DATA": filepath.Join(home, "data")}
	l, err := NewLayout(func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	return l, home
}

func mkVersion(t *testing.T, l Layout, name, version, rel string) string {
	t.Helper()
	dir, err := l.VersionDir(name, version)
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestNewLayout_RequiresHomeAndData(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		env  map[string]string
		ok   bool
	}{
		{"both", map[string]string{"HOME": "/h", "MB_PLUGIN_DATA": "/d"}, true},
		{"no home", map[string]string{"MB_PLUGIN_DATA": "/d"}, false},
		{"no data", map[string]string{"HOME": "/h"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			l, err := NewLayout(func(k string) string { return tt.env[k] })
			if (err == nil) != tt.ok {
				t.Fatalf("err = %v, want ok=%v", err, tt.ok)
			}
			if tt.ok {
				want := Layout{
					Opt: "/h/.local/opt", Bin: "/h/.local/bin", Apps: "/h/Applications",
					Desktop: "/h/.local/share/applications", Share: "/h/.local/share", Data: "/d",
				}
				if l != want {
					t.Fatalf("layout = %+v, want %+v", l, want)
				}
			}
		})
	}
}

func TestState_RoundTripMode0600(t *testing.T) {
	t.Parallel()
	l, _ := testLayout(t)
	empty, err := l.LoadState()
	if err != nil || len(empty.Records) != 0 {
		t.Fatalf("missing state: %+v, %v", empty, err)
	}
	in := State{Records: map[string]Record{
		"jq": {Name: "jq", Version: "1.7", Previous: "1.6", Scope: "user", Source: "catalog", Pinned: true,
			Links: []string{"/a"}, Desktop: []string{"/b"}, App: "/c"},
	}}
	if err := l.SaveState(in); err != nil {
		t.Fatal(err)
	}
	out, err := l.LoadState()
	if err != nil {
		t.Fatal(err)
	}
	r := out.Records["jq"]
	if r.Version != "1.7" || r.Previous != "1.6" || !r.Pinned || len(r.Links) != 1 || r.App != "/c" {
		t.Fatalf("round trip lost data: %+v", r)
	}
	fi, err := os.Stat(filepath.Join(l.Data, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("state mode = %o", fi.Mode().Perm())
	}
	di, _ := os.Stat(l.Data)
	if di.Mode().Perm() != 0o700 {
		t.Fatalf("data mode = %o", di.Mode().Perm())
	}
	entries, _ := os.ReadDir(l.Data)
	if len(entries) != 1 {
		t.Fatalf("temp file left behind: %v", entries)
	}
}

func TestLock_SecondLockFails(t *testing.T) {
	t.Parallel()
	l, _ := testLayout(t)
	unlock, err := l.Lock()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.Lock(); !errors.Is(err, ErrLocked) {
		t.Fatalf("second lock err = %v, want ErrLocked", err)
	}
	if ErrLocked.Error() != "another software command is running" {
		t.Fatalf("message = %q", ErrLocked)
	}
	unlock()
	unlock() // idempotent
	again, err := l.Lock()
	if err != nil {
		t.Fatalf("lock after unlock: %v", err)
	}
	again()
}

func TestActivate_SwapsSymlinkAtomically(t *testing.T) {
	t.Parallel()
	l, _ := testLayout(t)
	mkVersion(t, l, "jq", "1.6", "bin/jq")
	want := mkVersion(t, l, "jq", "1.7", "bin/jq")
	bins := []BinLink{{Name: "jq", Rel: "bin/jq"}}
	if err := l.Activate("jq", "1.6", bins); err != nil {
		t.Fatal(err)
	}
	if err := l.Activate("jq", "1.7", bins); err != nil {
		t.Fatal(err)
	}
	got, err := os.Readlink(filepath.Join(l.Bin, "jq"))
	if err != nil || got != want {
		t.Fatalf("link = %q, %v; want %q", got, err, want)
	}
	entries, _ := os.ReadDir(l.Bin)
	if len(entries) != 1 {
		t.Fatalf("temp symlink left behind: %v", entries)
	}
}

func TestActivate_RefusesForeignFile(t *testing.T) {
	t.Parallel()
	l, _ := testLayout(t)
	mkVersion(t, l, "jq", "1.7", "bin/jq")
	mkVersion(t, l, "jq", "1.7", "bin/jqx")
	if err := os.MkdirAll(l.Bin, 0o755); err != nil {
		t.Fatal(err)
	}
	foreign := filepath.Join(l.Bin, "jqx")
	if err := os.WriteFile(foreign, []byte("mine"), 0o755); err != nil {
		t.Fatal(err)
	}
	// The first bin is free; it must stay untouched when the second is refused.
	err := l.Activate("jq", "1.7", []BinLink{{"jq", "bin/jq"}, {"jqx", "bin/jqx"}})
	var fe *ForeignFileError
	if !errors.As(err, &fe) || fe.Path != foreign {
		t.Fatalf("err = %v, want ForeignFileError for %s", err, foreign)
	}
	if b, _ := os.ReadFile(foreign); string(b) != "mine" {
		t.Fatal("foreign file modified")
	}
	if _, err := os.Lstat(filepath.Join(l.Bin, "jq")); !os.IsNotExist(err) {
		t.Fatalf("earlier link was created: %v", err)
	}
}

func TestActivate_RefusesDirectory(t *testing.T) {
	t.Parallel()
	l, _ := testLayout(t)
	mkVersion(t, l, "jq", "1.7", "bin/jq")
	if err := os.MkdirAll(filepath.Join(l.Bin, "jq"), 0o755); err != nil {
		t.Fatal(err)
	}
	err := l.Activate("jq", "1.7", []BinLink{{"jq", "bin/jq"}})
	var fe *ForeignFileError
	if !errors.As(err, &fe) {
		t.Fatalf("err = %v, want ForeignFileError", err)
	}
}

func TestActivate_RefusesSymlinkPointingOutsideOpt(t *testing.T) {
	t.Parallel()
	l, home := testLayout(t)
	mkVersion(t, l, "jq", "1.7", "bin/jq")
	if err := os.MkdirAll(l.Bin, 0o755); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(l.Bin, "jq")
	outside := filepath.Join(home, "elsewhere")
	if err := os.Symlink(outside, dest); err != nil {
		t.Fatal(err)
	}
	err := l.Activate("jq", "1.7", []BinLink{{"jq", "bin/jq"}})
	var fe *ForeignFileError
	if !errors.As(err, &fe) {
		t.Fatalf("err = %v, want ForeignFileError", err)
	}
	if got, _ := os.Readlink(dest); got != outside {
		t.Fatalf("link changed to %q", got)
	}
}

func TestActivate_RefusesDotDotEscapeIntoOpt(t *testing.T) {
	t.Parallel()
	l, _ := testLayout(t)
	mkVersion(t, l, "jq", "1.7", "bin/jq")
	if err := os.MkdirAll(l.Bin, 0o755); err != nil {
		t.Fatal(err)
	}
	// Starts with Opt textually but cleans to a path outside it.
	dest := filepath.Join(l.Bin, "jq")
	if err := os.Symlink(l.Opt+"/../evil", dest); err != nil {
		t.Fatal(err)
	}
	var fe *ForeignFileError
	if err := l.Activate("jq", "1.7", []BinLink{{"jq", "bin/jq"}}); !errors.As(err, &fe) {
		t.Fatalf("err = %v, want ForeignFileError", err)
	}
}

func TestActivate_AcceptsRelativeLinkIntoOpt(t *testing.T) {
	t.Parallel()
	l, _ := testLayout(t)
	mkVersion(t, l, "jq", "1.7", "bin/jq")
	if err := os.MkdirAll(l.Bin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../opt/jq/1.6/bin/jq", filepath.Join(l.Bin, "jq")); err != nil {
		t.Fatal(err)
	}
	if err := l.Activate("jq", "1.7", []BinLink{{"jq", "bin/jq"}}); err != nil {
		t.Fatal(err)
	}
}

func TestActivate_RejectsBadInput(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, version string
		bins          []BinLink
	}{
		{"../x", "1.0", []BinLink{{"x", "bin/x"}}},
		{"x", "../1.0", []BinLink{{"x", "bin/x"}}},
		{"x", "1.0", []BinLink{{"../evil", "bin/x"}}},
		{"x", "1.0", []BinLink{{"a/b", "bin/x"}}},
		{"x", "1.0", []BinLink{{".", "bin/x"}}},
		{"x", "1.0", []BinLink{{"..", "bin/x"}}},
		{"x", "1.0", []BinLink{{"", "bin/x"}}},
		{"x", "1.0", []BinLink{{"x", ""}}},
		{"x", "1.0", []BinLink{{"x", "../../etc/passwd"}}},
		{"x", "1.0", []BinLink{{"x", "/etc/passwd"}}},
		{"x", "1.0", []BinLink{{"x", "bin/../../y"}}},
		{"x", "1.0", []BinLink{{"x", "bin/x"}, {"x", "bin/y"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name+"@"+tt.version, func(t *testing.T) {
			t.Parallel()
			l, home := testLayout(t)
			if err := l.Activate(tt.name, tt.version, tt.bins); err == nil {
				t.Fatal("want error")
			}
			if _, err := os.Lstat(l.Bin); !os.IsNotExist(err) {
				t.Fatalf("Bin touched: %v", err)
			}
			if _, err := os.Lstat(filepath.Join(home, "evil")); !os.IsNotExist(err) {
				t.Fatal("escaped Bin")
			}
		})
	}
}

func TestVersionDir_RejectsTraversal(t *testing.T) {
	t.Parallel()
	l, _ := testLayout(t)
	for _, c := range [][2]string{{"jq", "../x"}, {"jq", "a/b"}, {"jq", ""}, {"../jq", "1.0"}, {"a/b", "1.0"}, {"", "1.0"}} {
		if _, err := l.VersionDir(c[0], c[1]); err == nil {
			t.Errorf("VersionDir(%q, %q) = nil error", c[0], c[1])
		}
	}
	got, err := l.VersionDir("jq", "1.7")
	if err != nil || got != filepath.Join(l.Opt, "jq", "1.7") {
		t.Fatalf("VersionDir = %q, %v", got, err)
	}
}

func TestPrune_KeepsListedVersionsOnly(t *testing.T) {
	t.Parallel()
	l, _ := testLayout(t)
	for _, v := range []string{"1.0", "1.1", "1.2"} {
		mkVersion(t, l, "jq", v, "bin/jq")
	}
	other := mkVersion(t, l, "other", "9.9", "bin/o")
	staging := filepath.Join(l.Opt, "jq", ".staging-abc")
	if err := os.MkdirAll(staging, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := l.Prune("jq", "1.1", "1.2"); err != nil {
		t.Fatal(err)
	}
	entries, _ := os.ReadDir(filepath.Join(l.Opt, "jq"))
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	if len(names) != 3 || names[0] != ".staging-abc" || names[1] != "1.1" || names[2] != "1.2" {
		t.Fatalf("remaining = %v", names)
	}
	if _, err := os.Stat(other); err != nil {
		t.Fatalf("other software touched: %v", err)
	}
	if err := l.Prune("missing"); err != nil {
		t.Fatalf("prune of missing software: %v", err)
	}
	if err := l.Prune("../x"); err == nil {
		t.Fatal("prune accepted bad name")
	}
}

func TestRemoveAll(t *testing.T) {
	t.Parallel()
	l, _ := testLayout(t)
	mkVersion(t, l, "jq", "1.0", "bin/jq")
	keep := mkVersion(t, l, "other", "1.0", "bin/o")
	if err := l.RemoveAll("jq"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(l.Opt, "jq")); !os.IsNotExist(err) {
		t.Fatalf("jq still there: %v", err)
	}
	if _, err := os.Stat(keep); err != nil {
		t.Fatalf("other removed: %v", err)
	}
	for _, bad := range []string{"", ".", "..", "../other", "a/b"} {
		if err := l.RemoveAll(bad); err == nil {
			t.Errorf("RemoveAll(%q) = nil error", bad)
		}
	}
	if _, err := os.Stat(l.Opt); err != nil {
		t.Fatalf("Opt removed: %v", err)
	}
}

// The on-disk keys are a contract with every state file already written:
// files from before the json tags (Go field names) must still load, and new
// files use the lowercase keys.
func TestState_LowercaseKeysAndOldFilesLoad(t *testing.T) {
	t.Parallel()
	l, _ := testLayout(t)
	if err := os.MkdirAll(l.Data, 0o700); err != nil {
		t.Fatal(err)
	}
	old := `{"Records":{"jq":{"Name":"jq","Version":"1.8.2","Scope":"user","Source":"github","Links":["/x/jq"],"Pinned":true}}}`
	if err := os.WriteFile(filepath.Join(l.Data, "state.json"), []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := l.LoadState()
	if err != nil {
		t.Fatal(err)
	}
	rec := st.Records["jq"]
	if rec.Name != "jq" || rec.Version != "1.8.2" || !rec.Pinned || len(rec.Links) != 1 || rec.Source != "github" {
		t.Fatalf("old record = %+v", rec)
	}
	if err := l.SaveState(st); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(l.Data, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{`"records"`, `"name"`, `"version"`, `"scope"`, `"source"`, `"pinned"`, `"links"`} {
		if !strings.Contains(string(b), key) {
			t.Errorf("state file lacks key %s:\n%s", key, b)
		}
	}
	for _, key := range []string{`"Records"`, `"Name"`, `"Version"`, `"Previous"`, `"Desktop"`, `"App"`} {
		if strings.Contains(string(b), key) {
			t.Errorf("state file still has Go-style key %s:\n%s", key, b)
		}
	}
}
