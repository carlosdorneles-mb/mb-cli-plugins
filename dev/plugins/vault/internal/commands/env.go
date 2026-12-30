// Package commands holds the plugin commands as plain functions over an Env,
// so they run without a terminal or the real home in tests.
package commands

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"
	"unicode/utf16"

	"vault/internal/seal"
	"vault/internal/store"
	"vault/internal/trust"
	"vault/internal/vault"
)

// Env is what a command needs from the process.
type Env struct {
	Store    *store.Store
	Trust    *trust.Trust
	Keys     seal.Keys
	Out, Err io.Writer
	Getenv   func(string) string
	Stdin    io.Reader
	// Confirm asks a yes or no question; a no is mbkit.ErrDeclined.
	Confirm func(ctx context.Context, prompt string) error
	// Select asks the person to pick one option.
	Select func(ctx context.Context, prompt string, options []string) (string, error)
	// Input asks for one line of text that matches pattern.
	Input func(ctx context.Context, prompt, pattern string) (string, error)
	// Password asks for a value without showing it.
	Password func(ctx context.Context, prompt string) (string, error)
	// Interactive reports whether there is someone to ask.
	Interactive func() bool
	// ErrTerminal is whether Err is a terminal, so that the person sees it.
	ErrTerminal bool
	// HoldInterrupt keeps Ctrl+C and SIGQUIT from canceling the command until release.
	HoldInterrupt func() (release func())
	// StopSignals gives the signals back to how the process got them. One that
	// came before has already canceled the context when it returns.
	StopSignals func()
	Log         func(level, msg string, attrs ...string)
}

// OneLine drops control characters: text from a file or typed by someone could
// otherwise drive the terminal, forge lines or show words in another order.
func OneLine(s string) string { return vault.Printable(s) }

// escaped shows the characters OneLine would drop, for a text to be judged. The
// backslash is doubled, so that what is escaped differs from what looks like it.
func escaped(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == '\\':
			b.WriteString(`\\`)
		case !vault.Unprintable(r):
			b.WriteRune(r)
		case r == '\n':
			b.WriteString(`\n`)
		case r == '\r':
			b.WriteString(`\r`)
		case r == '\t':
			b.WriteString(`\t`)
		case r < 0x100:
			fmt.Fprintf(&b, `\x%02x`, r)
		case r < 0x10000:
			fmt.Fprintf(&b, `\u%04x`, r)
		default:
			fmt.Fprintf(&b, `\U%08x`, r)
		}
	}
	return b.String()
}

func table(w io.Writer) *tabwriter.Writer { return tabwriter.NewWriter(w, 0, 8, 2, ' ', 0) }

func wantsJSON(e Env) bool { return e.Getenv("MB_OUTPUT") == "json" }

// writeJSON keeps the data whole and still safe to print: the library escapes
// the C0 controls but leaves the other ones as they are. Those can only be inside a
// string, where the escape means the same.
func writeJSON(w io.Writer, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	var b strings.Builder
	for _, r := range string(data) {
		if !vault.Unprintable(r) {
			b.WriteRune(r)
			continue
		}
		for _, unit := range utf16.Encode([]rune{r}) {
			fmt.Fprintf(&b, `\u%04x`, unit)
		}
	}
	_, err = fmt.Fprintln(w, b.String())
	return err
}
