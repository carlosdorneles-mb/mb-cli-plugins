package commands

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"software/internal/catalog"
)

func revoke(f *fixture, version string, like string) {
	bad := f.svc.Catalog["tool"].Versions[like]
	bad.Revoked = true
	f.svc.Catalog["tool"].Versions[version] = bad
}

func TestRevoked_CopyFromOutside(t *testing.T) {
	t.Parallel()
	loose := func(have string) func(*testing.T) *fixture {
		return func(t *testing.T) *fixture {
			f, _ := withLoose(t, have) // prints have+".0"
			revoke(f, have, have)
			return f
		}
	}
	pkg := func(have, version string) func(*testing.T) *fixture {
		return func(t *testing.T) *fixture {
			f := withSystem(t, have)
			revoke(f, version, "2")
			return f
		}
	}
	unmanaged := func(t *testing.T) *fixture {
		f, path := withLoose(t, "3")
		revoke(f, "3", "3")
		f.svc.Layout.Bin = filepath.Join(filepath.Dir(path), "other")
		return f
	}
	for _, c := range []struct {
		name         string
		setup        func(*testing.T) *fixture
		status, next string
	}{
		{"loose, older", loose("1"), "outdated, installed outside mb, revoked", "Update:       mb software update tool\n"},
		{"loose, newer", loose("3"), "newer, installed outside mb, revoked", "Downgrade:    mb software update tool\n"},
		{"package, older", pkg("1-1", "1"), "outdated, installed outside mb, revoked", "Update:       mb software update tool\n"},
		{"package, newer", pkg("3-1", "3"), "newer, installed outside mb, revoked", "Downgrade:    mb software update tool\n"},
		{"package, same version, revoked revision", pkg("2-1", "2-1"), "installed outside mb, revoked", "Update:       mb software update tool\n"},
		{"not for mb to update", unmanaged, "newer, installed outside mb, revoked", ""},
	} {
		f := c.setup(t)
		out, err := listWith(t, f, "MB_FLAG_OUTDATED=1")
		if err != nil || !strings.Contains(out, c.status+"\n") {
			t.Errorf("%s: list --outdated = %q, %v; want %q", c.name, out, err, c.status)
		}
		if out, _ := listWith(t, f, "MB_OUTPUT=json"); !strings.Contains(out, `"outdated": true`) {
			t.Errorf("%s: list --json = %s", c.name, out)
		}
		got := infoOf(t, f, false)
		if !strings.Contains(got, c.status+"\n") || !strings.Contains(got, c.next) || c.next == "" && strings.Contains(got, "mb software") {
			t.Errorf("%s: info, want %q and %q:\n%s", c.name, c.status, c.next, got)
		}
		if got := infoOf(t, f, true); !strings.Contains(got, ansiRed+c.status+ansiReset) {
			t.Errorf("%s: info is not red: %q", c.name, got)
		}
	}
}

// The command info suggests has to work.
func TestRevoked_UpdateReplacesTheLooseCopy(t *testing.T) {
	t.Parallel()
	f, path := withLoose(t, "3")
	revoke(f, "3", "3")
	if err := Update(context.Background(), f.env(), []string{"tool"}); err != nil || !isLink(t, path) {
		t.Fatalf("update: %v, output %q", err, f.out.String())
	}
	if got := statusOf(t, f, "tool"); got != "ok" {
		t.Errorf("status = %q", got)
	}
}

func TestRemove_CopyFromOutside(t *testing.T) {
	t.Parallel()
	loose, path := withLoose(t, "1")
	other, otherPath := withLoose(t, "1")
	other.svc.Layout.Bin = filepath.Join(filepath.Dir(otherPath), "other")
	gone := withSystem(t, "")
	gone.svc.Catalog = map[string]catalog.Software{}
	for _, c := range []struct {
		name string
		f    *fixture
		want string
	}{
		{"loose", loose, "tool was installed outside mb (" + path + "); to remove it with mb, first run: mb software update tool"},
		{"elsewhere", other, "tool was installed outside mb (" + otherPath + "); remove it with the tool that installed it"},
		{"package", withSystem(t, "1-1"), "tool was installed outside mb (package tool); remove it with the tool that installed it"},
		{"absent", withSystem(t, ""), "tool is not installed"},
		{"not in the catalog", gone, "tool is not installed"},
	} {
		err := Remove(context.Background(), c.f.withEnv(map[string]string{"MB_YES": "1"}), []string{"tool"})
		if err == nil || err.Error() != c.want {
			t.Errorf("%s: err = %v, want %q", c.name, err, c.want)
		}
		if len(c.f.records(t)) != 0 {
			t.Errorf("%s: recorded", c.name)
		}
	}
}
