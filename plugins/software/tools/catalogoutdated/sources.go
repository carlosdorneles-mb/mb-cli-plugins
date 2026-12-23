package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"software/internal/catalog"
)

// check is one place to look for newer versions of one software. A software
// that comes from different places on each system has one check per place.
type check struct {
	name, version, source string
	// latest asks the source; nil when nothing here knows how to.
	latest func(context.Context, *client) (string, error)
}

var githubRe = regexp.MustCompile(`^https://github\.com/([A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+)/`)

// checksOf finds the sources of every software in the catalog itself: the
// GitHub repository in the url, the brew formula, the PyPI package, and the
// apt index that upstream names for the .deb files.
func checksOf(cat map[string]catalog.Software) []check {
	var checks []check
	for _, name := range slices.Sorted(maps.Keys(cat)) {
		sw := cat[name]
		found := map[string]check{}
		add := func(version, source string, latest func(context.Context, *client) (string, error)) {
			// Of the versions of one source, the recommended one is what
			// people get; without it, the newest.
			old, ok := found[source]
			if ok && (old.version == sw.Recommended || version != sw.Recommended && catalog.VersionLess(version, old.version)) {
				return
			}
			found[source] = check{name, version, source, latest}
		}
		for version, v := range sw.Versions {
			if v.Revoked {
				continue
			}
			switch v.Source {
			case "brew":
				add(version, "brew "+v.Formula, brewLatest(v.Formula))
			case "uv":
				add(version, "PyPI "+v.Package, pypiLatest(v.Package))
			case "github", "url":
				for _, a := range v.Artifacts {
					m := githubRe.FindStringSubmatch(a.URL)
					switch {
					case a.Format == "deb" && sw.Upstream != nil:
						add(version, "apt "+sw.Upstream.Package, aptLatest(*sw.Upstream))
					case m != nil:
						add(version, "GitHub "+m[1], githubLatest(m[1]))
					default:
						add(version, hostOf(a.URL), nil)
					}
				}
			default:
				add(version, v.Source, nil)
			}
		}
		for _, source := range slices.Sorted(maps.Keys(found)) {
			checks = append(checks, found[source])
		}
	}
	return checks
}

func hostOf(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return "?"
	}
	return u.Host
}

// compare says how the catalog version stands against the published one. A
// Debian revision that the catalog leaves out ("159.0-1") is not a new version.
func compare(have, latest string) string {
	switch {
	case have == latest || strings.HasPrefix(latest, have+"-"):
		return upToDate
	case catalog.VersionLess(have, latest):
		return outdated
	}
	return ahead
}

// cleaned is a version read from the network, safe to print.
func cleaned(v string) (string, error) {
	if !catalog.ValidVersion(v) {
		return "", fmt.Errorf("unreadable version %q", v)
	}
	return v, nil
}

var tagRe = regexp.MustCompile(`/releases/tag/[^/]*?([0-9][^/]*)$`)

// githubLatest follows the page of the latest release to its tag. The API has
// the same answer, but limits who has no token to 60 requests an hour.
func githubLatest(repo string) func(context.Context, *client) (string, error) {
	return func(ctx context.Context, c *client) (string, error) {
		_, final, err := c.request(ctx, http.MethodHead, "https://github.com/"+repo+"/releases/latest")
		if err != nil {
			return "", err
		}
		m := tagRe.FindStringSubmatch(final.Path)
		if m == nil {
			return "", fmt.Errorf("%s has no latest release with a version in its tag", repo)
		}
		return cleaned(m[1])
	}
}

func brewLatest(formula string) func(context.Context, *client) (string, error) {
	return func(ctx context.Context, c *client) (string, error) {
		var out struct {
			Versions struct {
				Stable string `json:"stable"`
			} `json:"versions"`
		}
		if err := c.json(ctx, "https://formulae.brew.sh/api/formula/"+url.PathEscape(formula)+".json", &out); err != nil {
			return "", err
		}
		return cleaned(out.Versions.Stable)
	}
}

