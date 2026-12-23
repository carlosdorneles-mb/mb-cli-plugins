package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strings"

	"software/internal/catalog"
)

type httpClient = *http.Client

// published is the hash the vendor publishes for a file. sha1 is only for a
// vendor with nothing better: the catalog always gets a sha256, computed from
// the file that matched.
type published struct{ sha256, sha1 string }

var errNoHash = errors.New("the vendor publishes no hash that can be read here; update it by hand (see catalog/README.md)")

var (
	githubAssetRe = regexp.MustCompile(`^https://github\.com/([^/]+/[^/]+)/releases/download/([^/]+)/([^/]+)$`)
	claudeCodeRe  = regexp.MustCompile(`^(https://storage\.googleapis\.com/[^/]+/claude-code-releases/[^/]+)/([^/]+)/claude$`)
	dockerAppRe   = regexp.MustCompile(`^(https://desktop\.docker\.com/.+/)[0-9]+/([^/]+)$`)
	postmanRe     = regexp.MustCompile(`^https://dl\.pstmn\.io/download/version/[^/]+/([a-z0-9_]+)$`)
)

// vscodePlatforms are the names the VS Code API gives to the catalog's
// downloads.
var vscodePlatforms = map[catalog.Platform]string{
	"linux/amd64": "linux-deb-x64", "linux/arm64": "linux-deb-arm64",
	"darwin/amd64": "darwin", "darwin/arm64": "darwin-arm64",
}

// publishedFor finds the address and the published hash of the version to of
// an artifact that the catalog has at from.
func publishedFor(ctx context.Context, c *client, p catalog.Platform, a catalog.Artifact, from, to string) (moved, error) {
	m := moved{platform: p, oldURL: a.URL, oldSHA: a.SHA256, newURL: bump(a.URL, from, to)}
	var err error
	switch host, _ := hostOf(a.URL); {
	case githubAssetRe.MatchString(m.newURL):
		m.published.sha256, err = githubDigest(ctx, c, m.newURL)
	case claudeCodeRe.MatchString(m.newURL):
		m.published.sha256, err = claudeCodeChecksum(ctx, c, m.newURL)
	case dockerAppRe.MatchString(a.URL):
		m.newURL, m.published.sha256, err = dockerDesktop(ctx, c, a.URL, to)
	case postmanRe.MatchString(m.newURL):
		m.published.sha1, err = postmanSHA1(ctx, c, m.newURL, to)
	case host == "download.jetbrains.com":
		m.published.sha256, err = checksumIn(ctx, c, m.newURL+".sha256", path.Base(m.newURL))
	case host == "vscode.download.prss.microsoft.com":
		m.newURL, m.published.sha256, err = vscodeDownload(ctx, c, p, to)
	default:
		err = errNoHash
	}
	if err == nil && m.published == (published{}) {
		err = errNoHash
	}
	return m, err
}

func hostOf(addr string) (string, error) {
	u, err := url.Parse(addr)
	if err != nil {
		return "", err
	}
	return u.Host, nil
}

func githubDigest(ctx context.Context, c *client, addr string) (string, error) {
	g := githubAssetRe.FindStringSubmatch(addr)
	var out struct {
		Assets []struct {
			Name   string `json:"name"`
			Digest string `json:"digest"`
		} `json:"assets"`
	}
	if err := c.json(ctx, "https://api.github.com/repos/"+g[1]+"/releases/tags/"+g[2], &out); err != nil {
		return "", err
	}
	name, err := url.PathUnescape(g[3])
	if err != nil {
		return "", err
	}
	for _, asset := range out.Assets {
		if asset.Name == name {
			sha, _ := strings.CutPrefix(asset.Digest, "sha256:")
			return sha, nil
		}
	}
	return "", fmt.Errorf("the release %s has no file %s; its name may have changed", g[2], name)
}

func claudeCodeChecksum(ctx context.Context, c *client, addr string) (string, error) {
	g := claudeCodeRe.FindStringSubmatch(addr)
	var out struct {
		Platforms map[string]struct {
			Checksum string `json:"checksum"`
		} `json:"platforms"`
	}
	if err := c.json(ctx, g[1]+"/manifest.json", &out); err != nil {
		return "", err
	}
	return out.Platforms[g[2]].Checksum, nil
}

// dockerDesktop builds the address from the build number, which only the cask
// ties to a version, and reads the checksums.txt that Docker keeps beside it.
func dockerDesktop(ctx context.Context, c *client, old, to string) (addr, sha string, err error) {
	var out struct {
		Version string `json:"version"`
	}
	if err := c.json(ctx, "https://formulae.brew.sh/api/cask/docker-desktop.json", &out); err != nil {
		return "", "", err
	}
	version, build, _ := strings.Cut(out.Version, ",")
	if version != to || build == "" || strings.Trim(build, "0123456789") != "" {
		return "", "", fmt.Errorf("the cask does not name the build of %s: %q", to, out.Version)
	}
	g := dockerAppRe.FindStringSubmatch(old)
	folder := g[1] + build + "/"
	sha, err = checksumIn(ctx, c, folder+"checksums.txt", g[2])
	return folder + g[2], sha, err
}

