package vault

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
)

const example = `description: Local development
account: my-company        # optional
env:
  DEBUG: "true"
  DATABASE_URL: op://Dev/staking-db/url
`

func TestParse(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		data string
		want File
	}{
		{"spec example", example, File{
			Description: "Local development",
			Account:     "my-company",
			Vars:        []Var{{"DEBUG", "true"}, {"DATABASE_URL", "op://Dev/staking-db/url"}},
		}},
		{"unquoted scalars keep the written text", "env:\n  DEBUG: true\n  PORT: 8080\n  RATIO: 1.50\n  EMPTY:\n", File{
			Vars: []Var{{"DEBUG", "true"}, {"PORT", "8080"}, {"RATIO", "1.50"}, {"EMPTY", ""}},
		}},
		{"empty file", "", File{}},
		{"unquoted null is the text written", "env:\n  A: ~\n  B: null\n", File{Vars: []Var{{"A", "~"}, {"B", "null"}}}},
		{"only comments", "# nothing yet\n", File{}},
		{"empty env", "description: x\nenv:\n", File{Description: "x"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := Parse([]byte(tt.data))
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("Parse = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestParseRefuses(t *testing.T) {
	t.Parallel()
	const marker = "zzvalue"
	tests := []struct {
		name, data, inError string
	}{
		{"unknown field", "secrets: zzvalue\n", "secrets"},
		{"repeated field", "account: a\naccount: zzvalue\n", "account"},
		{"repeated variable", "env:\n  A: zzvalue\n  A: zzvalue\n", "A"},
		{"reserved variable", "env:\n  MB_TOKEN: zzvalue\n", "MB_TOKEN"},
		{"bad variable name", "env:\n  1BAD: zzvalue\n", "invalid variable name at line 2"},
		{"map value", "env:\n  NESTED:\n    a: zzvalue\n", "NESTED"},
		{"list value", "env:\n  LIST: [zzvalue]\n", "LIST"},
		{"alias value", "env:\n  A: &a zzvalue\n  B: *a\n", "B"},
		{"NUL in value", "env:\n  NUL: \"zzvalue\\0\"\n", "NUL"},
		{"reference with a variable", "env:\n  REF: op://$ENV/zzvalue/y\n", "REF"},
		{"env not a map", "env: zzvalue\n", "env"},
		{"description not text", "description: [zzvalue]\n", "description"},
		{"account not text", "account: {a: zzvalue}\n", "account"},
		{"root not a map", "- zzvalue\n", "map"},
		{"second document", "env:\n  A: b\n---\nenv:\n  C: zzvalue\n", "document"},
		{"broken YAML", "env:\n  A: \"zzvalue\n", "line"},
		// The YAML library quotes the anchor name, which here is the value itself.
		{"value read as an alias", "env:\n  A: *zzvalue\n", "YAML"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, err := Parse([]byte(tt.data))
			if err == nil {
				t.Fatal("Parse accepted it")
			}
			if !strings.Contains(err.Error(), tt.inError) {
				t.Errorf("error %q does not name %q", err, tt.inError)
			}
			if strings.Contains(err.Error(), marker) {
				t.Errorf("error %q shows the value", err)
			}
		})
	}
}

func TestSetVarKeepsComments(t *testing.T) {
	t.Parallel()
	data := []byte(`# file comment
description: Local
env:
  # above A
  A: one # beside A
  B: two
  C: three
`)
	out, err := SetVar(data, "B", "changed")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"# file comment", "# above A", "# beside A"} {
		if !strings.Contains(string(out), want) {
			t.Errorf("lost %q:\n%s", want, out)
		}
	}
	f, err := Parse(out)
	if err != nil {
		t.Fatal(err)
	}
	want := []Var{{"A", "one"}, {"B", "changed"}, {"C", "three"}}
	if !reflect.DeepEqual(f.Vars, want) || f.Description != "Local" {
		t.Fatalf("got %+v", f)
	}

	out, err = SetVar(out, "A", "new")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), "# beside A") || !strings.Contains(string(out), "# above A") {
		t.Errorf("changing A lost its comments:\n%s", out)
	}
}

