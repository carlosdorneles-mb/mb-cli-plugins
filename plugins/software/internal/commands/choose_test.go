package commands

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"software/internal/catalog"
	"software/internal/mbkit"
	"software/internal/store"
)

func TestMissingName_AsksWithTheRightOptions(t *testing.T) {
	t.Parallel()
	cat := map[string]catalog.Software{
		"have":  sw("have", "cli", "user", "1", map[string]catalog.Version{"1": ver(plat)}),
		"new":   sw("new", "cli", "user", "1", map[string]catalog.Version{"1": ver(plat)}),
		"other": sw("other", "cli", "user", "1", map[string]catalog.Version{"1": ver("darwin/arm64")}),
	}
	for _, c := range []struct {
		name string
		run  func(context.Context, Env, []string) error
		want []string
	}{
		{"info", Info, []string{"have", "new"}},
		{"install", Install, []string{"new"}},
		{"remove", Remove, []string{"have"}},
	} {
		f := newFixture(t, cat, store.Record{Name: "have", Version: "1"})
		e := f.env()
		var got []string
		e.Choose = func(_ context.Context, _ string, options []string) (string, error) {
			got = options
			return "", mbkit.ErrCanceled
		}
		e.ChooseMany = func(_ context.Context, _ string, options []string) ([]string, error) {
			got = options
			return nil, mbkit.ErrCanceled
		}
		if err := c.run(context.Background(), e, nil); !errors.Is(err, mbkit.ErrCanceled) {
			t.Errorf("%s: err = %v, want canceled", c.name, err)
		}
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: options = %v, want %v", c.name, got, c.want)
		}
		e.Choose = func(context.Context, string, []string) (string, error) { return "", mbkit.ErrNoTerminal }
		e.ChooseMany = func(context.Context, string, []string) ([]string, error) { return nil, mbkit.ErrNoTerminal }
		if err := c.run(context.Background(), e, nil); err == nil || !strings.Contains(err.Error(), "mb software "+c.name+" <software>") {
			t.Errorf("%s without a terminal: err = %v", c.name, err)
		}
	}
}

func TestInfo_ShowsTheChosenOne(t *testing.T) {
	t.Parallel()
	f := newFixture(t, map[string]catalog.Software{
		"tool": sw("tool", "cli", "user", "1", map[string]catalog.Version{"1": ver(plat)}),
	})
	e := f.env()
	e.Choose = func(context.Context, string, []string) (string, error) { return "tool", nil }
	if err := Info(context.Background(), e, nil); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(f.out.String(), "Name:         tool") {
		t.Errorf("out = %q", f.out.String())
	}
}

func TestRemove_NothingInstalledDoesNotAsk(t *testing.T) {
	t.Parallel()
	f := newFixture(t, nil)
	if err := Remove(context.Background(), f.env(), nil); err == nil || err.Error() != "no software to remove" {
		t.Errorf("err = %v", err)
	}
}