// checksumIn reads file from the output of sha256sum at addr.
func checksumIn(ctx context.Context, c *client, addr, file string) (string, error) {
	data, err := c.get(ctx, addr)
	if err != nil {
		return "", err
	}
	for line := range strings.Lines(string(data)) {
		f := strings.Fields(line)
		if len(f) == 2 && strings.TrimPrefix(f[1], "*") == file {
			return f[0], nil
		}
	}
	return "", fmt.Errorf("%s does not name %s", addr, file)
}

func postmanSHA1(ctx context.Context, c *client, addr, to string) (string, error) {
	platform := postmanRe.FindStringSubmatch(addr)[1]
	var out struct {
		Changelog []struct {
			Name   string `json:"name"`
			Assets []struct {
				Hash string `json:"hash"`
			} `json:"assets"`
		} `json:"changelog"`
	}
	if err := c.json(ctx, "https://dl.pstmn.io/changelog?channel=stable&platform="+platform, &out); err != nil {
		return "", err
	}
	for _, release := range out.Changelog {
		if release.Name == to && len(release.Assets) == 1 {
			return release.Assets[0].Hash, nil
		}
	}
	return "", fmt.Errorf("the Postman changelog has no %s for %s", to, platform)
}

func vscodeDownload(ctx context.Context, c *client, p catalog.Platform, to string) (addr, sha string, err error) {
	var out struct {
		URL  string `json:"url"`
		Hash string `json:"sha256hash"`
	}
	if err := c.json(ctx, "https://update.code.visualstudio.com/api/versions/"+to+"/"+vscodePlatforms[p]+"/stable", &out); err != nil {
		return "", "", err
	}
	if host, err := hostOf(out.URL); err != nil || host != "vscode.download.prss.microsoft.com" {
		return "", "", fmt.Errorf("VS Code moved its downloads to %q; update it by hand", out.URL)
	}
	return out.URL, out.Hash, nil
}

// aptChanges updates every .deb version of the software, one per Ubuntu
// release when the vendor builds for each: they come out together.
func aptChanges(ctx context.Context, c *client, sw catalog.Software) ([]change, error) {
	up := *sw.Upstream
	root, _, ok := strings.Cut(up.Apt, "/dists/")
	if !ok || !strings.Contains(up.Apt, "/binary-amd64/") {
		return nil, fmt.Errorf("cannot tell the other architectures from %s", up.Apt)
	}
	var changes []change
	for from, v := range sw.Versions {
		if v.Revoked || !hasDeb(v) {
			continue
		}
		index := up.Apt
		// "...~noble" and "...~resolute": the index of each has its name.
		if have, want := codename(sw.Recommended), codename(from); have != want {
			index = strings.Replace(index, "/dists/"+have+"/", "/dists/"+want+"/", 1)
			if index == up.Apt {
				return nil, fmt.Errorf("cannot tell the index of version %s from %s", from, up.Apt)
			}
		}
		one := change{from: from}
		var version string
		for _, p := range sortedPlatforms(v) {
			_, arch, _ := strings.Cut(string(p), "/")
			pkgs, err := aptPackages(ctx, c, strings.Replace(index, "/binary-amd64/", "/binary-"+arch+"/", 1), up.Package)
			if err != nil {
				return nil, err
			}
			newest := pkgs[0]
			for _, pkg := range pkgs[1:] {
				if catalog.VersionLess(newest.version, pkg.version) {
					newest = pkg
				}
			}
			if version != "" && newest.version != version {
				return nil, fmt.Errorf("%s is still at %s, and another architecture is at %s; try again later", p, newest.version, version)
			}
			version = newest.version
			a := v.Artifacts[p]
			one.artifacts = append(one.artifacts, moved{
				platform: p, oldURL: a.URL, oldSHA: a.SHA256,
				newURL: root + "/" + newest.file, published: published{sha256: newest.sha256},
			})
		}
		// The catalog leaves the Debian revision out when the vendor does not
		// use it to tell versions apart ("159.0.1-1").
		if one.to = version; !strings.Contains(from, "-") {
			one.to, _, _ = strings.Cut(version, "-")
		}
		if _, err := cleaned(one.to); err != nil {
			return nil, err
		}
		if compare(from, one.to) == outdated {
			changes = append(changes, one)
		}
	}
	return changes, nil
}

func hasDeb(v catalog.Version) bool {
	for _, a := range v.Artifacts {
		if a.Format == "deb" {
			return true
		}
	}
	return false
}

func codename(version string) string {
	if i := strings.LastIndex(version, "~"); i >= 0 {
		return strings.TrimRight(version[i+1:], "0123456789")
	}
	return ""
}
