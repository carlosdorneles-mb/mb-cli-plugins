package store

import (
	"reflect"
	"testing"

	"vault/internal/vault"
)

func TestMerge(t *testing.T) {
	t.Parallel()
	file := func(account string, pairs ...string) vault.File {
		f := vault.File{Account: account}
		for i := 0; i < len(pairs); i += 2 {
			f.Vars = append(f.Vars, vault.Var{Name: pairs[i], Value: pairs[i+1]})
		}
		return f
	}
	got := Merge(map[Type]vault.File{
		Personal: file("me", "SHARED", "personal", "B_PERSONAL", "p"),
		Team:     file("team", "SHARED", "team", "TEAM_GLOBAL", "team", "C_TEAM", "t"),
		Global:   file("", "SHARED", "global", "TEAM_GLOBAL", "global", "A_GLOBAL", "g"),
	})
	want := []Resolved{
		{Name: "A_GLOBAL", Value: "g", From: Global},
		{Name: "B_PERSONAL", Value: "p", Account: "me", From: Personal},
		{Name: "C_TEAM", Value: "t", Account: "team", From: Team},
		{Name: "SHARED", Value: "personal", Account: "me", From: Personal},
		{Name: "TEAM_GLOBAL", Value: "team", Account: "team", From: Team},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Merge = %+v, want %+v", got, want)
	}
	if got := Merge(nil); len(got) != 0 {
		t.Errorf("Merge(nil) = %+v", got)
	}
}
