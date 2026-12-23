package main

import (
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"
)

// progress says what is going on during the slow parts, on stderr. On a
// terminal it is one line that rewrites itself; anywhere else, a new line now
// and then, so that a log stays short. A nil progress says nothing.
type progress struct {
	w     io.Writer
	live  bool
	every time.Duration
}

func newProgress(f *os.File) *progress {
	info, err := f.Stat()
	if err == nil && info.Mode()&os.ModeCharDevice != 0 && os.Getenv("TERM") != "dumb" {
		return &progress{w: f, live: true, every: 200 * time.Millisecond}
	}
	return &progress{w: f, every: 15 * time.Second}
}

// width keeps the live line from wrapping: a wrapped one cannot be rewritten.
const width = 78

// show repeats text, with the time so far, until stop. stop clears the live
// line and returns only when nothing else will be written.
func (p *progress) show(text func() string) (stop func()) {
	if p == nil {
		return func() {}
	}
	start := time.Now()
	print := func() {
		line := text()
		elapsed := fmt.Sprintf(" (%s)", time.Since(start).Round(time.Second))
		if !p.live {
			fmt.Fprintln(p.w, line+elapsed)
			return
		}
		if r := []rune(line); len(r) > width-len(elapsed) {
			line = string(r[:width-len(elapsed)-3]) + "..."
		}
		fmt.Fprint(p.w, "\r\x1b[K"+line+elapsed)
	}
	print()
	done := make(chan struct{})
	var wg sync.WaitGroup
	wg.Go(func() {
		tick := time.NewTicker(p.every)
		defer tick.Stop()
		for {
			select {
			case <-done:
				return
			case <-tick.C:
				print()
			}
		}
	})
	return func() {
		close(done)
		wg.Wait()
		if p.live {
			fmt.Fprint(p.w, "\r\x1b[K")
		}
	}
}

// pending counts what was asked and names what has not answered yet.
type pending struct {
	mu    sync.Mutex
	total int
	names []string
}

func (l *pending) finish(name string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for i, n := range l.names {
		if n == name {
			l.names = append(l.names[:i], l.names[i+1:]...)
			return
		}
	}
}

func (l *pending) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	s := fmt.Sprintf("Asking the vendors: %d of %d", l.total-len(l.names), l.total)
	if len(l.names) > 0 {
		s += ", waiting for " + strings.Join(l.names[:min(2, len(l.names))], ", ")
	}
	return s
}

// transfers adds up the downloads of one software.
type transfers struct {
	mu          sync.Mutex
	done, total []int64
	finished    int
}

func newTransfers(files int) *transfers {
	return &transfers{done: make([]int64, files), total: make([]int64, files)}
}

func (t *transfers) at(i int) func(done, total int64) {
	return func(done, total int64) {
		t.mu.Lock()
		defer t.mu.Unlock()
		t.done[i], t.total[i] = done, total
	}
}

func (t *transfers) finish() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.finished++
}

func (t *transfers) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	var done, total int64
	known := true
	for i := range t.done {
		done += t.done[i]
		total += t.total[i]
		// 0 is a file that did not start, and -1 a server that does not tell.
		known = known && t.total[i] > 0
	}
	const mb = 1 << 20
	size := fmt.Sprintf("%d MB", done/mb)
	if known {
		size = fmt.Sprintf("%d of %d MB", done/mb, total/mb)
	}
	return fmt.Sprintf("Downloading and checking: %s, %d of %d files done", size, t.finished, len(t.done))
}
