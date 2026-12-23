package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"software/internal/catalog"
)

// vendors answers in place of the network. A page starting with "https://"
// is a redirect, and "503" is that status.
type vendors struct {
	mu    sync.Mutex
	pages map[string]string
	asked map[string]int
	// flaky is an address whose first request fails.
	flaky string
}

func (v *vendors) RoundTrip(req *http.Request) (*http.Response, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	addr := req.URL.String()
	v.asked[addr]++
	if v.flaky == addr && v.asked[addr] == 1 {
		return nil, errors.New("no such host")
	}
	resp := &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Request: req, Body: http.NoBody}
	page, ok := v.pages[addr]
	switch {
	case !ok:
		resp.StatusCode = http.StatusNotFound
	case page == "503":
		resp.StatusCode = http.StatusServiceUnavailable
	case strings.HasPrefix(page, "https://"):
		resp.StatusCode = http.StatusFound
		resp.Header.Set("Location", page)
	default:
		resp.Body = io.NopCloser(strings.NewReader(page))
	}
	return resp, nil
}

func newVendors(pages map[string]string) (*vendors, *client) {
	v := &vendors{pages: pages, asked: map[string]int{}}
	return v, newClient(&http.Client{Transport: v}, 0)
}

const index = "https://apt.example.com/Packages"

func testPages() map[string]string {
	return map[string]string{
		"https://github.com/old/tool/releases/latest":          "https://github.com/new/tool/releases/latest",
		"https://github.com/new/tool/releases/latest":          "https://github.com/new/tool/releases/tag/tool-1.10.0",
		"https://github.com/new/tool/releases/tag/tool-1.10.0": "page",
		"https://formulae.brew.sh/api/formula/thing.json":      `{"versions":{"stable":"3.0.0"}}`,
		"https://pypi.org/pypi/poetry/json":                    `{"info":{"version":"2.5.3"}}`,
		index:                                                  "Package: thing\nVersion: 5:3.10.0-1\n\nPackage: other\nVersion: 9.0\n\nPackage: thing\nVersion: 5:3.9.0-1\n",
	}
}

func TestLatest_OfEachSource(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		latest func(context.Context, *client) (string, error)
		want   string
	}{
		"github, moved":     {githubLatest("old/tool"), "1.10.0"},
		"brew":              {brewLatest("thing"), "3.0.0"},
		"pypi":              {pypiLatest("poetry"), "2.5.3"},
		"apt, any order":    {aptLatest(catalog.Upstream{Apt: index, Package: "thing"}), "3.10.0-1"},
		"apt, not in it":    {aptLatest(catalog.Upstream{Apt: index, Package: "none"}), ""},
		"github, not found": {githubLatest("no/release"), ""},
	} {
		_, c := newVendors(testPages())
		got, err := tc.latest(context.Background(), c)
		if got != tc.want || (err == nil) != (tc.want != "") {
			t.Errorf("%s: %q, %v; want %q", name, got, err, tc.want)
		}
	}
}

func TestLatest_RefusesAVersionThatIsNotOne(t *testing.T) {
	t.Parallel()
	_, c := newVendors(map[string]string{"https://pypi.org/pypi/x/json": `{"info":{"version":"1.0\u001b[31m"}}`})
	if v, err := pypiLatest("x")(context.Background(), c); err == nil {
		t.Errorf("got %q", v)
	}
}

func TestCompare(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ have, latest, want string }{
		{"1.9.0", "1.10.0", outdated},
		{"1.10.0", "1.10.0", upToDate},
		{"159.0.1", "159.0.1-1", upToDate},
		{"29.10.2-1~ubuntu", "29.10.2-2~ubuntu", outdated},
		{"1.10.0", "1.9.0", ahead},
	} {
		if got := compare(tc.have, tc.latest); got != tc.want {
			t.Errorf("compare(%s, %s) = %s, want %s", tc.have, tc.latest, got, tc.want)
		}
	}
}

