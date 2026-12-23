// Package live draws the terminal line that shows what is going on now and that
// the next result replaces, or one line for each download made at once. mbkit ui progress is a process per bar,
// which cannot go from a download to an install to a result on one line.
package live

import (
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	clearLine = "\r\x1b[K"
	// Without wrapping, a line longer than the terminal stays on one row, and
	// one clearLine still removes all of it.
	noWrap, wrap = "\x1b[?7l", "\x1b[?7h"

	bold, dim, green, reset = "\x1b[1m", "\x1b[2m", "\x1b[32m", "\x1b[0m"

	barWidth = 20
	every    = 100 * time.Millisecond
)

// Line is safe for concurrent use. A nil Line draws nothing.
type Line struct {
	w     io.Writer
	color bool

	mu   sync.Mutex
	last time.Time
	// height is how many rows are on the screen now.
	height int

	total, count int
	name, step   string

	// together is how many downloads go on at once, ended how many of them are
	// over, and rows what the others show, in the order they started.
	together, ended int
	rows            []row
}

type row struct{ name, text string }

// New returns a line drawn on w, which has to be a terminal.
func New(w io.Writer, color bool) *Line { return &Line{w: w, color: color} }

// Expect says how many names will come, to show which one is running.
func (l *Line) Expect(total int) {
	if l != nil {
		l.mu.Lock()
		defer l.mu.Unlock()
		l.total, l.count, l.name = total, 0, ""
	}
}

// Together makes the next steps, of n names, share the screen, one row each,
// until Together(0). There, a step with no text ends the row of its name.
func (l *Line) Together(n int) {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.clear()
	l.together, l.ended, l.rows = n, 0, nil
}

// Show draws a step of name. A step without a size has done and total 0, and
// a download of unknown size has total 0 or less.
func (l *Line) Show(name, step string, done, total int64) {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.together > 0 {
		l.showRow(name, step, done, total)
		return
	}
	same := name == l.name && step == l.step
	if same && l.height > 0 && time.Since(l.last) < every && done != total {
		return
	}
	if name != l.name {
		l.count++
	}
	l.name, l.step = name, step
	text := l.text(name, step, done, total)
	if l.total > 1 && l.count <= l.total {
		text += "  " + l.paint(dim, fmt.Sprintf("(%d of %d)", l.count, l.total))
	}
	l.draw(text)
}

func (l *Line) showRow(name, step string, done, total int64) {
	i := slices.IndexFunc(l.rows, func(r row) bool { return r.name == name })
	switch {
	case step == "":
		l.ended++
		if i >= 0 {
			l.rows = slices.Delete(l.rows, i, i+1)
		}
	case i < 0:
		l.rows = append(l.rows, row{name, l.text(name, step, done, total)})
	default:
		l.rows[i].text = l.text(name, step, done, total)
		if l.height > 0 && time.Since(l.last) < every {
			return
		}
	}
	lines := make([]string, 0, len(l.rows)+1)
	for _, r := range l.rows {
		lines = append(lines, r.text)
	}
	l.draw(append(lines, "  "+l.paint(dim, fmt.Sprintf("%d of %d downloaded", l.ended, l.together)))...)
}

// draw replaces what is on the screen with lines.
func (l *Line) draw(lines ...string) {
	if len(lines) != 1 || l.height != 1 {
		l.clear()
	}
	l.last, l.height = time.Now(), len(lines)
	fmt.Fprint(l.w, clearLine+noWrap+strings.Join(lines, "\r\n")+wrap)
}

func (l *Line) text(name, step string, done, total int64) string {
	text := "  " + l.paint(bold, name) + "  " + step
	switch {
	case total > 0:
		done = min(done, total)
		full := int(done * barWidth / total)
		text += "  " + l.paint(green, strings.Repeat("█", full)) + l.paint(dim, strings.Repeat("░", barWidth-full)) +
			fmt.Sprintf("  %3d%%  %s of %s MB", done*100/total, megabytes(done), megabytes(total))
	case done > 0:
		text += "  " + megabytes(done) + " MB"
	}
	return text
}

// Clear removes what is shown, so that something else can be written.
func (l *Line) Clear() {
	if l != nil {
		l.mu.Lock()
		defer l.mu.Unlock()
		l.clear()
	}
}

func (l *Line) clear() {
	if l.height > 1 {
		// Up to the first row, and all from there on.
		fmt.Fprintf(l.w, "\r\x1b[%dA\x1b[J", l.height-1)
	} else if l.height == 1 {
		fmt.Fprint(l.w, clearLine)
	}
	l.height = 0
}

// Before returns a writer that clears the line before each write to w.
func (l *Line) Before(w io.Writer) io.Writer {
	if l == nil {
		return w
	}
	return clearing{l, w}
}

type clearing struct {
	line *Line
	w    io.Writer
}

func (c clearing) Write(p []byte) (int, error) {
	c.line.mu.Lock()
	defer c.line.mu.Unlock()
	c.line.clear()
	return c.w.Write(p)
}

func (l *Line) paint(style, text string) string {
	if !l.color || text == "" {
		return text
	}
	return style + text + reset
}

func megabytes(n int64) string {
	if mb := float64(n) / 1e6; mb < 10 {
		return fmt.Sprintf("%.1f", mb)
	} else {
		return fmt.Sprintf("%.0f", mb)
	}
}
