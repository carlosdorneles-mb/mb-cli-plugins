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

func TestLine_TogetherHasARowForEach(t *testing.T) {
	t.Parallel()
	var b bytes.Buffer
	l := New(&b, false)
	l.Together(3)
	l.Show("jq", "downloading", 0, 0)
	b.Reset()
	l.Show("uv", "downloading", 0, 0)
	const up = "\r\x1b[1A\x1b[J" // over the row of jq and the count
	if got, want := b.String(), up+clearLine+noWrap+"  jq  downloading\r\n  uv  downloading\r\n  0 of 3 downloaded"+wrap; got != want {
		t.Errorf("shown = %q, want %q", got, want)
	}
	b.Reset()
	l.Show("jq", "", 0, 0)
	if got, want := b.String(), "\r\x1b[2A\x1b[J"+clearLine+noWrap+"  uv  downloading\r\n  1 of 3 downloaded"+wrap; got != want {
		t.Errorf("shown = %q, want %q", got, want)
	}
	b.Reset()
	l.Together(0)
	l.Clear()
	if got := b.String(); got != up {
		t.Errorf("end = %q, want %q", got, up)
	}
}
