// Package live draws the one terminal line that shows what is going on now
// and that the next result replaces. mbkit ui progress is a process per bar,
// which cannot go from a download to an install to a result on one line.
package live

import (
	"fmt"
	"io"
	"strings"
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

// Line is not safe for concurrent use. A nil Line draws nothing.
type Line struct {
	w     io.Writer
	color bool
	shown bool
	last  time.Time

	total, count int
	name, step   string
}

// New returns a line drawn on w, which has to be a terminal.
func New(w io.Writer, color bool) *Line { return &Line{w: w, color: color} }

// Expect says how many names will come, to show which one is running.
func (l *Line) Expect(total int) {
	if l != nil {
		l.total, l.count, l.name = total, 0, ""
	}
}

// Show draws a step of name. A step without a size has done and total 0, and
// a download of unknown size has total 0 or less.
func (l *Line) Show(name, step string, done, total int64) {
	if l == nil {
		return
	}
	same := name == l.name && step == l.step
	if same && l.shown && time.Since(l.last) < every && done != total {
		return
	}
	if name != l.name {
		l.count++
	}
	l.name, l.step, l.last, l.shown = name, step, time.Now(), true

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
	if l.total > 1 && l.count <= l.total {
		text += "  " + l.paint(dim, fmt.Sprintf("(%d of %d)", l.count, l.total))
	}
	fmt.Fprint(l.w, clearLine+noWrap+text+wrap)
}

// Clear removes the line, so that something else can be written.
func (l *Line) Clear() {
	if l != nil && l.shown {
		l.shown = false
		fmt.Fprint(l.w, clearLine)
	}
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
	c.line.Clear()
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
