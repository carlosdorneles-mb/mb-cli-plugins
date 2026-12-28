package commands

import (
	"context"
	"errors"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	"software/internal/catalog"
	"software/internal/mbkit"
	"software/internal/store"
)

// withSeveral has tool and other, both with helper as a companion, and alone,
// all of them installable for real. Those in broken fail on their hash.
func withSeveral(t *testing.T, broken ...string) *fixture {
	t.Helper()
	f := withHelper(t)
	base := f.svc.Catalog["tool"]
	for _, name := range []string{"tool", "helper", "other", "alone"} {
		s := base
		s.Name, s.Versions, s.Companions = name, map[string]catalog.Version{}, nil
		if name == "tool" || name == "other" {
			s.Companions = []string{"helper"}
		}
		for n, v := range base.Versions {
			art := v.Artifacts[plat]
			art.Bin = []string{name}
			if slices.Contains(broken, name) {
				art.SHA256 = strings.Repeat("0", 64)
			}
			v.Artifacts = map[catalog.Platform]catalog.Artifact{plat: art}
			s.Versions[n] = v
		}
		f.svc.Catalog[name] = s
	}
	return f
}

// picking answers the list with names and each question with yes, except the
// ones that contain a key of answers.
func (f *fixture) picking(vars map[string]string, answers map[string]error, names ...string) (Env, *[]string) {
	e, asked := f.withEnv(vars), &[]string{}
	e.ChooseMany = func(context.Context, string, []string) ([]string, error) { return names, nil }
	e.Confirm = func(_ context.Context, q string) error {
		*asked = append(*asked, q)
		for part, err := range answers {
			if strings.Contains(q, part) {
				return err
			}
		}
		return nil
	}
	return e, asked
}

func TestInstall_Several(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name    string
		broken  []string
		answers map[string]error
		pick    []string
		asked   int
		out     string
		fails   bool
	}{
		{
			name: "a shared companion is asked about and installed once", pick: []string{"other", "tool"}, asked: 1,
			out: "installed helper 2.0\ninstalled other 2.0\ninstalled tool 2.0\n\n3 installed\n",
		},
		{
			name: "a declined companion is not asked about again", pick: []string{"other", "tool"}, asked: 1,
			answers: map[string]error{"helper": mbkit.ErrDeclined},
			out:     "installed other 2.0\ninstalled tool 2.0\n\n2 installed\n",
		},
		{
			name: "a picked companion goes first, without a question", pick: []string{"tool", "helper"},
			out: "installed helper 2.0\ninstalled tool 2.0\n\n2 installed\n",
		},
		{
			name: "the others go on after a failure", pick: []string{"alone", "helper"}, broken: []string{"alone"}, fails: true,
			out: "installed helper 2.0\n\n1 installed, 1 failed\n",
		},
		{
			name: "a failed companion stops only who needs it", pick: []string{"tool", "alone"}, asked: 1, broken: []string{"helper"}, fails: true,
			out: "installed alone 2.0\n\n1 installed, 2 failed\n",
		},
	} {
		f := withSeveral(t, c.broken...)
		e, asked := f.picking(nil, c.answers, c.pick...)
		err := Install(context.Background(), e, nil)
		if errors.As(err, new(Reported)) != c.fails || (err != nil) != c.fails {
			t.Errorf("%s: err = %v", c.name, err)
		}
		if got := f.takeOut(); got != c.out || len(*asked) != c.asked {
			t.Errorf("%s: asked = %q, out =\n%s\nwant:\n%s", c.name, *asked, got, c.out)
		}
		if _, helper := f.records(t)["helper"]; helper && f.records(t)["helper"].Companion == slices.Contains(c.pick, "helper") {
			t.Errorf("%s: helper recorded as companion = %v", c.name, f.records(t)["helper"].Companion)
		}
	}
}

