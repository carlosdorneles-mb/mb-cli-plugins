package installer

import (
	"context"
	"strings"
	"testing"
)

func (f *fixture) limitUbuntu(version, constraint string) {
	v := f.sw.Versions[version]
	v.OS = map[string]string{"ubuntu": constraint}
	f.sw.Versions[version] = v
}

func TestInstall_FollowsTheSystemRelease(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.addVersion("1.0.0", true)
	f.addVersion("2.0.0", true)
	f.limitUbuntu("2.0.0", ">=24.04")
	f.sw.Recommended = "2.0.0"
	f.svc.Catalog["tool"] = f.sw
	f.svc.OS, f.svc.OSVersion = "ubuntu", "22.04"

	_, err := f.install(Request{Name: "tool", Version: "2.0.0", Pin: true})
	if err == nil || !strings.Contains(err.Error(), "tool 2.0.0 requires ubuntu >=24.04") {
		t.Fatalf("err = %v, want the ubuntu limit", err)
	}
	if n := f.hits.Load(); n != 0 {
		t.Fatalf("downloads = %d, want none for a refused version", n)
	}
	if res := f.mustInstall(Request{Name: "tool"}); res.Version != "1.0.0" {
		t.Fatalf("installed %s, want 1.0.0", res.Version)
	}
	// The same install follows the machine after a system upgrade.
	f.svc.OSVersion = "24.04"
	got, err := f.svc.Update(context.Background(), "tool", false, UpdateHooks{})
	if err != nil || len(got) != 1 || got[0].Version != "2.0.0" || !got[0].Changed {
		t.Fatalf("update = %+v, %v; want 2.0.0", got, err)
	}
}

func TestUpdate_NoVersionForThisMachine_Skips(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.addVersion("1.0.0", true)
	f.mustInstall(Request{Name: "tool"})
	f.limitUbuntu("1.0.0", ">=24.04")
	f.svc.OS, f.svc.OSVersion = "ubuntu", "22.04"

	got, err := f.svc.Update(context.Background(), "", false, UpdateHooks{})
	if err != nil || len(got) != 1 || !got[0].Skipped || got[0].Reason != "no version for this machine" {
		t.Fatalf("update = %+v, %v; want a skip", got, err)
	}
}
