package vault

import (
	"net/url"
	"strings"
	"testing"
)

func TestLooksSecret(t *testing.T) {
	t.Parallel()
	withPassword := func(password string) string {
		u := url.URL{Scheme: "postgres", User: url.UserPassword("app", password), Host: "db:5432", Path: "/x"}
		return u.String()
	}
	noPassword := url.URL{Scheme: "postgres", User: url.User("app"), Host: "db:5432", Path: "/x"}
	// An unescaped "#" makes the URL fail to parse, as when a person pastes the password as it is.
	unescaped := "postgres://" + "app:" + "ab#cd" + "@db/x"

	tests := []struct {
		name, value string
		want        bool
	}{
		{"API_TOKEN", "x", true},
		{"DB_PASSWORD", "x", true},
		{"AWS_SECRET_ACCESS_KEY", "x", true},
		{"STRIPE_KEY", "x", true},
		{"db_passwd", "x", true},
		{"SMTP_PASS", "x", true},
		{"MYSQL_PWD", "x", true},
		{"GOOGLE_APPLICATION_CREDENTIALS", "x", true},
		{"CREDENTIAL", "x", true},
		{"BASIC_AUTH", "x", true},
		{"DATABASE_URL", withPassword("p"), true},
		{"DATABASE_URL", unescaped, true},
		{"API_TOKEN", "", false},
		{"KEYBOARD", "x", false},
		{"MONKEY", "x", false},
		{"DEBUG", "true", false},
		{"PWD", "/home/x", false},
		{"OLDPWD", "/home/x", false},
		{"DATABASE_URL", noPassword.String(), false},
		{"DATABASE_URL", withPassword(""), false},
		{"DATABASE_URL", "jdbc:" + withPassword("p"), true},
		{"DATABASE_URL", "  " + withPassword("p") + "\n", true},
		{"DATABASE_URL", " jdbc:" + unescaped, true},
		{"DATABASE_URL", "jdbc:" + noPassword.String(), false},
		// What a screen drops must not hide the password from this check.
		{"DATABASE_URL", "\x1b" + withPassword("p"), true},
		{"DATABASE_URL", "\u202e" + withPassword("p"), true},
		{"DATABASE_URL", "postgres://" + "app:" + "p\nq" + "@db/x", true},
		{"DATABASE_URL", "post\ngres://" + "app:" + "p" + "@db/x", true},
		{"SITE", "https://example.com:8080/a@b", false},
		{"PGPASSWORD", "x", true},
		{"APIKEY", "x", true},
		{"apiToken", "x", true},
		{"clientSecret", "x", true},
		{"AUTHOR", "x", false},
		{"PASSENGERS", "3", false},
		{"SITE", "https://example.com/x?a=1&password=p", true},
		{"SITE", "https://example.com/x?access_token=p", true},
		{"SITE", "jdbc:postgresql://db/x?user=app&password=p", true},
		{"SITE", "https://example.com/x?api-key=p", true},
		{"SITE", "https://example.com/x?pwd=p", true},
		{"SITE", "https://example.com/x?a=1;password=p", true},
		{"SITE", "https://example.com/x?password=100%", true},
		{"SITE", "https://example.com/x?pass%77ord=p", true},
		{"SITE", "https://example.com/x?password=", false},
		{"SITE", "https://example.com/x?page=2", false},
		{"NOTE", "what is it? password=none", false},
		// Joined here so that a scanner does not take the test for a leak.
		{"X", "ghp_" + strings.Repeat("a", 36), true},
		{"X", "github_pat_" + strings.Repeat("a", 30), true},
		{"X", "glpat-" + strings.Repeat("a", 20), true},
		{"X", "xoxb-" + strings.Repeat("1", 20), true},
		{"X", "sk_live_" + strings.Repeat("a", 24), true},
		{"X", "AKIA" + strings.Repeat("A", 16), true},
		{"X", "ghp_", false},
		{"X", "AKIARA", false},
		{"X", "-----BEGIN RSA " + "PRIVATE KEY-----\nabc", true},
		{"X", "-----BEGIN " + "PRIVATE KEY-----\\nabc", true},
		{"X", "-----BEGIN CERTIFICATE-----\nabc", false},
		{"API_TOKEN", "op://Dev/api/token", false},
		{"DATABASE_URL", "op://Dev/staking-db/url", false},
	}
	for _, tt := range tests {
		if got := LooksSecret(tt.name, tt.value); got != tt.want {
			t.Errorf("LooksSecret(%q, case %q) = %v, want %v", tt.name, tt.value, got, tt.want)
		}
	}
}

func TestUnprintable(t *testing.T) {
	t.Parallel()
	for r, want := range map[rune]bool{
		'a': false, ' ': false, 0xe9: false, '\n': true, 0x7f: true, 0x9b: true, 0x202e: true,
		0x200b: true, 0x200d: true, 0xfeff: true, 0xad: true, 0xe0041: true,
	} {
		if got := Unprintable(r); got != want {
			t.Errorf("Unprintable(%U) = %v, want %v", r, got, want)
		}
	}
}

func TestIsRef(t *testing.T) {
	t.Parallel()
	for value, want := range map[string]bool{"op://a/b/c": true, " op://a": false, "OP://a": false, "x op://a": false, "": false} {
		if got := IsRef(value); got != want {
			t.Errorf("IsRef(%q) = %v, want %v", value, got, want)
		}
	}
}