func TestInstall_SeveralChangesNothing(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		vars    map[string]string
		answers map[string]error
		want    string
	}{
		"version":  {vars: map[string]string{"MB_FLAG_VERSION": "1.0"}, want: "--version works with one"},
		"canceled": {answers: map[string]error{"helper": mbkit.ErrCanceled}, want: mbkit.ErrCanceled.Error()},
	} {
		f := withSeveral(t)
		e, _ := f.picking(c.vars, c.answers, "alone", "tool")
		if err := Install(context.Background(), e, nil); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err = %v", name, err)
		}
		if recs := f.records(t); len(recs) != 0 {
			t.Errorf("%s: records = %v", name, recs)
		}
	}
}

func TestRemove_Several(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name    string
		vars    map[string]string
		answers map[string]error
		pick    []string
		pkg     string // a software the plugin refuses to remove
		asked   []string
		out     string
		left    []string
		want    error
	}{
		{
			name: "one picked is confirmed by name", pick: []string{"alone"},
			asked: []string{"Remove alone?"},
			out:   "removed alone\n", left: []string{"helper", "other", "tool"},
		},
		{
			name: "declined", pick: []string{"alone", "tool"}, answers: map[string]error{"Remove alone, tool?": mbkit.ErrDeclined},
			asked: []string{"Remove alone, tool?"}, left: []string{"alone", "helper", "other", "tool"}, want: mbkit.ErrDeclined,
		},
		{
			name: "a companion another one uses stays", pick: []string{"alone", "tool"},
			asked: []string{"Remove alone, tool?"},
			out:   "removed alone\nremoved tool\n\n2 removed\n", left: []string{"helper", "other"},
		},
		{
			name: "a companion goes with the last ones that use it", pick: []string{"other", "tool"},
			asked: []string{"Remove other, tool?", "helper was installed along with other. Remove it too?"},
			out:   "removed other\nremoved tool\nremoved helper\n\n3 removed\n", left: []string{"alone"},
		},
		{
			name: "a picked companion goes last", pick: []string{"helper", "tool", "other"}, vars: map[string]string{"MB_YES": "1"},
			out: "removed tool\nremoved other\nremoved helper\n\n3 removed\n", left: []string{"alone"},
		},
		{
			name: "a failure keeps the companion", pick: []string{"alone", "other", "tool"}, pkg: "tool",
			asked: []string{"Remove alone, other, tool?", "helper was installed along with other. Remove it too?"},
			out:   "removed alone\nremoved other\n\n2 removed, 1 failed\n", left: []string{"helper", "tool"}, want: Reported{},
		},
	} {
		f := withSeveral(t)
		ctx := context.Background()
		for _, n := range []string{"tool", "other", "alone"} {
			if err := Install(ctx, f.withEnv(map[string]string{"MB_FLAG_WITH_COMPANIONS": "1", "MB_FLAG_YES": "1"}), []string{n}); err != nil {
				t.Fatal(err)
			}
		}
		if c.pkg != "" {
			st, err := f.svc.Layout.LoadState()
			if err != nil {
				t.Fatal(err)
			}
			st.Records[c.pkg] = store.Record{Name: c.pkg, Version: "2.0", Scope: "system", Format: "pkg"}
			if err := f.svc.Layout.SaveState(st); err != nil {
				t.Fatal(err)
			}
		}
		f.takeOut()
		e, asked := f.picking(c.vars, c.answers, c.pick...)
		err := Remove(ctx, e, nil)
		switch {
		case c.want == Reported{}:
			if !errors.As(err, new(Reported)) {
				t.Errorf("%s: err = %v", c.name, err)
			}
		case !errors.Is(err, c.want):
			t.Errorf("%s: err = %v", c.name, err)
		}
		if got := f.takeOut(); got != c.out {
			t.Errorf("%s: out =\n%s\nwant:\n%s", c.name, got, c.out)
		}
		if !slices.Equal(*asked, c.asked) {
			t.Errorf("%s: asked = %q", c.name, *asked)
		}
		if left := slices.Sorted(maps.Keys(f.records(t))); !reflect.DeepEqual(left, c.left) {
			t.Errorf("%s: left = %v, want %v", c.name, left, c.left)
		}
	}
}
