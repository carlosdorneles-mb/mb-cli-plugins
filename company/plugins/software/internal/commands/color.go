package commands

import (
	"io"
	"os"
	"strconv"
	"strings"
)

// The 16 ANSI colors follow the person's terminal theme, so they stay
// readable on a light and on a dark background.
const (
	ansiReset  = "\x1b[0m"
	ansiBold   = "\x1b[1m"
	ansiDim    = "\x1b[2m"
	ansiRed    = "\x1b[31m"
	ansiGreen  = "\x1b[32m"
	ansiYellow = "\x1b[33m"
	ansiCyan   = "\x1b[36m"
)

// ColorEnabled reports whether w is a terminal that wants color.
func ColorEnabled(getenv func(string) string, w io.Writer) bool {
	if getenv("NO_COLOR") != "" || getenv("TERM") == "dumb" {
		return false
	}
	return isTerminal(w)
}

// LiveEnabled reports whether w can redraw a line. --verbose prints each step
// instead, and --quiet nothing.
func LiveEnabled(getenv func(string) string, w io.Writer) bool {
	return getenv("TERM") != "dumb" && getenv("MB_VERBOSE") != "1" && getenv("MB_QUIET") != "1" && isTerminal(w)
}

func isTerminal(w io.Writer) bool {
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	fi, err := f.Stat()
	return err == nil && fi.Mode()&os.ModeCharDevice != 0
}

// statusColor tells apart what mb updates by itself (cyan) from what the person
// has to look at (yellow). What is not installed has no color, sudo or not.
func statusColor(status string) string {
	if strings.HasPrefix(status, "update available") || strings.HasPrefix(status, "downgrade available") {
		return ansiCyan
	}
	switch status {
	case "ok":
		return ansiGreen
	case "not installed", "needs sudo", statusOutside, statusOutsideNew:
		return ""
	case "unavailable":
		return ansiDim
	}
	return ansiYellow
}

// LinksEnabled reports whether w is a terminal known to understand OSC 8
// links. It follows the rule mb uses for its own messages, MB_HYPERLINKS
// included.
func LinksEnabled(getenv func(string) string, w io.Writer) bool {
	switch getenv("MB_HYPERLINKS") {
	case "1":
		return true
	case "0":
		return false
	}
	if !ColorEnabled(getenv, w) {
		return false
	}
	switch getenv("TERM_PROGRAM") {
	case "iTerm.app", "WezTerm", "vscode":
		return true
	}
	if getenv("KITTY_WINDOW_ID") != "" || getenv("WT_SESSION") != "" {
		return true
	}
	v, err := strconv.Atoi(getenv("VTE_VERSION"))
	return err == nil && v >= 5000
}

func link(text, url string) string {
	return "\x1b]8;;" + url + "\x1b\\" + text + "\x1b]8;;\x1b\\"
}

func paint(on bool, style, text string) string {
	if !on || style == "" || text == "" {
		return text
	}
	return style + text + ansiReset
}

// listRow is what paintList needs to find and style in one line of the list.
// outside is the version of a copy that this plugin did not install.
type listRow struct{ name, homepage, outside, status, color string }

// paintList styles an already aligned list, header first: escapes inside the
// cells would count as width and break the columns. The name opens each line,
// the status closes it and the header tells where the version starts.
func paintList(text string, rows []listRow, color, links bool) string {
	lines := strings.Split(strings.TrimRight(text, "\n"), "\n")
	installed := strings.Index(lines[0], "INSTALLED")
	if color {
		lines[0] = ansiBold + lines[0] + ansiReset
	}
	for i, r := range rows {
		line := lines[i+1]
		if color && r.color != "" {
			line = strings.TrimSuffix(line, r.status) + r.color + r.status + ansiReset
		}
		if color && r.outside != "" {
			line = line[:installed] + ansiDim + r.outside + ansiReset + line[installed+len(r.outside):]
		}
		if links && r.homepage != "" {
			line = link(r.name, r.homepage) + strings.TrimPrefix(line, r.name)
		}
		lines[i+1] = line
	}
	return strings.Join(lines, "\n") + "\n"
}
