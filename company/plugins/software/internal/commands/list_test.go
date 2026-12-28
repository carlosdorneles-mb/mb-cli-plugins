package commands

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"software/internal/catalog"
	"software/internal/mbkit"
	"software/internal/store"
)

// listFixture has one software in each situation the filters tell apart.
func listFixture(t *testing.T) *fixture {
	t.Helper()
	both := map[string]catalog.Version{"1": ver(plat), "2": ver(plat)}
	cat := map[string]catalog.Software{}
	for _, n := range []string{"behind", "current", "missing", "outside", "pinned"} {
		cat[n] = sw(n, "cli", "user", "2", both)
	}
	out := cat["outside"]
	out.Homepage = "https://example.com/?a=1&b=2"
	out.VersionCommand = []string{"outside", "--version"}
	cat["outside"] = out
	f := newFixture(t, cat,
		store.Record{Name: "behind", Version: "1"}, store.Record{Name: "current", Version: "2"},
		store.Record{Name: "pinned", Version: "1", Pinned: true})
	bin := filepath.Join(t.TempDir(), "outside")
	if err := os.WriteFile(bin, nil, 0o755); err != nil {
		t.Fatal(err)
	}
	f.svc.LookPath = func(n string) (string, error) {
		if n == "outside" {
			return bin, nil
		}
		return "", os.ErrNotExist
	}
	f.runner.out = "outside 1.5\n"
	return f
}

func listWith(t *testing.T, f *fixture, env ...string) (string, error) {
	t.Helper()
	return listChoosing(t, f, nil, env...)
}

func listChoosing(t *testing.T, f *fixture, choose func(options []string) (string, error), env ...string) (string, error) {
	t.Helper()
	f.out.Reset()
	e := f.env()
	e.Choose = func(_ context.Context, _ string, options []string) (string, error) { return choose(options) }
	e.Getenv = func(k string) string {
		for _, kv := range env {
			if name, v, _ := strings.Cut(kv, "="); name == k {
				return v
			}
		}
		return ""
	}
	err := List(context.Background(), e, nil)
	return f.out.String(), err
}

func TestList_FiltersInTextAndJSON(t *testing.T) {
	t.Parallel()
	f := listFixture(t)
	for flag, want := range map[string][]string{
		"MB_FLAG_NONE=1":      {"behind", "current", "missing", "outside", "pinned"},
		"MB_FLAG_INSTALLED=1": {"behind", "current", "outside", "pinned"},
		"MB_FLAG_MISSING=1":   {"missing"},
		"MB_FLAG_OUTDATED=1":  {"behind", "outside"},
	} {
		text, err := listWith(t, f, flag)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, l := range strings.Split(strings.TrimSpace(text), "\n")[1:] {
			got = append(got, strings.Fields(l)[0])
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: text = %v, want %v", flag, got, want)
		}
		out, err := listWith(t, f, flag, "MB_OUTPUT=json")
		if err != nil {
			t.Fatal(err)
		}
		var items []listItem
		if err := json.Unmarshal([]byte(out), &items); err != nil {
			t.Fatalf("%s: %v in %s", flag, err, out)
		}
		got = nil
		for _, i := range items {
			got = append(got, i.Name)
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: json = %v, want %v", flag, got, want)
		}
	}
}

func TestList_JSONFields(t *testing.T) {
	t.Parallel()
	f := listFixture(t)
	bin, _ := f.svc.LookPath("outside")
	out, err := listWith(t, f, "MB_OUTPUT=json")
	if err != nil {
		t.Fatal(err)
	}
	var items []map[string]any
	if err := json.Unmarshal([]byte(out), &items); err != nil {
		t.Fatal(err)
	}
	byName := map[string]map[string]any{}
	for _, i := range items {
		byName[i["name"].(string)] = i
	}
	for name, want := range map[string]map[string]any{
		"outside": {
			"name": "outside", "hidden": false, "update_only": false, "companions": []any{}, "description": "outside tool", "kind": "cli", "homepage": "https://example.com/?a=1&b=2",
			"recommended": "2", "version": "1.5", "installed_by": "outside", "location": bin,
			"pinned": false, "outdated": true, "status": "outdated, installed outside mb",
		},
		"missing": {
			"name": "missing", "hidden": false, "update_only": false, "companions": []any{}, "description": "missing tool", "kind": "cli", "homepage": nil,
			"recommended": "2", "version": nil, "installed_by": nil, "location": nil,
			"pinned": false, "outdated": false, "status": "not installed",
		},
	} {
		if !reflect.DeepEqual(byName[name], want) {
			t.Errorf("%s = %v\nwant %v", name, byName[name], want)
		}
	}
	if p := byName["pinned"]; p["pinned"] != true || p["installed_by"] != "mb" || p["outdated"] != false {
		t.Errorf("pinned = %v", p)
	}
}

