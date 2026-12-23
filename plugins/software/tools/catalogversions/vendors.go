package main

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"software/internal/catalog"
)

type latestFunc = func(context.Context, *client) (string, error)

// vendors are the download addresses whose vendor has its own place to ask.
// source gets the groups of re.
var vendors = []struct {
	re     *regexp.Regexp
	source func(m []string) (label string, latest latestFunc)
}{
	{regexp.MustCompile(`^https://github\.com/([A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+)/`), func(m []string) (string, latestFunc) {
		return "GitHub " + m[1], githubLatest(m[1])
	}},
	{regexp.MustCompile(`^(https://storage\.googleapis\.com/[^/]+/claude-code-releases)/`), func(m []string) (string, latestFunc) {
		return "Anthropic latest", claudeCodeLatest(m[1])
	}},
	{regexp.MustCompile(`^https://download\.jetbrains\.com/toolbox/`), func([]string) (string, latestFunc) {
		return "JetBrains releases", toolboxLatest
	}},
	{regexp.MustCompile(`^https://dl\.pstmn\.io/`), func([]string) (string, latestFunc) {
		return "Postman latest", postmanLatest
	}},
	{regexp.MustCompile(`^https://vscode\.download\.prss\.microsoft\.com/`), func([]string) (string, latestFunc) {
		return "VS Code stable", vscodeLatest
	}},
	{regexp.MustCompile(`^https://get\.enterprisedb\.com/postgresql/`), func([]string) (string, latestFunc) {
		return "postgresql.org", postgresLatest
	}},
	// Docker's own feed stops at a version that older ones must go through,
	// and MySQL has only a page for people: Homebrew follows both.
	{regexp.MustCompile(`^https://desktop\.docker\.com/`), func([]string) (string, latestFunc) {
		return "brew cask docker-desktop", caskLatest("docker-desktop")
	}},
	{regexp.MustCompile(`^https://cdn\.mysql\.com/.*/(?i:mysql)-([0-9]+\.[0-9]+)/`), func(m []string) (string, latestFunc) {
		return "brew mysql@" + m[1], brewLatest("mysql@" + m[1])
	}},
}

var (
	launchpadRe = regexp.MustCompile(`^https://launchpad\.net/ubuntu/\+archive/primary/\+files/([a-z0-9][a-z0-9.+-]*)_`)
	releaseRe   = regexp.MustCompile(`^[0-9]+\.[0-9]+$`)
)

// vendorOf is who to ask about the artifact at addr of version v; latest is
// nil when it is nobody known.
func vendorOf(v catalog.Version, addr string) (source string, latest latestFunc) {
	// Each Ubuntu release has its own version of a package, so each is a
	// source of its own.
	if m := launchpadRe.FindStringSubmatch(addr); m != nil && releaseRe.MatchString(v.OS["ubuntu"]) {
		release := v.OS["ubuntu"]
		return "Ubuntu " + release + " " + m[1], ubuntuLatest(release, m[1])
	}
	for _, vendor := range vendors {
		if m := vendor.re.FindStringSubmatch(addr); m != nil {
			return vendor.source(m)
		}
	}
	u, err := url.Parse(addr)
	if err != nil {
		return "?", nil
	}
	return u.Host, nil
}

func claudeCodeLatest(base string) latestFunc {
	return func(ctx context.Context, c *client) (string, error) {
		data, err := c.get(ctx, base+"/latest")
		if err != nil {
			return "", err
		}
		return cleaned(strings.TrimSpace(string(data)))
	}
}

func toolboxLatest(ctx context.Context, c *client) (string, error) {
	var out map[string][]struct {
		Build string `json:"build"`
	}
	if err := c.json(ctx, "https://data.services.jetbrains.com/products/releases?code=TBA&latest=true&type=release", &out); err != nil {
		return "", err
	}
	if len(out["TBA"]) == 0 {
		return "", errors.New("JetBrains lists no Toolbox release")
	}
	return cleaned(out["TBA"][0].Build)
}

func postmanLatest(ctx context.Context, c *client) (string, error) {
	var out struct {
		Version string `json:"version"`
	}
	if err := c.json(ctx, "https://dl.pstmn.io/api/version/latest", &out); err != nil {
		return "", err
	}
	return cleaned(out.Version)
}

func vscodeLatest(ctx context.Context, c *client) (string, error) {
	var out []string
	if err := c.json(ctx, "https://update.code.visualstudio.com/api/releases/stable", &out); err != nil {
		return "", err
	}
	return newestOf(out)
}

func postgresLatest(ctx context.Context, c *client) (string, error) {
	var out []struct {
		Current bool   `json:"current"`
		Major   string `json:"major"`
		Minor   string `json:"latestMinor"`
	}
	if err := c.json(ctx, "https://www.postgresql.org/versions.json", &out); err != nil {
		return "", err
	}
	for _, v := range out {
		if v.Current {
			return cleaned(v.Major + "." + v.Minor)
		}
	}
	return "", errors.New("postgresql.org names no current version")
}

func caskLatest(cask string) latestFunc {
	return func(ctx context.Context, c *client) (string, error) {
		var out struct {
			Version string `json:"version"`
		}
		if err := c.json(ctx, "https://formulae.brew.sh/api/cask/"+url.PathEscape(cask)+".json", &out); err != nil {
			return "", err
		}
		// "4.103.0,249122": what follows the comma is the build.
		version, _, _ := strings.Cut(out.Version, ",")
		return cleaned(version)
	}
}

const launchpadAPI = "https://api.launchpad.net/1.0/ubuntu"

// ubuntuLatest is the newest version of pkg that people on that release of
// Ubuntu get, updates and security fixes included.
func ubuntuLatest(release, pkg string) latestFunc {
	return func(ctx context.Context, c *client) (string, error) {
		var series struct {
			Link string `json:"self_link"`
		}
		q := url.Values{"ws.op": {"getSeries"}, "name_or_version": {release}}
		if err := c.json(ctx, launchpadAPI+"?"+q.Encode(), &series); err != nil {
			return "", err
		}
		var out struct {
			Entries []struct {
				Version string `json:"binary_package_version"`
				Pocket  string `json:"pocket"`
			} `json:"entries"`
		}
		q = url.Values{
			"ws.op": {"getPublishedBinaries"}, "binary_name": {pkg}, "exact_match": {"true"},
			"status": {"Published"}, "distro_arch_series": {series.Link + "/amd64"},
		}
		if err := c.json(ctx, launchpadAPI+"/+archive/primary?"+q.Encode(), &out); err != nil {
			return "", err
		}
		var versions []string
		for _, e := range out.Entries {
			// Proposed is still in test, and Backports is opt-in.
			if slices.Contains([]string{"Release", "Security", "Updates"}, e.Pocket) {
				versions = append(versions, withoutEpoch(e.Version))
			}
		}
		if len(versions) == 0 {
			return "", fmt.Errorf("no package %s in Ubuntu %s", pkg, release)
		}
		return newestOf(versions)
	}
}

func newestOf(versions []string) (string, error) {
	if len(versions) == 0 {
		return "", errors.New("the list of versions is empty")
	}
	newest := versions[0]
	for _, v := range versions[1:] {
		if catalog.VersionLess(newest, v) {
			newest = v
		}
	}
	return cleaned(newest)
}

// withoutEpoch drops what the catalog leaves out of a Debian version.
func withoutEpoch(v string) string {
	if _, rest, ok := strings.Cut(v, ":"); ok {
		return rest
	}
	return v
}
