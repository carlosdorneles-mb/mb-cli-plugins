package dotenv

import (
	"slices"
	"strings"
	"testing"

	"vault/internal/vault"
)

func TestDotenv(t *testing.T) {
	t.Parallel()
	for data, want := range map[string]string{
		"A=1":                       "1",
		"A=1\r\n":                   "1",
		"A='x'\r\n":                 "x",
		"export A=1":                "1",
		"export\tA=1":               "1",
		"  A = 1  ":                 "1",
		"A=":                        "",
		"A=b=c==":                   "b=c==",
		"A=1 # note":                "1",
		"A=#1":                      "#1",
		"A=x#y":                     "x#y",
		"A= # note":                 "",
		"A='a # b' # note":          "a # b",
		`A='a\nb'`:                  `a\nb`,
		`A="a\nb\tc\"d\\e\$f\xg"`:   "a\nb\tc\"d\\e$f\\xg",
		`A="a # b"`:                 "a # b",
		"A=${X}":                    "${X}",
		`A="${X}"`:                  "${X}",
		"A=op://Dev/db/url":         "op://Dev/db/url",
		`A=\n`:                      `\n`,
		"# note\n\n  # more\nA=1\n": "1",
	} {
		got, err := Parse([]byte(data))
		if err != nil || !slices.Equal(got, []vault.Var{{Name: "A", Value: want}}) {
			t.Errorf("Parse(%q) = %q, %v; want %q", data, got, err, want)
		}
	}

	got, err := Parse([]byte("B=1\nA=2\nexport=3\nB=4\n"))
	want := []vault.Var{{Name: "B", Value: "1"}, {Name: "A", Value: "2"}, {Name: "export", Value: "3"}, {Name: "B", Value: "4"}}
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("Parse = %q, %v; want %q", got, err, want)
	}
	if got, err := Parse(nil); err != nil || len(got) != 0 {
		t.Errorf("Parse(nil) = %q, %v", got, err)
	}
}

func TestDotenvRefuses(t *testing.T) {
	t.Parallel()
	for _, bad := range []string{
		"zzvalue", "export zzvalue", "=zzvalue", "1zzvalue=x", "zz-value=x", "zz value=x", "MB_ZZVALUE=x",
		`A="zzvalue`, `A='zzvalue`, `A="zzvalue\"`, `A="x"zzvalue`, `A='x' zzvalue`,
		"A=op://$X/zzvalue", "A=zzvalue\x00", "A=zzvalue\xff", "zzvalue=\x00",
	} {
		got, err := Parse([]byte("OK=1\n\n" + bad + "\nLAST=1\n"))
		if err == nil || got != nil {
			t.Errorf("Parse accepted %q: %q", bad, got)
			continue
		}
		msg := strings.ToLower(err.Error())
		if !strings.Contains(msg, "line 3") || strings.Contains(msg, "zz") {
			t.Errorf("Parse(%q): error %q, want the line and no content", bad, err)
		}
	}
}
