package vault

import (
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

var (
	secretWords = []string{"TOKEN", "SECRET", "PASSWORD", "PASSWD", "PASS", "PWD", "KEY", "CREDENTIAL", "CREDENTIALS", "AUTH"}
	// For a password pasted unescaped, which makes the URL fail to parse.
	rawUserPassword = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]*://[^/\s]*:.*@`)
)

// IsRef reports whether value is a 1Password reference.
func IsRef(value string) bool { return strings.HasPrefix(value, "op://") }

// Unprintable reports whether a screen must not get r: a control character, or
// one that is invisible or reorders the text around it.
func Unprintable(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }

// Printable drops what a screen must not get.
func Printable(s string) string {
	return strings.Map(func(r rune) rune {
		if Unprintable(r) {
			return -1
		}
		return r
	}, s)
}

// LooksSecret reports whether a variable is treated as a secret: by its name,
// or for a URL with a password. A reference is not one.
func LooksSecret(name, value string) bool {
	if value == "" || IsRef(value) {
		return false
	}
	// PWD alone is the working directory of the shell.
	if upper := strings.ToUpper(name); upper != "PWD" {
		for _, word := range strings.Split(upper, "_") {
			if slices.Contains(secretWords, word) {
				return true
			}
		}
	}
	// Checked as it is shown: a control character would hide the URL from the
	// parser and not from the reader. url.Parse sees no user behind the "jdbc:" of
	// a Java URL.
	value = strings.TrimPrefix(strings.TrimSpace(Printable(value)), "jdbc:")
	u, err := url.Parse(value)
	if err != nil {
		return rawUserPassword.MatchString(value)
	}
	password, _ := u.User.Password()
	return password != ""
}
