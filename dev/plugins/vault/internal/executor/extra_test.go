package executor

import (
	"slices"
	"strings"
	"testing"

	"vault/internal/store"
	"vault/internal/vault"
)

const typed = "zzvalue" // stands for a value: never in an error or a log

func TestSplitArgs(t *testing.T) {
	t.Parallel()
	withA := []string{"A=1"}
	tests := []struct {
		typed, args       []string
		assigned, command []string // no command: missing
	}{
		{withA, []string{"B=2", "npm start"}, []string{"A=1", "B=2"}, []string{"npm start"}},
		{withA, []string{"B=2", "npm", "C=3"}, []string{"A=1", "B=2"}, []string{"npm", "C=3"}},
		{withA, []string{"MSG=hello world", "npm start"}, []string{"A=1", "MSG=hello world"}, []string{"npm start"}},
		{withA, []string{"B=2 npm start"}, withA, []string{"B=2 npm start"}},
		{withA, []string{"B=2"}, nil, nil},
		{withA, nil, nil, nil},
		{withA, []string{"B=2", ""}, nil, nil},
		{withA, []string{"B=2", "  "}, nil, nil},
		{withA, []string{"", "x"}, nil, nil},
		{nil, []string{" "}, nil, nil},
		{nil, []string{"B=2", "x"}, nil, []string{"B=2", "x"}},
		{nil, nil, nil, nil},
	}
	for _, tt := range tests {
		assigned, command, err := SplitArgs(tt.typed, tt.args)
		if tt.command == nil {
			if err == nil || !strings.Contains(err.Error(), "missing command") {
				t.Errorf("%q %q: %v", tt.typed, tt.args, err)
			}
			continue
		}
		if err != nil || !slices.Equal(assigned, tt.assigned) || !slices.Equal(command, tt.command) {
			t.Errorf("%q %q = %q, %q, %v", tt.typed, tt.args, assigned, command, err)
		}
	}
}

func TestOverlay(t *testing.T) {
	t.Parallel()
	base := []store.Resolved{
		{Name: "A", Value: "vault", Account: "acme", From: store.Team},
		{Name: "B", Value: "vault"}, {Name: "C", Value: "vault"}, {Name: "D", Value: "vault", Account: "acme"},
	}
	files := [][]vault.Var{
		{{Name: "A", Value: "f1"}, {Name: "B", Value: "f1"}, {Name: "C", Value: "f1"}},
		{{Name: "A", Value: "f2"}, {Name: "B", Value: "f2"}, {Name: "B", Value: "f2 again"}},
	}
	assigned, err := parseAssigned([]string{"A=env", "Z=", "A=last=1"})
	if err != nil {
		t.Fatal(err)
	}
	// The account of the vault is not the one of a reference given outside it.
	want := []store.Resolved{
		{Name: "A", Value: "last=1"}, {Name: "B", Value: "f2 again"}, {Name: "C", Value: "f1"},
		{Name: "D", Value: "vault", Account: "acme"}, {Name: "Z"},
	}
	if got := Overlay(base, files, assigned); !slices.Equal(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}

	for _, bad := range []string{
		typed, "1" + typed + "=x", "1A=" + typed, "A:" + typed + "=x", "MB_X=" + typed,
		"=" + typed, "A=op://x/$" + typed, "A=" + typed + "\xff",
	} {
		if _, err := parseAssigned([]string{"OK=1", bad}); err == nil || strings.Contains(err.Error(), typed) {
			t.Errorf("%q: %v", bad, err)
		}
	}
}