func TestSetVarRoundTrip(t *testing.T) {
	t.Parallel()
	values := []string{
		"", "plain", "a\nb", "a\nb\n", "\n", "  lead\nnext  ", "a\r\nb", "key: value", "# not a comment",
		"true", "null", "~", "8080", "<<", "*alias", "&anchor", "{a}", "[a]", "'", `"`, `back\slash`,
		"tab\there", "bell\a", " padded ", "-", "- x", "olá", strings.Repeat("long words ", 30),
	}
	starts := map[string][]byte{
		"new file":      nil,
		"comments only": []byte("# keep me\n"),
		"null document": []byte("---\n"),
		"null env":      []byte("env:\n"),
		"empty env":     []byte("env: {}\n"),
	}
	for name, data := range starts {
		for _, value := range values {
			out, err := SetVar(data, "V", value)
			if err != nil {
				t.Fatalf("%s %q: %v", name, value, err)
			}
			f, err := Parse(out)
			if err != nil {
				t.Fatalf("%s %q: %v\n%s", name, value, err, out)
			}
			if !reflect.DeepEqual(f.Vars, []Var{{"V", value}}) {
				t.Fatalf("%s: got %+v, want %q\n%s", name, f.Vars, value, out)
			}
			if name == "comments only" && !strings.Contains(string(out), "# keep me") {
				t.Fatalf("lost the comment:\n%s", out)
			}
		}
	}
}

func TestSetVarRefuses(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		data, name, value, inError string
	}{
		{"", "MB_X", "zzvalue", "MB_X"},
		{"", "a-b", "zzvalue", "invalid variable name"},
		{"", "A", "zzvalue\x00", "A"},
		{"", "A", "zzvalue\xff", "A"},
		{"", "A", "op://$X/zzvalue", "A"},
		{"other: zzvalue\n", "A", "b", "other"},
	} {
		out, err := SetVar([]byte(tt.data), tt.name, tt.value)
		if err == nil || out != nil {
			t.Fatalf("SetVar(%q, %q) accepted it", tt.data, tt.name)
		}
		if !strings.Contains(err.Error(), tt.inError) || strings.Contains(err.Error(), "zzvalue") {
			t.Errorf("error %q: want %q and no value", err, tt.inError)
		}
	}
}

func TestUnsetVar(t *testing.T) {
	t.Parallel()
	data := []byte("env:\n  A: one # beside A\n  B: two\n")
	out, err := UnsetVar(data, "B")
	if err != nil {
		t.Fatal(err)
	}
	f, err := Parse(out)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(f.Vars, []Var{{"A", "one"}}) || !strings.Contains(string(out), "# beside A") {
		t.Fatalf("got:\n%s", out)
	}

	for _, data := range [][]byte{nil, out, []byte("description: x\n")} {
		if _, err := UnsetVar(data, "MISSING"); !errors.Is(err, ErrNoVar) || !strings.Contains(err.Error(), "MISSING") {
			t.Errorf("UnsetVar(%q) error = %v, want ErrNoVar with the name", data, err)
		}
	}

	// Removing the last variable must leave a file that SetVar writes in block form again.
	out, err = UnsetVar(out, "A")
	if err != nil {
		t.Fatal(err)
	}
	out, err = SetVar(out, "C", "three")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), "\n  C: three\n") {
		t.Fatalf("got:\n%s", out)
	}
}

func TestValidName(t *testing.T) {
	t.Parallel()
	for name, want := range map[string]bool{
		"dev": true, "local-2": true, "0": true,
		"": false, "-dev": false, "Dev": false, "a_b": false, "a.b": false, "../a": false, "a/b": false, "a\n": false,
	} {
		if got := ValidName(name); got != want {
			t.Errorf("ValidName(%q) = %v, want %v", name, got, want)
		}
	}
}

func TestCheckVar(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"A", "_a", "a1_B", "MBX", "mb_x"} {
		if err := CheckVar(name, "$HOME and ${OTHER}"); err != nil {
			t.Errorf("CheckVar(%q) = %v", name, err)
		}
	}
	for _, name := range []string{"", "1A", "A-B", "A B", "A=B", "MB_", "MB_FLAG_X", "A\n"} {
		if err := CheckVar(name, "v"); err == nil {
			t.Errorf("CheckVar(%q) accepted it", name)
		}
	}
}

