package live

import (
	"bytes"
	"strings"
	"testing"
)

func TestLine_ShowsOneStepAtATime(t *testing.T) {
	t.Parallel()
	var b bytes.Buffer
	l := New(&b, false)
	l.Expect(2)
	for _, c := range []struct {
		name, step  string
		done, total int64
		want        string
	}{
		{"jq", "downloading", 0, 200_000_000, "  jq  downloading  ░░░░░░░░░░░░░░░░░░░░    0%  0.0 of 200 MB  (1 of 2)"},
		{"jq", "downloading", 200_000_000, 200_000_000, "  jq  downloading  ████████████████████  100%  200 of 200 MB  (1 of 2)"},
		{"jq", "installing", 0, 0, "  jq  installing  (1 of 2)"},
		{"uv", "downloading", 2_500_000, -1, "  uv  downloading  2.5 MB  (2 of 2)"},
		{"more than expected", "installing", 0, 0, "  more than expected  installing"},
	} {
		b.Reset()
		l.Show(c.name, c.step, c.done, c.total)
		if got := b.String(); got != clearLine+noWrap+c.want+wrap {
			t.Errorf("shown = %q, want %q", got, c.want)
		}
	}
}

func TestLine_LeavesNothingBehind(t *testing.T) {
	t.Parallel()
	var b, out bytes.Buffer
	l := New(&b, false)
	w := l.Before(&out)
	l.Show("jq", "installing", 0, 0)
	w.Write([]byte("result\n"))
	w.Write([]byte("another\n"))
	if !strings.HasSuffix(b.String(), clearLine) || strings.Count(b.String(), clearLine) != 2 || out.String() != "result\nanother\n" {
		t.Errorf("line = %q, out = %q", b.String(), out.String())
	}

	var none *Line
	none.Expect(1)
	none.Show("jq", "installing", 0, 0)
	none.Clear()
	if none.Before(&out) != &out {
		t.Error("a nil line wraps the writer")
	}
}