func pypiLatest(pkg string) func(context.Context, *client) (string, error) {
	return func(ctx context.Context, c *client) (string, error) {
		var out struct {
			Info struct {
				Version string `json:"version"`
			} `json:"info"`
		}
		if err := c.json(ctx, "https://pypi.org/pypi/"+url.PathEscape(pkg)+"/json", &out); err != nil {
			return "", err
		}
		return cleaned(out.Info.Version)
	}
}

// aptLatest is the newest version of the package in the index. The index keeps
// the old ones too, in no promised order.
func aptLatest(up catalog.Upstream) func(context.Context, *client) (string, error) {
	return func(ctx context.Context, c *client) (string, error) {
		data, err := c.get(ctx, up.Apt)
		if err != nil {
			return "", err
		}
		var pkg, newest string
		sc := bufio.NewScanner(bytes.NewReader(data))
		sc.Buffer(nil, maxBody)
		for sc.Scan() {
			line := sc.Text()
			if line == "" {
				pkg = ""
			} else if v, ok := strings.CutPrefix(line, "Package: "); ok {
				pkg = v
			} else if v, ok := strings.CutPrefix(line, "Version: "); ok && pkg == up.Package {
				if _, rest, epoch := strings.Cut(v, ":"); epoch {
					v = rest // the catalog leaves the Debian epoch out
				}
				if newest == "" || catalog.VersionLess(newest, v) {
					newest = v
				}
			}
		}
		if err := sc.Err(); err != nil {
			return "", err
		}
		if newest == "" {
			return "", fmt.Errorf("no package %s in %s", up.Package, up.Apt)
		}
		return cleaned(newest)
	}
}

// client asks the vendors, each address only once: the Docker index alone
// answers for three software.
type client struct {
	http  *http.Client
	pause time.Duration // before the second try; the third waits twice as long

	mu   sync.Mutex
	gets map[string]func() ([]byte, error)
}

func newClient(h *http.Client, pause time.Duration) *client {
	return &client{http: h, pause: pause, gets: map[string]func() ([]byte, error){}}
}

// maxBody is far above any index or JSON the catalog uses.
const maxBody = 64 << 20

const tries = 3

func (c *client) json(ctx context.Context, addr string, out any) error {
	data, err := c.get(ctx, addr)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("read %s: %w", addr, err)
	}
	return nil
}

func (c *client) get(ctx context.Context, addr string) ([]byte, error) {
	c.mu.Lock()
	once, ok := c.gets[addr]
	if !ok {
		once = sync.OnceValues(func() ([]byte, error) {
			data, _, err := c.request(ctx, http.MethodGet, addr)
			return data, err
		})
		c.gets[addr] = once
	}
	c.mu.Unlock()
	return once()
}

// request returns the body and the address it ended at after the redirects.
func (c *client) request(ctx context.Context, method, addr string) ([]byte, *url.URL, error) {
	for try := 1; ; try++ {
		data, final, again, err := c.once(ctx, method, addr)
		if err == nil || !again || try == tries {
			return data, final, err
		}
		select {
		case <-ctx.Done():
			return nil, nil, ctx.Err()
		case <-time.After(c.pause * time.Duration(try)):
		}
	}
}

// once makes one request; again says whether another try may work.
func (c *client) once(ctx context.Context, method, addr string) (data []byte, final *url.URL, again bool, err error) {
	req, err := http.NewRequestWithContext(ctx, method, addr, nil)
	if err != nil {
		return nil, nil, false, err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, nil, ctx.Err() == nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		again := resp.StatusCode >= 500 || resp.StatusCode == http.StatusTooManyRequests
		return nil, nil, again, fmt.Errorf("%s answered %s", addr, http.StatusText(resp.StatusCode))
	}
	data, err = io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil {
		return nil, nil, ctx.Err() == nil, fmt.Errorf("read %s: %w", addr, err)
	}
	if len(data) > maxBody {
		return nil, nil, false, errors.New(addr + " is too large")
	}
	return data, resp.Request.URL, false, nil
}
