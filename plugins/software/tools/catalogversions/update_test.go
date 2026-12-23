package main

import (
	"bytes"
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"software/internal/catalog"
)

func sha(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

func sha1Hex(s string) string {
	h := sha1.Sum([]byte(s))
	return strings.ToUpper(hex.EncodeToString(h[:]))
}

// runUpdate updates name from text and returns the file after it.
func runUpdate(t *testing.T, name, text string, pages map[string]string) (after string, code int, stderr string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "group"), 0o755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "group", name+".yaml")
	if err := os.WriteFile(file, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	_, c := newFakeNet(pages)
	var out, errOut bytes.Buffer
	code = run(context.Background(), []string{"update", dir, name}, c, &out, &errOut)
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	return string(data), code, errOut.String()
}

var (
	oldSHA  = strings.Repeat("a", 64)
	keepSHA = strings.Repeat("b", 64)
)

var toolYAML = `name: tool
kind: cli
# why this one
recommended: 1.9.0
versions:
  1.9.0: # newest
    source: github
    artifacts:
      linux/amd64:
        url: https://github.com/a/tool/releases/download/v1.9.0/tool_1.9.0_linux.tar.gz
        sha256: ` + oldSHA + `
        format: tar.gz
        bin: [tool_1.9.0_linux/tool]
  # the last one for old machines
  1.1.9:
    source: github
    os:
      ubuntu: "<24.04"
    artifacts:
      linux/amd64:
        url: https://github.com/a/tool/releases/download/v1.1.9/tool_1.1.9_linux.tar.gz
        sha256: ` + keepSHA + `
        format: tar.gz
        bin: [tool_1.1.9_linux/tool]
`

func toolPages(digest string) map[string]string {
	const asset = "https://github.com/a/tool/releases/download/v1.10.0/tool_1.10.0_linux.tar.gz"
	return map[string]string{
		"https://github.com/a/tool/releases/latest":                 "https://github.com/a/tool/releases/tag/v1.10.0",
		"https://github.com/a/tool/releases/tag/v1.10.0":            "page",
		"https://api.github.com/repos/a/tool/releases/tags/v1.10.0": `{"assets":[{"name":"tool_1.10.0_linux.tar.gz","digest":"sha256:` + digest + `"}]}`,
		asset: "new file",
	}
}

func TestUpdate_ChangesOnlyTheNewestEntry(t *testing.T) {
	t.Parallel()
	after, code, stderr := runUpdate(t, "tool", toolYAML, toolPages(sha("new file")))
	want := strings.ReplaceAll(strings.ReplaceAll(toolYAML, "1.9.0", "1.10.0"), oldSHA, sha("new file"))
	if code != 0 || after != want {
		t.Errorf("code = %d, stderr = %s\n%s", code, stderr, after)
	}
}

func TestUpdate_WritesNothingWhenItCannotBeSure(t *testing.T) {
	t.Parallel()
	missing := toolPages(sha("new file"))
	missing["https://api.github.com/repos/a/tool/releases/tags/v1.10.0"] = `{"assets":[]}`
	for name, tc := range map[string]struct {
		text  string
		pages map[string]string
		want  string
	}{
		"another hash":     {toolYAML, toolPages(sha("other")), "does not match the published hash"},
		"no hash":          {toolYAML, toolPages(""), "publishes no hash"},
		"renamed file":     {toolYAML, missing, "has no file tool_1.10.0_linux.tar.gz"},
		"source tarball":   {strings.ReplaceAll(toolYAML, "releases/download", "archive/refs"), toolPages(sha("new file")), "publishes no hash"},
		"already in there": {strings.ReplaceAll(toolYAML, "1.1.9", "1.10.0"), toolPages(sha("new file")), "already there"},
	} {
		after, code, stderr := runUpdate(t, "tool", tc.text, tc.pages)
		if code != 1 || after != tc.text || !strings.Contains(stderr, tc.want) || !strings.Contains(stderr, "nothing was changed") {
			t.Errorf("%s: code = %d, changed = %v, stderr = %s", name, code, after != tc.text, stderr)
		}
	}
}

