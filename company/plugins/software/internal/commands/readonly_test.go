package commands

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"software/internal/catalog"
	"software/internal/mbkit"
	"software/internal/store"
)

// withShared has the copy the software's own installer leaves: a file named
// after the version, in the folder of the catalog, and a link to it in Bin.
func withShared(t *testing.T, have string) *fixture {
	t.Helper()
	f, path := withLoose(t, have)
	entry := f.svc.Catalog["tool"]
	entry.VersionsDir = "~/.local/share/tool/versions"
	f.svc.Catalog["tool"] = entry
	dir := filepath.Join(f.svc.Layout.Share, "tool", "versions")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, have+".0.0")
	if err := os.Rename(path, file); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(file, path); err != nil {
		t.Fatal(err)
	}
	if len(f.svc.LooseFiles("tool")) != 1 {
		t.Fatal("the shared copy is not one this plugin would take over")
	}
	return f
}

// tree describes every file under the home of the fixture.
func tree(t *testing.T, f *fixture) map[string]string {
	t.Helper()
	files := map[string]string{}
	home := filepath.Dir(filepath.Dir(filepath.Dir(f.svc.Layout.Bin))) // <home>/.local/bin
	err := filepath.WalkDir(home, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		fi, err := d.Info()
		if err != nil {
			return err
		}
		files[p] = fmt.Sprint(fi.Mode(), fi.Size(), fi.ModTime().UnixNano())
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// The manifest declares list and info read_only, so neither may leave a trace.
func TestListAndInfo_ChangeNothing(t *testing.T) {
	t.Parallel()
	for _, have := range []string{"1", "2", "3"} {
		loose, _ := withLoose(t, have)
		for kind, f := range map[string]*fixture{"loose": loose, "shared": withShared(t, have), "package": withSystem(t, have)} {
			before := tree(t, f)
			for _, output := range []string{"text", "json"} {
				e := f.withEnv(map[string]string{"MB_OUTPUT": output})
				if err := List(context.Background(), e, nil); err != nil {
					t.Fatal(err)
				}
				if err := Info(context.Background(), e, []string{"tool"}); err != nil {
					t.Fatal(err)
				}
				if after := tree(t, f); !reflect.DeepEqual(before, after) {
					t.Errorf("%s at %s, %s: before %v\nafter %v", kind, have, output, before, after)
				}
			}
		}
	}
}

func infoJSON(t *testing.T, f *fixture) map[string]any {
	t.Helper()
	f.out.Reset()
	if err := Info(context.Background(), f.withEnv(map[string]string{"MB_OUTPUT": "json"}), []string{"tool"}); err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(f.out.Bytes(), &got); err != nil {
		t.Fatalf("%v in %s", err, f.out.String())
	}
	return got
}

func TestInfo_JSON(t *testing.T) {
	t.Parallel()
	bad := ver(plat)
	bad.Revoked = true
	cat := map[string]catalog.Software{"tool": sw("tool", "cli", "user", "2",
		map[string]catalog.Version{"1": bad, "2": ver(plat), "10": ver("darwin/arm64")})}
	row := func(v string, recommended, installed, revoked bool, unsupported any) map[string]any {
		return map[string]any{"version": v, "source": "github", "recommended": recommended, "installed": installed, "revoked": revoked, "unsupported": unsupported}
	}
	const noDownload = "has no download for linux/amd64"

	got := infoJSON(t, newFixture(t, cat, store.Record{Name: "tool", Version: "1"}))
	want := map[string]any{
		"name": "tool", "description": "tool tool", "kind": "cli", "homepage": nil, "recommended": "2", "version": "1",
		"installed_by": "mb", "location": nil, "pinned": false, "outdated": true, "hidden": false, "update_only": false,
		"status": "update available, revoked", "companions": []any{}, "scope": "user", "source": "github",
		"versions": []any{row("1", false, true, true, nil), row("2", true, false, false, nil), row("10", false, false, false, noDownload)},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("installed = %v\nwant %v", got, want)
	}

	got = infoJSON(t, newFixture(t, cat))
	if got["version"] != nil || got["installed_by"] != nil || got["status"] != "not installed" {
		t.Errorf("not installed = %v", got)
	}

	f, path := withLoose(t, "1")
	if got = infoJSON(t, f); got["installed_by"] != "outside" || got["location"] != path || got["version"] != "1.0" {
		t.Errorf("outside = %v", got)
	}
}

func TestInfo_JSONNeedsAName(t *testing.T) {
	t.Parallel()
	f := newFixture(t, map[string]catalog.Software{"tool": sw("tool", "cli", "user", "1", map[string]catalog.Version{"1": ver(plat)})})
	e := f.withEnv(map[string]string{"MB_OUTPUT": "json"})
	e.Choose = func(context.Context, string, []string) (string, error) {
		t.Error("asked")
		return "", mbkit.ErrCanceled
	}
	if err := Info(context.Background(), e, nil); err == nil || err.Error() != "missing software name; run: mb software info <software>" {
		t.Errorf("err = %v", err)
	}
}

// list does not record the copy, so info is where the person learns that update takes it.
func TestInfo_SuggestsUpdateForAnOutdatedLooseCopy(t *testing.T) {
	t.Parallel()
	for have, want := range map[string]bool{"1": true, "2": false, "3": false} {
		f, _ := withLoose(t, have)
		if got := infoOf(t, f, false); strings.Contains(got, "Update:       mb software update tool\n") != want {
			t.Errorf("at %s:\n%s", have, got)
		}
	}
}
