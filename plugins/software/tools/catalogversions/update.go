package main

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"software/internal/catalog"
	"software/internal/fetch"
)

// change moves one version entry of the YAML to a newer version.
type change struct {
	from, to  string
	artifacts []moved
}

// moved is the new download of one platform.
type moved struct {
	platform         catalog.Platform
	oldURL, oldSHA   string
	newURL           string
	published        published
	downloadedSHA256 string
}

// downloadLimit is for all the downloads of one software together.
const downloadLimit = 30 * time.Minute

// update edits the YAML of name to the newest versions its vendors publish.
// Every download is compared with the hash the vendor publishes, and nothing
// is written unless all of them match and the result is a valid catalog entry.
func update(ctx context.Context, c *client, dir, name string, out io.Writer) error {
	cat, err := catalog.Load(os.DirFS(dir))
	if err != nil {
		return err
	}
	sw, ok := cat[name]
	if !ok {
		return fmt.Errorf("no software %s in the catalog", name)
	}
	changes, err := findChanges(ctx, c, sw)
	if err != nil {
		return err
	}
	if len(changes) == 0 {
		fmt.Fprintf(out, "%s is already at the newest version\n", name)
		return nil
	}

	file, err := fileOf(dir, name)
	if err != nil {
		return err
	}
	before, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	if err := c.verify(ctx, changes, out); err != nil {
		return err
	}
	after := string(before)
	for _, ch := range changes {
		if after, err = edit(after, ch); err != nil {
			return fmt.Errorf("%s: %w", file, err)
		}
	}
	if err := checkEntry(name, after, changes); err != nil {
		return err
	}
	if err := os.WriteFile(file, []byte(after), 0o644); err != nil {
		return err
	}
	for _, ch := range changes {
		fmt.Fprintf(out, "%s  %s -> %s\n", name, ch.from, ch.to)
	}
	fmt.Fprintf(out, "Review %s, run make catalog-check and test the install\n", file)
	return nil
}

// findChanges asks the vendors for the new versions of sw and their hashes.
func findChanges(ctx context.Context, c *client, sw catalog.Software) ([]change, error) {
	defer c.progress.show(func() string {
		return "Looking for the newest version of " + sw.Name + " and its published hashes"
	})()
	var changes []change
	for _, ch := range checksOf(map[string]catalog.Software{sw.Name: sw}) {
		r := c.run(ctx, ch)
		if r.err != nil {
			return nil, fmt.Errorf("%s: %w", r.source, r.err)
		}
		if r.status == byHand {
			return nil, fmt.Errorf("nothing here knows how to ask %s; update it by hand", r.source)
		}
		if r.status != outdated {
			continue
		}
		more, err := changesFor(ctx, c, sw, ch, r.latest)
		if err != nil {
			return nil, fmt.Errorf("%s %s: %w", sw.Name, r.latest, err)
		}
		changes = append(changes, more...)
	}
	return changes, nil
}

func fileOf(dir, name string) (string, error) {
	for _, pattern := range []string{name + ".yaml", filepath.Join("*", name+".yaml")} {
		if found, err := filepath.Glob(filepath.Join(dir, pattern)); err == nil && len(found) == 1 {
			return found[0], nil
		}
	}
	return "", fmt.Errorf("no file for %s in %s", name, dir)
}

// changesFor finds the new downloads behind one outdated check.
func changesFor(ctx context.Context, c *client, sw catalog.Software, ch check, latest string) ([]change, error) {
	v := sw.Versions[ch.version]
	if len(v.Artifacts) == 0 { // brew and uv check their own downloads
		return []change{{from: ch.version, to: latest}}, nil
	}
	if sw.Upstream != nil && strings.HasPrefix(ch.source, "apt ") {
		return aptChanges(ctx, c, sw)
	}
	one := change{from: ch.version, to: latest}
	for _, p := range sortedPlatforms(v) {
		a := v.Artifacts[p]
		if source, _ := vendorOf(v, a.URL); source != ch.source {
			return nil, fmt.Errorf("version %s also has a download from %s; update it by hand", ch.version, source)
		}
		m, err := publishedFor(ctx, c, p, a, ch.version, latest)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", p, err)
		}
		one.artifacts = append(one.artifacts, m)
	}
	return []change{one}, nil
}

func sortedPlatforms(v catalog.Version) []catalog.Platform {
	var out []catalog.Platform
	for p := range v.Artifacts {
		out = append(out, p)
	}
	slices.Sort(out)
	return out
}

// verify downloads every new file and compares it with what was published.
func (c *client) verify(ctx context.Context, changes []change, out io.Writer) error {
	ctx, cancel := context.WithTimeout(ctx, downloadLimit)
	defer cancel()
	// One minute is right for an index, not for hundreds of megabytes.
	h := *c.http
	h.Timeout = 0

	var files []*moved
	for i := range changes {
		for j := range changes[i].artifacts {
			m := &changes[i].artifacts[j]
			files = append(files, m)
			fmt.Fprintf(out, "Downloading %s\n", m.newURL)
		}
	}
	if len(files) == 0 { // brew and uv
		return nil
	}

	moving := newTransfers(len(files))
	stop := c.progress.show(moving.String)
	var wg sync.WaitGroup
	errs := make([]error, len(files))
	for i, m := range files {
		wg.Go(func() {
			var err error
			for try := 1; try <= tries; try++ {
				var again bool
				if m.downloadedSHA256, again, err = download(ctx, &h, *m, moving.at(i)); err == nil || !again {
					break
				}
				select {
				case <-ctx.Done():
				case <-time.After(c.pause * time.Duration(try)):
				}
			}
			if err != nil {
				errs[i] = fmt.Errorf("%s: %w", m.platform, err)
				return
			}
			moving.finish()
		})
	}
	wg.Wait()
	stop()
	if err := errors.Join(errs...); err != nil {
		return err
	}
	fmt.Fprintf(out, "All %d files match the published hashes\n", len(files))
	return nil
}

