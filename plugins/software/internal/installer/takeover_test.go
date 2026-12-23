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
