package mbkit

import (
	"reflect"
	"testing"
)

func TestLogArgs_PairsKeysAndValues(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		attrs []string
		want  []string
	}{
		{"none", nil, []string{"log", "info", "--", "msg"}},
		{"one pair", []string{"url", "https://x/y?a=b"}, []string{"log", "info", "--", "msg", "url=https://x/y?a=b"}},
		{"two pairs", []string{"a", "1", "b", ""}, []string{"log", "info", "--", "msg", "a=1", "b="}},
		{"dangling key is dropped", []string{"a", "1", "b"}, []string{"log", "info", "--", "msg", "a=1"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := logArgs("info", "msg", tt.attrs); !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("got %q, want %q", got, tt.want)
			}
		})
	}
}
