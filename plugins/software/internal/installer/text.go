package installer

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// quoteMax caps outside text quoted in an error, so a verbose tool cannot
// flood the terminal or the log.
const quoteMax = 120

// oneLine makes text from an outside program safe to quote in a message: a
// control character (C0, DEL, C1, so no terminal escape survives) becomes a
// space, runs of spaces collapse, and the result is cut at quoteMax bytes on
// a rune boundary.
func oneLine(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
	s = strings.Join(strings.Fields(s), " ")
	if len(s) <= quoteMax {
		return s
	}
	cut := quoteMax
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "..."
}
