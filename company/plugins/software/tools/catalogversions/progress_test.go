package main

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

func TestProgress_LiveLineIsClearedAndNeverWraps(t *testing.T) {
	t.Parallel()
	var out bytes.Buffer
	p := &progress{w: &out, live: true, every: time.Millisecond}
	stop := p.show(func() string { return strings.Repeat("x", 200) })
	time.Sleep(20 * time.Millisecond)
	stop()
	const clearLine = "\r\x1b[K"
	lines := strings.Split(out.String(), clearLine)
	if len(lines) < 4 || !strings.HasSuffix(out.String(), clearLine) || strings.Contains(out.String(), "\n") {
		t.Errorf("out = %q", out.String())
	}
	for _, l := range lines {
		if len(l) > width {
			t.Errorf("%d columns: %q", len(l), l)
		}
	}
}

func TestProgress_OutsideATerminalIsPlainLines(t *testing.T) {
	t.Parallel()
	var out bytes.Buffer
	p := &progress{w: &out, every: time.Hour}
	p.show(func() string { return "working" })()
	if out.String() != "working (0s)\n" {
		t.Errorf("out = %q", out.String())
	}
	var none *progress
	none.show(nil)() // the tests of the other files have none
}

func TestPending_NamesWhoIsMissing(t *testing.T) {
	t.Parallel()
	l := &pending{total: 3, names: []string{"a", "b", "c"}}
	l.finish("b")
	if got := l.String(); got != "Asking the vendors: 1 of 3, waiting for a, c" {
		t.Errorf("got %s", got)
	}
}

func TestTransfers_AddsUpTheFiles(t *testing.T) {
	t.Parallel()
	tr := newTransfers(2)
	tr.at(0)(3<<20, 10<<20)
	if got := tr.String(); got != "Downloading and checking: 3 MB, 0 of 2 files done" {
		t.Errorf("one started: %s", got)
	}
	tr.at(1)(5<<20, 5<<20)
	tr.finish()
	if got := tr.String(); got != "Downloading and checking: 8 of 15 MB, 1 of 2 files done" {
		t.Errorf("both started: %s", got)
	}
}
