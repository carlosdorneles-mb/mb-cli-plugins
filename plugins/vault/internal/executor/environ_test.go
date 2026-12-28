package executor

import (
	"slices"
	"strings"
	"testing"

	"vault/internal/store"
)

func TestEnviron(t *testing.T) {
	t.Parallel()
	base := []string{
		"PATH=/mb:/usr/bin", "HOME=/home/x", "DB=shell", "REF=op://a/b/c", "MULTI=a\nb=c",
		"MB_RUN_PATH=/venv:/usr/bin", "MB_RUN_LIST=1", "MB_RUN_NAME=x", "MB_RUN_ID=id", "MB_LOG_FILE=/log",
		"MB_FLAG_ENV=[]", "MB_SECRET_X_FILE=/x", "MB_PLUGIN=vault", "MB_PLUGIN_DIR=/p", "MB_PLUGIN_DATA=/d", "MB_PLUGINS_DEV=/w",
		"MB_COMPLETE=vault", "MB_COMPLETE_PREFIX=d", "MB_OUTPUT=json", "MB_YES=1",
	}
	kept := []string{"HOME=/home/x", "MB_LOG_FILE=/log", "MB_PLUGINS_DEV=/w", "MB_RUN_ID=id", "MULTI=a\nb=c", "REF=op://a/b/c"}
	noRunPath := slices.DeleteFunc(slices.Clone(base), func(v string) bool { return strings.HasPrefix(v, "MB_RUN_PATH=") })
	tests := []struct {
		name string
		base []string
		vars []store.Resolved
		want []string
	}{
		{"path of the person", base, []store.Resolved{{Name: "DB", Value: "vault"}, {Name: "EMPTY"}}, []string{"DB=vault", "EMPTY=", "PATH=/venv:/usr/bin"}},
		{"path of the vault", base, []store.Resolved{{Name: "PATH", Value: "/v"}}, []string{"DB=shell", "PATH=/v"}},
		{"no MB_RUN_PATH", noRunPath, nil, []string{"DB=shell", "PATH=/mb:/usr/bin"}},
		// The person has no PATH: an empty one would mean the current folder.
		{"empty MB_RUN_PATH", append(slices.Clone(noRunPath), "MB_RUN_PATH="), nil, []string{"DB=shell"}},
	}
	for _, tt := range tests {
		got := Environ(tt.base, tt.vars)
		slices.Sort(got)
		want := append(slices.Clone(kept), tt.want...)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Errorf("%s: got %q, want %q", tt.name, got, want)
		}
	}
}