// The YAML library writes some hand-written block values back as other values.
func TestEditKeepsOtherBlockValues(t *testing.T) {
	t.Parallel()
	blocks := map[string]string{
		"leading blank line": "env:\n  A: |-\n\n    x\n  B: b\n",
		"folded with indent": "env:\n  A: >\n    a\n      more\n    c\n  B: b\n",
		"folded with a tab":  "env:\n  A: >2\n    a\n    \tb\n    c\n  B: b\n",
		"literal":            "env:\n  A: |\n    one\n    two\n  B: b\n",
		"keep newlines":      "env:\n  A: |+\n    one\n\n  B: b\n",
		"folded one line":    "env:\n  A: >-\n    one\n    two\n  B: b\n",
		"description":        "description: |-\n\n  x\nenv:\n  A: a\n  B: b\n",
		"account":            "account: >\n  a\n    more\n  c\nenv:\n  A: a\n  B: b\n",
	}
	edits := map[string]struct {
		edit func([]byte) ([]byte, error)
		want func([]Var) []Var
	}{
		"set": {
			func(data []byte) ([]byte, error) { return SetVar(data, "B", "changed") },
			func(v []Var) []Var { return []Var{v[0], {"B", "changed"}} },
		},
		"unset": {
			func(data []byte) ([]byte, error) { return UnsetVar(data, "B") },
			func(v []Var) []Var { return v[:1] },
		},
	}
	for block, data := range blocks {
		for name, e := range edits {
			want, err := Parse([]byte(data))
			if err != nil {
				t.Fatalf("%s: %v", block, err)
			}
			want.Vars = e.want(want.Vars)
			out, err := e.edit([]byte(data))
			if err != nil {
				t.Errorf("%s, %s: %v", block, name, err)
				continue
			}
			got, err := Parse(out)
			if err != nil || !reflect.DeepEqual(got, want) {
				t.Errorf("%s, %s: got %+v (%v), want %+v\n%s", block, name, got, err, want, out)
			}
		}
	}
}

func TestEditKeepsEveryOtherVariable(t *testing.T) {
	t.Parallel()
	data := []byte("env:\n  PLAIN: one two\n  SINGLE: 'it''s'\n  DOUBLE: \"a\\tb\"\n  MULTI: first\n    second\n" +
		"  LITERAL: |2\n      indented\n    not\n  FOLDED: >\n\n    x\n\n    y\n  NULLISH: ~\n  BOOL: yes\n  EMPTY:\n  REF: op://v/i/f\n  LAST: z\n")
	original, err := Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	for i, v := range original.Vars {
		for name, value := range map[string]string{"set": "new", "set lines": "\nnew\n  more"} {
			out, err := SetVar(data, v.Name, value)
			if err != nil {
				t.Fatalf("%s %s: %v", name, v.Name, err)
			}
			want := slices.Clone(original.Vars)
			want[i].Value = value
			if got, err := Parse(out); err != nil || !slices.Equal(got.Vars, want) {
				t.Errorf("%s %s: got %+v (%v)\n%s", name, v.Name, got.Vars, err, out)
			}
		}
		out, err := UnsetVar(data, v.Name)
		if err != nil {
			t.Fatalf("unset %s: %v", v.Name, err)
		}
		want := slices.Delete(slices.Clone(original.Vars), i, i+1)
		if got, err := Parse(out); err != nil || !slices.Equal(got.Vars, want) {
			t.Errorf("unset %s: got %+v (%v)\n%s", v.Name, got.Vars, err, out)
		}
	}
}

