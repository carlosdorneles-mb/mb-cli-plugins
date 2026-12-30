package vault

import (
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

var (
	// Long enough to mean a secret in any part of a name, as in PGPASSWORD.
	secretParts = []string{"PASSWORD", "PASSWD", "SECRET", "TOKEN", "APIKEY", "CREDENTIAL"}
	// Only as a word of its own: MONKEY and AUTHOR have them too.
	secretWords = []string{"PASS", "PWD", "KEY", "AUTH"}
	// Values that say what they are: a private key and the tokens of GitHub, GitLab, Slack, Stripe and AWS.
	secretValue = regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY` +
		`|^(gh[pousr]_|github_pat_|glpat-|xox[abeprs]-|[sr]k_live_)[A-Za-z0-9_-]{10,}` +
		`|^A[KS]IA[A-Z0-9]{16}$`)
	// For a password pasted unescaped, which makes the URL fail to parse.
	rawUserPassword = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]*://[^/\s]*:.*@`)
)

// IsRef reports whether value is a 1Password reference.
func IsRef(value string) bool { return strings.HasPrefix(value, "op://") }

// SealedPrefix starts a value that the plugin encrypted.
const SealedPrefix = "enc:v1:"

// IsSealed reports whether value is an encrypted one.
func IsSealed(value string) bool { return strings.HasPrefix(value, SealedPrefix) }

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
// or by a value that is encrypted, a known kind of secret or a URL with one. A
// reference is not one.
func LooksSecret(name, value string) bool {
	if value == "" || IsRef(value) {
		return false
	}
	if IsSealed(value) {
		return true
	}
	// PWD alone is the working directory of the shell.
	if !strings.EqualFold(name, "PWD") && secretName(name) {
		return true
	}
	// Checked as it is shown: a control character would hide the URL from the
	// parser and not from the reader. url.Parse sees no user behind the "jdbc:" of
	// a Java URL.
	value = strings.TrimPrefix(strings.TrimSpace(Printable(value)), "jdbc:")
	if secretValue.MatchString(value) {
		return true
	}
	u, err := url.Parse(value)
	if err != nil {
		return rawUserPassword.MatchString(value)
	}
	if password, _ := u.User.Password(); password != "" {
		return true
	}
	if u.Scheme == "" {
		return false
	}
	// Not u.Query, which drops a pair with ";" or with a wrong escape.
	for _, pair := range strings.FieldsFunc(u.RawQuery, func(r rune) bool { return r == '&' || r == ';' }) {
		param, value, _ := strings.Cut(pair, "=")
		if plain, err := url.QueryUnescape(param); err == nil {
			param = plain
		}
		if value != "" && secretName(param) {
			return true
		}
	}
	return false
}

// secretName reports whether a variable or a parameter of a URL, which can have
// "-" or "." between the words, is named as a secret.
func secretName(name string) bool {
	upper := strings.NewReplacer("-", "_", ".", "_").Replace(strings.ToUpper(name))
	for _, part := range secretParts {
		if strings.Contains(upper, part) {
			return true
		}
	}
	return slices.ContainsFunc(strings.Split(upper, "_"), func(word string) bool { return slices.Contains(secretWords, word) })
}
