// Package dotenv reads env files: NAME=value lines, as shells and frameworks
// write them. Nothing is expanded, and an error tells the line, never what is
// in it.
package dotenv

import (
	"errors"
	"fmt"
	"strings"

	"vault/internal/vault"
)

var errQuote = errors.New(`quote not closed; a value takes one line, with \n inside double quotes for a line break`)

// Parse returns the variables in file order. A repeated name is not an error:
// the last one is meant to win.
func Parse(data []byte) ([]vault.Var, error) {
	var vars []vault.Var
	for i, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || line[0] == '#' {
			continue
		}
		v, err := parseLine(line)
		if err != nil {
			return nil, fmt.Errorf("line %d: %w", i+1, err)
		}
		vars = append(vars, v)
	}
	return vars, nil
}

func parseLine(line string) (vault.Var, error) {
	name, value, ok := strings.Cut(line, "=")
	if !ok {
		return vault.Var{}, errors.New("not in the form NAME=value")
	}
	name = strings.TrimSpace(name)
	if rest, ok := strings.CutPrefix(name, "export"); ok && strings.TrimLeft(rest, " \t") != rest {
		name = strings.TrimSpace(rest)
	}
	if !vault.ValidVarName(name) {
		return vault.Var{}, errors.New("invalid variable name")
	}
	value, err := parseValue(value)
	if err != nil {
		return vault.Var{}, err
	}
	if err := vault.CheckVar(name, value); err != nil {
		var bad vault.VarError
		if errors.As(err, &bad) {
			// The name is left out: what looks like one can be a piece of a value.
			return vault.Var{}, errors.New(bad.Reason)
		}
		return vault.Var{}, errors.New("invalid variable")
	}
	return vault.Var{Name: name, Value: value}, nil
}

func parseValue(raw string) (string, error) {
	text := strings.TrimSpace(raw)
	var value, rest string
	switch {
	case strings.HasPrefix(text, "'"):
		var closed bool
		if value, rest, closed = strings.Cut(text[1:], "'"); !closed {
			return "", errQuote
		}
	case strings.HasPrefix(text, `"`):
		var err error
		if value, rest, err = unescape(text[1:]); err != nil {
			return "", err
		}
	default:
		// Only after a space: a # inside a word is part of the value.
		for i := 1; i < len(raw); i++ {
			if raw[i] == '#' && (raw[i-1] == ' ' || raw[i-1] == '\t') {
				raw = raw[:i]
				break
			}
		}
		return strings.TrimSpace(raw), nil
	}
	if rest = strings.TrimSpace(rest); rest != "" && rest[0] != '#' {
		return "", errors.New("text after the closing quote")
	}
	return value, nil
}

// unescape reads s up to the double quote that closes it.
func unescape(s string) (value, rest string, err error) {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		switch {
		case s[i] == '"':
			return b.String(), s[i+1:], nil
		case s[i] != '\\' || i+1 == len(s):
			b.WriteByte(s[i])
			continue
		}
		i++
		switch s[i] {
		case 'n':
			b.WriteByte('\n')
		case 'r':
			b.WriteByte('\r')
		case 't':
			b.WriteByte('\t')
		case '"', '\\', '$':
			b.WriteByte(s[i])
		default:
			b.WriteByte('\\')
			b.WriteByte(s[i])
		}
	}
	return "", "", errQuote
}