func TestUpdate_AptEachUbuntuAndArchitecture(t *testing.T) {
	t.Parallel()
	text := "name: thing\nkind: cli\nupstream:\n  apt: https://apt.example.com/deb/dists/resolute/stable/binary-amd64/Packages\n  package: thing-pkg\nrecommended: 1.0-1~resolute\nversions:\n"
	pages := map[string]string{"https://formulae.brew.sh/api/formula/thing.json": `{"versions":{"stable":"2.0"}}`}
	for _, u := range []string{"resolute", "noble"} {
		text += "  1.0-1~" + u + ":\n    source: url\n    artifacts:\n"
		for _, arch := range []string{"amd64", "arm64"} {
			text += "      linux/" + arch + ":\n        url: https://apt.example.com/deb/pool/thing_1.0-1~" + u + "_" + arch + ".deb\n        sha256: " + sha("old"+u+arch) + "\n        format: deb\n        scope: system\n"
			file := "pool/thing_2.0-1~" + u + "_" + arch + ".deb"
			pages["https://apt.example.com/deb/"+file] = "new" + u + arch
			pages["https://apt.example.com/deb/dists/"+u+"/stable/binary-"+arch+"/Packages"] = "Package: thing-pkg\nVersion: 5:1.0-1~" + u + "\nFilename: x\n\n" +
				"Package: thing-pkg\nVersion: 5:2.0-1~" + u + "\nFilename: " + file + "\nSHA256: " + sha("new"+u+arch) + "\n"
		}
	}
	text += "  \"1.0\":\n    source: brew\n    formula: thing\n"
	want := strings.ReplaceAll(strings.ReplaceAll(text, "1.0-1~", "2.0-1~"), `"1.0"`, `"2.0"`)
	for _, k := range []string{"resoluteamd64", "resolutearm64", "nobleamd64", "noblearm64"} {
		want = strings.ReplaceAll(want, sha("old"+k), sha("new"+k))
	}
	if after, code, stderr := runUpdate(t, "thing", text, pages); code != 0 || after != want {
		t.Errorf("code = %d, stderr = %s\n%s", code, stderr, after)
	}

	pages["https://apt.example.com/deb/dists/noble/stable/binary-arm64/Packages"] = "Package: thing-pkg\nVersion: 1.0-1~noble\n"
	if after, code, stderr := runUpdate(t, "thing", text, pages); code != 1 || after != text || !strings.Contains(stderr, "try again later") {
		t.Errorf("late architecture: code = %d, stderr = %s", code, stderr)
	}
}

func TestPublishedFor_EachVendor(t *testing.T) {
	t.Parallel()
	const (
		claude  = "https://storage.googleapis.com/x/claude-code-releases/"
		docker  = "https://desktop.docker.com/linux/main/amd64/"
		toolbox = "https://download.jetbrains.com/toolbox/jetbrains-toolbox-"
		code    = "https://vscode.download.prss.microsoft.com/dbazure/download/stable/"
		postman = "https://dl.pstmn.io/download/version/"
	)
	pages := map[string]string{
		claude + "2.0.0/manifest.json":                                                 `{"platforms":{"linux-x64":{"checksum":"c1"}}}`,
		"https://formulae.brew.sh/api/cask/docker-desktop.json":                        `{"version":"2.0.0,222"}`,
		docker + "222/checksums.txt":                                                   "zz *other.rpm\nd1 *docker-desktop-amd64.deb\n",
		toolbox + "2.0.0.tar.gz.sha256":                                                "j1 *jetbrains-toolbox-2.0.0.tar.gz",
		"https://update.code.visualstudio.com/api/versions/2.0.0/linux-deb-x64/stable": `{"url":"` + code + `new/code_2.0.0-2_amd64.deb","sha256hash":"v1"}`,
		"https://dl.pstmn.io/changelog?channel=stable&platform=linux64":                `{"changelog":[{"name":"2.0.0-rc1","assets":[{"hash":"no"}]},{"name":"2.0.0","assets":[{"hash":"p1"}]}]}`,
	}
	for _, tc := range []struct {
		url, newURL string
		want        published
	}{
		{claude + "1.0.0/linux-x64/claude", claude + "2.0.0/linux-x64/claude", published{sha256: "c1"}},
		{docker + "111/docker-desktop-amd64.deb", docker + "222/docker-desktop-amd64.deb", published{sha256: "d1"}},
		{toolbox + "1.0.0.tar.gz", toolbox + "2.0.0.tar.gz", published{sha256: "j1"}},
		{code + "old/code_1.0.0-1_amd64.deb", code + "new/code_2.0.0-2_amd64.deb", published{sha256: "v1"}},
		{postman + "1.0.0/linux64", postman + "2.0.0/linux64", published{sha1: "p1"}},
	} {
		_, c := newFakeNet(pages)
		m, err := publishedFor(context.Background(), c, "linux/amd64", catalog.Artifact{URL: tc.url}, "1.0.0", "2.0.0")
		if err != nil || m.newURL != tc.newURL || m.published != tc.want {
			t.Errorf("%s: %+v, %v", tc.url, m, err)
		}
	}
}