func TestChecksOf_OnePerSource(t *testing.T) {
	t.Parallel()
	artifact := func(format, url string) map[catalog.Platform]catalog.Artifact {
		return map[catalog.Platform]catalog.Artifact{"linux/amd64": {Format: format, URL: url}}
	}
	got := checksOf(map[string]catalog.Software{"thing": {
		Recommended: "2.0", Upstream: &catalog.Upstream{Apt: index, Package: "thing"},
		Versions: map[string]catalog.Version{
			"2.0": {Source: "url", Artifacts: artifact("deb", "https://apt.example.com/thing_2.0.deb")},
			"3.0": {Source: "url", Artifacts: artifact("deb", "https://apt.example.com/thing_3.0.deb")},
			"1.0": {Source: "github", Artifacts: artifact("zip", "https://github.com/a/thing/releases/download/1.0/x.zip")},
			"1.1": {Source: "github", Artifacts: artifact("zip", "https://github.com/a/thing/releases/download/1.1/x.zip")},
			"1.2": {Source: "github", Revoked: true, Artifacts: artifact("zip", "https://github.com/a/thing/releases/download/1.2/x.zip")},
			"2.1": {Source: "brew", Formula: "thing"},
			"0.9": {Source: "url", Artifacts: artifact("dmg", "https://dl.example.com/x.dmg")},
		},
	}})
	var lines []string
	for _, c := range got {
		line := c.source + " " + c.version
		if c.latest == nil {
			line += " by hand"
		}
		lines = append(lines, line)
	}
	want := "GitHub a/thing 1.1, apt thing 2.0, brew thing 2.1, dl.example.com 0.9 by hand"
	if strings.Join(lines, ", ") != want {
		t.Errorf("checks = %v\nwant %s", lines, want)
	}
}

// writeCatalog has one software per outcome.
func writeCatalog(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	entry := func(name, version, body string) {
		data := "name: " + name + "\nkind: cli\nrecommended: \"" + version + "\"\n" + body
		if err := os.WriteFile(filepath.Join(dir, name+".yaml"), []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	download := func(url, format string) string {
		return "    artifacts:\n      linux/amd64: {url: \"" + url + "\", format: " + format + "}\n"
	}
	entry("a-tool", "1.9.0", "versions:\n  1.9.0:\n    source: github\n"+download("https://github.com/old/tool/releases/download/1.9.0/x", "binary"))
	entry("b-hand", "1.0.0", "versions:\n  1.0.0:\n    source: url\n"+download("https://dl.example.com/x", "binary"))
	entry("c-poetry", "2.5.3", "versions:\n  2.5.3:\n    source: uv\n    package: poetry\n")
	entry("d-thing", "3.10.0-1", "upstream: {apt: \""+index+"\", package: thing}\nversions:\n  3.10.0-1:\n    source: url\n"+download("https://apt.example.com/x.deb", "deb"))
	entry("e-other", "9.0", "upstream: {apt: \""+index+"\", package: other}\nversions:\n  \"9.0\":\n    source: url\n"+download("https://apt.example.com/y.deb", "deb"))
	return dir
}

func TestRun_ShowsWhatNeedsWorkFirst(t *testing.T) {
	t.Parallel()
	v, c := newVendors(testPages())
	v.flaky = index // a failure that goes away is not reported
	var out, errOut bytes.Buffer
	if code := run(context.Background(), []string{writeCatalog(t)}, c, &out, &errOut); code != 0 {
		t.Fatalf("code = %d, stderr = %s", code, &errOut)
	}
	var names []string
	for line := range strings.Lines(out.String()) {
		names = append(names, strings.Fields(line)[0])
	}
	if got := strings.Join(names, " "); got != "SOFTWARE a-tool b-hand c-poetry d-thing e-other" {
		t.Errorf("order = %s\n%s", got, &out)
	}
	if !strings.Contains(out.String(), "1.9.0     1.10.0") || !strings.Contains(errOut.String(), "1 outdated, 1 to check by hand, 0 failed") {
		t.Errorf("stdout:\n%s\nstderr:\n%s", &out, &errOut)
	}
	if v.asked[index] != 2 { // one failure and one answer, for two software
		t.Errorf("index asked %d times", v.asked[index])
	}
}

func TestRun_AFailedSourceDoesNotHideTheOthers(t *testing.T) {
	t.Parallel()
	pages := testPages()
	pages[index] = "503"
	v, c := newVendors(pages)
	var out, errOut bytes.Buffer
	if code := run(context.Background(), []string{writeCatalog(t)}, c, &out, &errOut); code != 1 {
		t.Errorf("code = %d", code)
	}
	if !strings.Contains(out.String(), "outdated") || strings.Count(out.String(), failed) != 2 ||
		!strings.Contains(errOut.String(), "error: d-thing: "+index+" answered Service Unavailable") {
		t.Errorf("stdout:\n%s\nstderr:\n%s", &out, &errOut)
	}
	if v.asked[index] != tries {
		t.Errorf("index asked %d times, want %d", v.asked[index], tries)
	}
}