// download returns the sha256 of a file that matches what was published. A
// mismatch is final: again is only for a download that did not complete.
func download(ctx context.Context, h httpClient, m moved, progress func(done, total int64)) (sha string, again bool, err error) {
	dir, err := fetch.NewWorkdir()
	if err != nil {
		return "", false, err
	}
	defer func() { _ = dir.Close() }()
	f, err := fetch.Fetch(ctx, h, dir.Path(), m.newURL, "", progress)
	if err != nil {
		return "", ctx.Err() == nil, err
	}
	got, want := f.SHA256, m.published.sha256
	if want == "" {
		if got, err = sha1Of(f.Path); err != nil {
			return "", false, err
		}
		want = m.published.sha1
	}
	if want == "" || !strings.EqualFold(got, want) {
		return "", false, fmt.Errorf("%s does not match the published hash: want %q, got %s", m.newURL, want, got)
	}
	return f.SHA256, false, nil
}

func sha1Of(file string) (string, error) {
	f, err := os.Open(file)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	h := sha1.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// edit moves the entry of ch.from to ch.to in the text of the YAML, so that
// the comments and the order of the file stay.
func edit(text string, ch change) (string, error) {
	key := func(v string) *regexp.Regexp {
		return regexp.MustCompile(`(?m)^  "?` + regexp.QuoteMeta(v) + `"?:(\s|$)`)
	}
	if key(ch.to).MatchString(text) {
		return "", fmt.Errorf("version %s is already there; make it the recommended one by hand", ch.to)
	}
	at := key(ch.from).FindStringIndex(text)
	if at == nil {
		return "", fmt.Errorf("cannot find the entry of version %s", ch.from)
	}
	// The entry goes until a line that is not deeper than its key.
	end := len(text)
	pos := at[0]
	for i, line := range strings.SplitAfter(text[at[0]:], "\n") {
		if i > 0 && strings.TrimSpace(line) != "" && !strings.HasPrefix(line, "   ") {
			end = pos
			break
		}
		pos += len(line)
	}
	entry := bump(text[at[0]:end], ch.from, ch.to)
	for _, m := range ch.artifacts {
		// The version is already the new one in the addresses.
		old := bump(m.oldURL, ch.from, ch.to)
		if !strings.Contains(entry, old) || !strings.Contains(entry, m.oldSHA) && !strings.Contains(entry, m.downloadedSHA256) {
			return "", fmt.Errorf("cannot find the download of %s in version %s", m.platform, ch.from)
		}
		entry = replaceWord(entry, old, m.newURL)
		entry = strings.ReplaceAll(entry, m.oldSHA, m.downloadedSHA256)
	}
	text = text[:at[0]] + entry + text[end:]
	recommended := regexp.MustCompile(`(?m)^(recommended: "?)` + regexp.QuoteMeta(ch.from) + `("?\s*(?:#.*)?)$`)
	return recommended.ReplaceAllString(text, "${1}"+ch.to+"${2}"), nil
}

// bump replaces the version where it stands alone: 1.8.2 is not in 11.8.2, in
// 1.8.20 nor in 1.8.2.1.
func bump(s, from, to string) string {
	digit := func(i int) bool { return i >= 0 && i < len(s) && s[i] >= '0' && s[i] <= '9' }
	dot := func(i int) bool { return i >= 0 && i < len(s) && s[i] == '.' }
	var out strings.Builder
	for i := 0; i < len(s); {
		end := i + len(from)
		if strings.HasPrefix(s[i:], from) && !digit(i-1) && !(dot(i-1) && digit(i-2)) &&
			!digit(end) && !(dot(end) && digit(end+1)) {
			out.WriteString(to)
			i = end
			continue
		}
		out.WriteByte(s[i])
		i++
	}
	return out.String()
}

// replaceWord replaces old only at the end of a value, since one address may
// be the start of another.
func replaceWord(s, old, to string) string {
	re := regexp.MustCompile(regexp.QuoteMeta(old) + `(["\s]|$)`)
	return re.ReplaceAllStringFunc(s, func(m string) string { return to + m[len(old):] })
}

// checkEntry reads the edited YAML back: the edit works on text, so this is
// what proves each download ended up in its place.
func checkEntry(name, text string, changes []change) error {
	dir, err := os.MkdirTemp("", "catalog-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	if err := os.WriteFile(filepath.Join(dir, name+".yaml"), []byte(text), 0o600); err != nil {
		return err
	}
	cat, err := catalog.Load(os.DirFS(dir))
	if err != nil {
		return err
	}
	sw := cat[name]
	if errs := catalog.Validate(sw); len(errs) > 0 {
		return errors.Join(errs...)
	}
	for _, ch := range changes {
		v, ok := sw.Versions[ch.to]
		if _, old := sw.Versions[ch.from]; !ok || old {
			return fmt.Errorf("version %s did not take the place of %s", ch.to, ch.from)
		}
		for _, m := range ch.artifacts {
			if a := v.Artifacts[m.platform]; a.URL != m.newURL || a.SHA256 != m.downloadedSHA256 {
				return fmt.Errorf("version %s: the download of %s was not updated", ch.to, m.platform)
			}
		}
	}
	return nil
}
