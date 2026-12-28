package installer

import (
	"context"
	"strings"
	"testing"

	"software/internal/verify"
)

// withPackage makes dpkg-query report pkg as installed at version.
func (f *fixture) withPackage(pkg, version string) {
	inner := f.runner.hook
	f.runner.hook = func(c verify.Cmd) (string, bool, error) {
		switch {
		case c.Name == "dpkg-query" && c.Args[len(c.Args)-1] == pkg:
			return "installed " + version, true, nil
		case c.Name == "dpkg" && c.Args[0] == "--compare-versions":
			return "", true, context.Canceled // not newer
		}
		return inner(c)
	}
}

func TestUpdate_TakesOverASystemPackage(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.addSystem("deb", "1.0.0", false)
	f.withPackage(sysPkgName, "0.9.0")

	res, err := f.svc.Update(context.Background(), "tool", false, UpdateHooks{TakeOver: SystemPackage{sysPkgName, "0.9.0"}})
	if err != nil || len(res) != 1 || !res[0].Changed || res[0].From != "0.9.0" || res[0].Version != "1.0.0" {
		t.Fatalf("update = %+v, %v", res, err)
	}
	if rec, ok := f.record(); !ok || rec.Version != "1.0.0" || !rec.Preexisting || rec.Package != sysPkgName {
		t.Fatalf("record = %+v", rec)
	}
	// Another update keeps the mark, and remove only forgets the package.
	if _, err := f.update("tool", true); err != nil {
		t.Fatal(err)
	}
	before := len(f.sudoCalls())
	out, err := f.remove("tool")
	if err != nil || out.Changed || out.Reason != "package "+sysPkgName+" left in place" {
		t.Fatalf("remove = %+v, %v", out, err)
	}
	if _, ok := f.record(); ok || len(f.sudoCalls()) != before {
		t.Errorf("record left = %v, sudo calls = %v", ok, f.sudoCalls())
	}
}

// The catalog may install the same .deb under the home, but a package that is
// on the system is updated there, now and later.
func TestUpdate_TakesOverAPackageOfScopeUser(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.addSystem("deb", "1.0.0", false)
	f.addSystem("deb", "1.1.0", false)
	f.sw.Scope, f.sw.Recommended = "user", "1.0.0"
	f.svc.Catalog["tool"] = f.sw
	f.withPackage(sysPkgName, "0.9.0")

	if _, err := f.svc.Update(context.Background(), "tool", false, UpdateHooks{TakeOver: SystemPackage{sysPkgName, "0.9.0"}}); err != nil {
		t.Fatal(err)
	}
	f.sw.Recommended = "1.1.0"
	f.svc.Catalog["tool"] = f.sw
	if _, err := f.update("tool", false); err != nil {
		t.Fatal(err)
	}
	if rec, _ := f.record(); rec.Version != "1.1.0" || rec.Scope != "system" || !rec.Preexisting {
		t.Errorf("record = %+v", rec)
	}
	for _, c := range f.sudoCalls() {
		if !strings.Contains(strings.Join(c.Args, " "), "apt-get install -y --no-remove /") {
			t.Errorf("args = %v", c.Args)
		}
	}
	if n := len(f.sudoCalls()); n != 2 {
		t.Errorf("sudo calls = %d, want 2", n)
	}
}

func TestUpdate_TakeOverRefusesAnotherPackage(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.addSystem("deb", "1.0.0", false)
	_, err := f.svc.Update(context.Background(), "tool", false, UpdateHooks{TakeOver: SystemPackage{"tool", "0.9.0"}})
	if err == nil || !strings.Contains(err.Error(), "is the package tool-pkg, not the installed tool") {
		t.Fatalf("err = %v", err)
	}
	f.assertNoSystemInstall()
}

func TestInstallSystem_MarksAPackageThatWasThere(t *testing.T) {
	t.Parallel()
	for _, there := range []bool{true, false} {
		f := newFixture(t)
		f.addSystem("deb", "1.0.0", false)
		if there {
			f.withPackage(sysPkgName, "0.9.0")
		}
		f.mustInstall(Request{Name: "tool"})
		if rec, _ := f.record(); rec.Preexisting != there {
			t.Errorf("there = %v: record = %+v", there, rec)
		}
	}
}

// apt moved the package first: an update only has to write that down.
func TestUpdate_PackageAlreadyMovedByApt(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.addSystem("deb", "1.0.0", false)
	f.addSystem("deb", "1.1.0", false)
	f.sw.Recommended = "1.0.0"
	f.svc.Catalog["tool"] = f.sw
	f.mustInstall(Request{Name: "tool"})
	hits, calls := f.hits.Load(), len(f.sudoCalls())

	f.sw.Recommended = "1.1.0"
	f.svc.Catalog["tool"] = f.sw
	f.withPackage(sysPkgName, "1:1.1.0-1")
	f.svc.CanSudo = func(context.Context) bool { return false }
	res, err := f.update("tool", false)
	if err != nil || len(res) != 1 || res[0].Changed || res[0].Reason != "the system has 1:1.1.0-1" {
		t.Fatalf("update = %+v, %v", res, err)
	}
	if rec, _ := f.record(); rec.Version != "1.1.0" || f.hits.Load() != hits || len(f.sudoCalls()) != calls {
		t.Errorf("record = %+v, downloads = %d, sudo calls = %v", rec, f.hits.Load()-hits, f.sudoCalls())
	}
}

// The record is at the recommended version, but apt went past it to a version
// that was revoked afterwards.
func TestUpdate_LeavesARevokedVersionThatAptInstalled(t *testing.T) {
	t.Parallel()
	for _, pinned := range []bool{false, true} {
		f := newFixture(t)
		f.addSystem("deb", "1.0.0", false)
		f.addSystem("deb", "1.1.0", false)
		f.sw.Recommended = "1.0.0"
		f.svc.Catalog["tool"] = f.sw
		f.mustInstall(Request{Name: "tool", Pin: pinned})
		f.withPackage(sysPkgName, "1:1.1.0-1")
		older := f.runner.hook
		f.runner.hook = func(c verify.Cmd) (string, bool, error) {
			if c.Name == "dpkg" && c.Args[0] == "--compare-versions" {
				return "", true, nil // newer
			}
			return older(c)
		}
		bad := f.sw.Versions["1.1.0"]
		bad.Revoked = true
		f.sw.Versions["1.1.0"] = bad
		calls := len(f.sudoCalls())

		res, err := f.update("tool", false)
		if err != nil || len(res) != 1 || !res[0].Changed || res[0].From != "1.1.0" || !strings.Contains(res[0].Reason, "1.1.0 was revoked") {
			t.Fatalf("pinned = %v: update = %+v, %v", pinned, res, err)
		}
		sudo := f.sudoCalls()[calls:]
		if len(sudo) != 1 || !strings.Contains(strings.Join(sudo[0].Args, " "), "--allow-downgrades") {
			t.Errorf("pinned = %v: sudo calls = %v", pinned, sudo)
		}
	}
}
