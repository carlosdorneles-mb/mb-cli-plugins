package commands

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"software/internal/catalog"
	"software/internal/store"
)

func infoOf(t *testing.T, f *fixture, color bool) string {
	t.Helper()
	f.out.Reset()
	e := f.env()
	e.Color = color
	if err := Info(context.Background(), e, []string{"tool"}); err != nil {
		t.Fatal(err)
	}
	return f.out.String()
}

func TestInfo_StatusInstalledAndNextStep(t *testing.T) {
	t.Parallel()
	both := map[string]catalog.Version{"1": ver(plat), "2": ver(plat)}
	for _, c := range []struct {
		name     string
		versions map[string]catalog.Version
		rec      *store.Record
		want     []string
		next     string
	}{
		{"not installed", both, nil, []string{"Status:       not installed\n", "Installed:    -\n"}, "Install:      mb software install tool\n"},
		{"current", both, &store.Record{Name: "tool", Version: "2"}, []string{"Status:       ok\n", "Installed:    2\n", "recommended, installed\n"}, ""},
		{"outdated", both, &store.Record{Name: "tool", Version: "1"}, []string{"Status:       update available\n"}, "Update:       mb software update tool\n"},
		{"ahead", map[string]catalog.Version{"2": ver(plat), "3": ver(plat)}, &store.Record{Name: "tool", Version: "3"}, []string{"Status:       downgrade available\n"}, "Downgrade:    mb software update tool\n"},
		{"pinned", both, &store.Record{Name: "tool", Version: "1", Pinned: true}, []string{"Status:       ok, pinned\n", "Installed:    1\n"}, ""},
		{"pinned and gone", both, &store.Record{Name: "tool", Version: "0", Pinned: true}, []string{"Status:       version not in catalog, pinned\n"}, "Update:       mb software update --force tool\n"},
		{"unavailable", map[string]catalog.Version{"2": ver("darwin/arm64")}, nil, []string{"Status:       unavailable\n"}, ""},
	} {
		var recs []store.Record
		if c.rec != nil {
			recs = append(recs, *c.rec)
		}
		f := newFixture(t, map[string]catalog.Software{"tool": sw("tool", "cli", "user", "2", c.versions)}, recs...)
		got := infoOf(t, f, false)
		for _, w := range append(c.want, "Name:         tool\n", c.next) {
			if !strings.Contains(got, w) {
				t.Errorf("%s: want %q in:\n%s", c.name, w, got)
			}
		}
		if c.next == "" && strings.Contains(got, "mb software") {
			t.Errorf("%s: unexpected next step in:\n%s", c.name, got)
		}
	}
}

func TestInfo_ColorOnlyStyles(t *testing.T) {
	t.Parallel()
	bad := ver(plat)
	bad.Revoked = true
	f := newFixture(t, map[string]catalog.Software{"tool": sw("tool", "cli", "user", "2",
		map[string]catalog.Version{"1": bad, "2": ver(plat), "3": ver("darwin/arm64")})},
		store.Record{Name: "tool", Version: "2"})
	plain, colored := infoOf(t, f, false), infoOf(t, f, true)
	if strings.Contains(plain, "\x1b") {
		t.Errorf("escape without color: %q", plain)
	}
	for _, w := range []string{
		ansiBold + "tool" + ansiReset + "  2\n",
		ansiGreen + "ok" + ansiReset,
		ansiGreen + "recommended" + ansiReset + ", " + ansiGreen + "installed" + ansiReset,
		ansiRed + "revoked" + ansiReset,
		ansiDim + "has no download for linux/amd64" + ansiReset,
	} {
		if !strings.Contains(colored, w) {
			t.Errorf("want %q in:\n%q", w, colored)
		}
	}
	// Only the heading differs; from Status on the text is the same.
	from := func(s string) string { return s[strings.Index(s, "Status:"):] }
	if got := regexp.MustCompile("\x1b\\[[0-9]*m").ReplaceAllString(colored, ""); from(got) != from(plain) {
		t.Errorf("color changed the text:\n%s\nwant\n%s", got, plain)
	}
}

func TestListAndInfo_InstalledOutside(t *testing.T) {
	t.Parallel()
	v := ver(plat)
	a := v.Artifacts[plat]
	a.Bin = []string{"tool"}
	v.Artifacts[plat] = a
	v.Verify = &catalog.Verify{Type: "command", Bin: "tool"}
	f := newFixture(t, map[string]catalog.Software{"tool": sw("tool", "cli", "user", "1", map[string]catalog.Version{"1": v})})
	bin := filepath.Join(t.TempDir(), "tool")
	if err := os.WriteFile(bin, nil, 0o755); err != nil {
		t.Fatal(err)
	}
	f.svc.LookPath = func(string) (string, error) { return bin, nil }
	f.runner.out = "tool 0.9.1\n"
	if got := statusOf(t, f, "tool"); got != "outdated, installed outside mb" {
		t.Errorf("status = %q", got)
	}
	if row := rowsByName(f.out.String())["tool"]; row[3] != "0.9.1" {
		t.Errorf("row = %v, want version 0.9.1", row)
	}
	if got := infoOf(t, f, true); !strings.Contains(got, ansiYellow+"outdated, installed outside mb"+ansiReset) {
		t.Errorf("info without the warning:\n%q", got)
	}
	got := infoOf(t, f, false)
	if !strings.Contains(got, "Installed:    0.9.1, outside mb ("+bin+")\n") || strings.Contains(got, "mb software install") {
		t.Errorf("info =\n%s", got)
	}
	f.runner.out = "tool 1.0\n"
	f.out.Reset()
	if got := statusOf(t, f, "tool"); got != "installed outside mb" {
		t.Errorf("current copy: status = %q", got)
	}
	f.runner.out = "tool 1.1\n"
	f.out.Reset()
	if got := statusOf(t, f, "tool"); got != "newer, installed outside mb" {
		t.Errorf("newer copy: status = %q", got)
	}
	if got := infoOf(t, f, true); !strings.Contains(got, "newer, installed outside mb\n") || strings.Contains(got, "mb software ") {
		t.Errorf("newer copy, want no color and no next step:\n%q", got)
	}
}

func TestCompareOutside(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		have, target string
		want         int
	}{
		{"1.8.1", "1.8.2", -1},
		{"2.9.0", "2.10.0", -1},
		{"2.8.14-20-g0dd55f83", "2.9.1", -1},
		{"4.98.0-245422", "4.99.0", -1},
		{"1:4.98.0", "4.99.0", -1},
		{"1.8.2", "1.8.2", 0},
		{"4.99.0-245822", "4.99.0", 0},
		{"1:4.99.0", "4.99.0", 0},
		{"2.9", "2.9.0", 0},
		{"2.9.0", "2.9", 0},
		{"", "1.0", 0},
		{"12.40.4", "11.119.3", 1},
		{"2.1.357", "2.1.352", 1},
	} {
		if got := catalog.CompareInstalled(c.have, c.target); got != c.want {
			t.Errorf("catalog.CompareInstalled(%q, %q) = %d, want %d", c.have, c.target, got, c.want)
		}
	}
}