func TestWriteRefusesAnotherFile(t *testing.T) {
	t.Parallel()
	doc, f, err := parse([]byte("env:\n  A: zzvalue\n"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := write(doc, nil, f); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]File{
		"value":       {Vars: []Var{{"A", "other"}}},
		"variables":   {},
		"description": {Description: "x", Vars: f.Vars},
		"account":     {Account: "x", Vars: f.Vars},
	} {
		out, err := write(doc, nil, want)
		if err == nil || out != nil || strings.Contains(err.Error(), "zzvalue") {
			t.Errorf("%s: write = %q, %v, want a refusal without values", name, out, err)
		}
	}
}

func TestErrorsHideInvalidNames(t *testing.T) {
	t.Parallel()
	const hint = "type the name and the value as two words"
	parseErr := func(data string) func() error {
		return func() error { _, err := Parse([]byte(data)); return err }
	}
	set := func(name string) func() error {
		return func() error { _, err := SetVar(nil, name, ""); return err }
	}
	unset := func(name string) func() error {
		return func() error { _, err := UnsetVar([]byte("env:\n  A: a\n"), name); return err }
	}
	tests := []struct {
		name string
		call func() error
		want string
	}{
		{"set NAME=value", set("API_TOKEN=zzsecret"), `invalid variable name "API_TOKEN...": ` + hint},
		{"set NAME:value", set("API_TOKEN:zzsecret"), `invalid variable name "API_TOKEN..."`},
		{"set other", set("zz-secret=x"), "invalid variable name"},
		{"set value only", set("=zzsecret"), "invalid variable name"},
		{"set reserved", set("MB_TOKEN"), "variable MB_TOKEN: names starting with MB_ are reserved"},
		{"check NAME=value", func() error { return CheckVar("API_TOKEN=zzsecret", "") }, `invalid variable name "API_TOKEN..."`},
		{"unset NAME=value", unset("API_TOKEN=zzsecret"), `invalid variable name "API_TOKEN..."`},
		{"unset other", unset("zz secret"), "invalid variable name"},
		{"unset absent", unset("B"), `"B": variable not found`},
		{"file key NAME=value", parseErr("env:\n  API_KEY=zzsecret:\n"), `invalid variable name "API_KEY..." at line 2`},
		{"file key with a map", parseErr("env:\n  API_KEY=zzsecret: {a: b}\n"), `invalid variable name "API_KEY..." at line 2`},
		{"file key other", parseErr("env:\n  A: a\n  zz secret: {a: b}\n"), "invalid variable name at line 3"},
		{"file field NAME=value", parseErr("API_KEY=zzsecret:\n"), `unknown field "API_KEY..." at line 1`},
		{"file field other", parseErr("env:\nzz secret: x\n"), "unknown field at line 2"},
	}
	for _, tt := range tests {
		if err := tt.call(); err == nil || err.Error() != tt.want {
			t.Errorf("%s: error = %v, want %s", tt.name, err, tt.want)
		}
	}
}

func TestParseErrorsTellTheLine(t *testing.T) {
	t.Parallel()
	for data, line := range map[string]string{
		"description: x\naccount: [a]\n":    "at line 2",
		"env:\n  A: a\n  B: [b]\n":          "at line 3",
		"env:\n  A: a\n  A: b\n":            "at line 3",
		"env:\n  A: a\n  MB_X: b\n":         "at line 3",
		"env:\n  A: a\n  B: op://$X/y/z\n":  "at line 3",
		"description: x\nenv: a\n":          "at line 2",
		"env:\n  A: a\nother: b\n":          "at line 3",
		"env:\n  A: a\n  B: *anchor\n":      "at line 3",
		"env:\n  A: a\n  B: @b\n":           "at line 3",
		"env:\n  A: a\n  B: \x1bb\n":        "at line 3",
		"env:\n  A: a\n  B: b\xff\n":        "at line 3",
		"env:\n  A: b\n---\nenv:\n  C: d\n": "at line 3",
	} {
		if _, err := Parse([]byte(data)); err == nil || !strings.HasSuffix(err.Error(), line) {
			t.Errorf("Parse(%q) = %v, want %q", data, err, line)
		}
	}
	// The library is off by a line or two here, but always names one.
	for _, data := range []string{"env:\n  A: a\n  B: \"b\n", "\"a\n", "env:\n  A: b\n C: d\n"} {
		if _, err := Parse([]byte(data)); err == nil || !strings.Contains(err.Error(), "at line ") {
			t.Errorf("Parse(%q) = %v, want a line", data, err)
		}
	}
}
