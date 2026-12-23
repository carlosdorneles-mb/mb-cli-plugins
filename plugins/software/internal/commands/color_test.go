package commands

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"software/internal/catalog"
	"software/internal/store"
)

func TestList_Color(t *testing.T) {
	t.Parallel()
	versions := map[string]catalog.Version{"1": ver(plat), "2": ver(plat)}
	cat := map[string]catalog.Software{
		"current":  sw("current", "cli", "user", "2", versions),
		"missing":  sw("missing", "cli", "user", "2", versions),
		"outdated": sw("outdated", "cli", "user", "2", versions),
		"root":     sw("root", "app", "system", "2", versions),
	}
	f := newFixture(t, cat, store.Record{Name: "current", Version: "2"}, store.Record{Name: "outdated", Version: "1"})
	if err := List(context.Background(), f.env(), nil); err != nil {
		t.Fatal(err)
	}
	plain := f.out.String()
	f.out.Reset()
	e := f.env()
	e.Color = true
	if err := List(context.Background(), e, nil); err != nil {
		t.Fatal(err)
	}
	colored := f.out.String()

	if strings.Contains(plain, "\x1b") {
		t.Errorf("escape without color:\n%q", plain)
	}
	if got := regexp.MustCompile("\x1b\\[[0-9]*m").ReplaceAllString(colored, ""); got != plain {
		t.Errorf("color changed the text:\n%q\nwant\n%q", got, plain)
	}
	lines := strings.Split(colored, "\n")
	for i, want := range []string{
		ansiBold + "NAME",
		ansiGreen + "ok" + ansiReset,
		"",
		ansiYellow + "update available" + ansiReset,
		ansiYellow + "needs sudo" + ansiReset,
	} {
		if want == "" {
			if strings.Contains(lines[i], "\x1b") {
				t.Errorf("line %d = %q, want no color", i, lines[i])
			}
		} else if !strings.Contains(lines[i], want) {
			t.Errorf("line %d = %q, want %q", i, lines[i], want)
		}
	}
}

func TestColorEnabled_OnlyOnATerminal(t *testing.T) {
	t.Parallel()
	none := func(string) string { return "" }
	if ColorEnabled(none, &bytes.Buffer{}) {
		t.Error("color on a buffer")
	}
	file, err := os.Create(filepath.Join(t.TempDir(), "out"))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if ColorEnabled(none, file) {
		t.Error("color on a regular file")
	}
}

func TestHomepage_LinkInListAndLineInInfo(t *testing.T) {
	t.Parallel()
	tool := sw("tool", "cli", "user", "1", map[string]catalog.Version{"1": ver(plat)})
	tool.Homepage = "https://example.com"
	bare := sw("bare", "cli", "user", "1", map[string]catalog.Version{"1": ver(plat)})
	f := newFixture(t, map[string]catalog.Software{"tool": tool, "bare": bare})
	e := f.env()
	e.Links = true
	if err := List(context.Background(), e, nil); err != nil {
		t.Fatal(err)
	}
	want := "NAME  KIND  RECOMMENDED  INSTALLED  STATUS\n" +
		"bare  cli   1            -          not installed\n" +
		"\x1b]8;;https://example.com\x1b\\tool\x1b]8;;\x1b\\  cli   1            -          not installed\n"
	if got := f.out.String(); got != want {
		t.Errorf("list = %q\nwant %q", got, want)
	}
	f.out.Reset()
	if err := Info(context.Background(), f.env(), []string{"tool"}); err != nil {
		t.Fatal(err)
	}
	if got := f.out.String(); !strings.Contains(got, "Homepage:     https://example.com\n") {
		t.Errorf("info without the homepage:\n%s", got)
	}
}
