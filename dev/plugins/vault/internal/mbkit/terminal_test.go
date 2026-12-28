package mbkit

import "testing"

func TestBrandColor(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name string
		env  map[string]string
		want string
	}{
		{"all colors", map[string]string{"COLORTERM": "truecolor", "TERM": "xterm-256color"}, "\x1b[38;2;241;78;19m"},
		{"256 colors", map[string]string{"TERM": "xterm-256color"}, "\x1b[38;5;202m"},
		{"few colors", map[string]string{"TERM": "xterm"}, ""},
		{"NO_COLOR", map[string]string{"COLORTERM": "truecolor", "NO_COLOR": "1"}, ""},
	} {
		on, off := brandColor(func(name string) string { return tt.env[name] })
		if on != tt.want || (off == "") != (on == "") {
			t.Errorf("%s: %q, %q", tt.name, on, off)
		}
	}
}