func TestList_NothingLeft(t *testing.T) {
	t.Parallel()
	f := newFixture(t, map[string]catalog.Software{
		"tool": sw("tool", "cli", "user", "1", map[string]catalog.Version{"1": ver(plat)}),
	})
	for _, flag := range []string{"MB_FLAG_INSTALLED=1", "MB_FLAG_OUTDATED=1"} {
		text, err := listWith(t, f, flag)
		if err != nil || !strings.HasPrefix(text, "No ") {
			t.Errorf("%s: %q, %v", flag, text, err)
		}
		if out, err := listWith(t, f, flag, "MB_OUTPUT=json"); err != nil || out != "[]\n" {
			t.Errorf("%s json: %q, %v", flag, out, err)
		}
	}
}

func TestList_FiltersExcludeEachOther(t *testing.T) {
	t.Parallel()
	out, err := listWith(t, listFixture(t), "MB_FLAG_INSTALLED=1", "MB_FLAG_OUTDATED=1")
	if err == nil || out != "" || !strings.Contains(err.Error(), "cannot be used together") {
		t.Errorf("out = %q, err = %v", out, err)
	}
}

func TestList_FilterShowsTheChosenOne(t *testing.T) {
	t.Parallel()
	f := listFixture(t)
	var options []string
	out, err := listChoosing(t, f, func(o []string) (string, error) {
		options = o
		return o[0], nil
	}, "MB_FLAG_FILTER=1", "MB_FLAG_OUTDATED=1")
	if err != nil {
		t.Fatal(err)
	}
	if len(options) != 2 || !strings.HasPrefix(options[0], "behind ") || !strings.HasSuffix(options[1], "outdated, installed outside mb") {
		t.Errorf("options = %q, want the behind and outside lines", options)
	}
	if !strings.HasPrefix(out, "Name:         behind\n") {
		t.Errorf("out = %q, want the details of behind", out)
	}
	for _, c := range []struct {
		err  error
		want string
	}{{mbkit.ErrCanceled, mbkit.ErrCanceled.Error()}, {mbkit.ErrNoTerminal, "--filter needs a terminal"}} {
		out, err := listChoosing(t, f, func([]string) (string, error) { return "", c.err }, "MB_FLAG_FILTER=1")
		if err == nil || err.Error() != c.want || out != "" {
			t.Errorf("%v: out = %q, err = %v", c.err, out, err)
		}
	}
	if _, err := listWith(t, f, "MB_FLAG_FILTER=1", "MB_OUTPUT=json"); err == nil {
		t.Error("--filter with --json was accepted")
	}
}

func TestList_Kind(t *testing.T) {
	t.Parallel()
	one := map[string]catalog.Version{"1": ver(plat)}
	f := newFixture(t, map[string]catalog.Software{
		"tool":   sw("tool", "cli", "user", "1", one),
		"editor": sw("editor", "app", "user", "1", one),
	})
	out, err := listWith(t, f, "MB_FLAG_KIND=app", "MB_FLAG_MISSING=1")
	if err != nil || !strings.Contains(out, "editor") || strings.Contains(out, "tool") {
		t.Errorf("out = %q, err = %v, want only editor", out, err)
	}
	out, err = listWith(t, f, "MB_FLAG_KIND=app", "MB_FLAG_INSTALLED=1")
	if err != nil || out != "No software of kind app to show.\n" {
		t.Errorf("out = %q, err = %v", out, err)
	}
}