func TestDownload_ChecksSHA1WhenThatIsAllThereIs(t *testing.T) {
	t.Parallel()
	_, c := newFakeNet(map[string]string{"https://dl.example.com/x": "file"})
	m := moved{newURL: "https://dl.example.com/x", published: published{sha1: sha1Hex("file")}}
	if got, _, err := download(context.Background(), c.http, m, nil); err != nil || got != sha("file") {
		t.Errorf("got %s, %v", got, err)
	}
	m.published.sha1 = sha1Hex("other")
	if got, again, err := download(context.Background(), c.http, m, nil); err == nil || again || got != "" {
		t.Errorf("mismatch: got %q, again = %v, %v", got, again, err)
	}
}

func TestBump(t *testing.T) {
	t.Parallel()
	const in = "/1.8.2/1.8.2_x v1.8.2.tar.gz 11.8.2 1.8.20 1.8.2.1 3.1.8.2"
	if got := bump(in, "1.8.2", "1.9.0"); got != "/1.9.0/1.9.0_x v1.9.0.tar.gz 11.8.2 1.8.20 1.8.2.1 3.1.8.2" {
		t.Errorf("got %s", got)
	}
}

func TestUpdateAll_OneThatFailsDoesNotStopTheOthers(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	write := func(name, text string) {
		if err := os.WriteFile(filepath.Join(dir, name+".yaml"), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	read := func(name string) string {
		data, err := os.ReadFile(filepath.Join(dir, name+".yaml"))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	noHash := strings.ReplaceAll(strings.Replace(toolYAML, "name: tool", "name: a-source", 1), "releases/download", "archive/refs")
	current := strings.ReplaceAll(strings.Replace(toolYAML, "name: tool", "name: b-current", 1), "1.9.0", "1.10.0")
	write("a-source", noHash)
	write("b-current", current)
	write("tool", toolYAML)

	_, c := newFakeNet(toolPages(sha("new file")))
	var out, errOut bytes.Buffer
	code := run(context.Background(), []string{"update", dir}, c, &out, &errOut)
	if code != 1 || !strings.Contains(errOut.String(), "a-source was not changed: ") || strings.Contains(errOut.String(), "\ntool") {
		t.Errorf("code = %d, stderr = %s", code, &errOut)
	}
	if read("a-source") != noHash || read("b-current") != current || !strings.Contains(read("tool"), "recommended: 1.10.0") {
		t.Errorf("wrong files changed:\n%s", &out)
	}
	if !strings.Contains(out.String(), "SOFTWARE") || !strings.Contains(out.String(), "tool  1.9.0 -> 1.10.0") {
		t.Errorf("stdout = %s", &out)
	}
}
