// Package fetch downloads artifacts into a private directory under /tmp and
// checks their sha256 before anything else touches them.
package fetch

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"strings"
	"sync"
)

const (
	// tmpRoot is the literal /tmp, not os.TempDir(): $TMPDIR may point
	// somewhere the user did not expect downloads to land.
	tmpRoot      = "/tmp"
	maxRedirects = 10
)

// Workdir is a fresh 0700 directory under /tmp that holds one run's downloads.
type Workdir struct {
	path string
	mu   sync.Mutex
}

// NewWorkdir creates /tmp/mb-software-*.
func NewWorkdir() (*Workdir, error) {
	p, err := os.MkdirTemp(tmpRoot, "mb-software-")
	if err != nil {
		return nil, fmt.Errorf("create work dir: %w", err)
	}
	// MkdirTemp already uses 0700; chmod guards against future changes.
	if err := os.Chmod(p, 0o700); err != nil {
		_ = os.RemoveAll(p)
		return nil, fmt.Errorf("secure work dir: %w", err)
	}
	return &Workdir{path: p}, nil
}

// Path returns the directory path.
func (w *Workdir) Path() string { return w.path }

// Close removes the directory and everything in it. It is safe to call more
// than once.
func (w *Workdir) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.path == "" {
		return nil
	}
	if err := os.RemoveAll(w.path); err != nil {
		return err
	}
	w.path = ""
	return nil
}

// File is a downloaded file and the sha256 of its content (lowercase hex).
type File struct {
	Path, SHA256 string
}

// redirectPolicy refuses non-https hops and caps the chain length.
func redirectPolicy(req *http.Request, via []*http.Request) error {
	if len(via) >= maxRedirects {
		return fmt.Errorf("stopped after %d redirects", maxRedirects)
	}
	if req.URL.Scheme != "https" {
		return fmt.Errorf("refusing redirect to non-https URL %q", req.URL.Redacted())
	}
	return nil
}

// NewClient returns an HTTP client that only follows https redirects, at most
// 10 of them.
func NewClient() *http.Client {
	return &http.Client{CheckRedirect: redirectPolicy}
}

// withRedirectPolicy copies the client so redirectPolicy always runs first,
// then the caller's own CheckRedirect (or Go's default cap when it has none).
func withRedirectPolicy(c *http.Client) *http.Client {
	if c == nil {
		return NewClient()
	}
	cp := *c
	inner := c.CheckRedirect
	cp.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if err := redirectPolicy(req, via); err != nil {
			return err
		}
		if inner != nil {
			return inner(req, via)
		}
		return nil
	}
	return &cp
}

// Fetch downloads rawURL into dir and returns the file with its sha256. An
// empty wantSHA256 only computes the hash. On any error the partial file is
// removed. progress, which may be nil, gets the bytes so far and the total, -1
// when the server does not tell it.
func Fetch(ctx context.Context, client *http.Client, dir, rawURL, wantSHA256 string, progress func(done, total int64)) (File, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return File{}, fmt.Errorf("invalid URL: %w", err)
	}
	if u.Scheme != "https" {
		return File{}, fmt.Errorf("refusing non-https URL %q", u.Redacted())
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return File{}, fmt.Errorf("build request: %w", err)
	}
	resp, err := withRedirectPolicy(client).Do(req)
	if err != nil {
		return File{}, fmt.Errorf("download %s: %w", u.Redacted(), err)
	}
	defer resp.Body.Close()
	// Defense in depth: the final response must have come over https.
	if resp.Request == nil || resp.Request.URL.Scheme != "https" {
		return File{}, fmt.Errorf("download %s: response not served over https", u.Redacted())
	}
	if resp.StatusCode != http.StatusOK {
		return File{}, fmt.Errorf("download %s: unexpected status %s", u.Redacted(), resp.Status)
	}

	// O_EXCL: never write through a pre-existing file or symlink.
	dest := path.Join(dir, fileName(u))
	out, err := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return File{}, fmt.Errorf("create %s: %w", dest, err)
	}
	fail := func(err error) (File, error) {
		_ = out.Close()
		_ = os.Remove(dest)
		return File{}, err
	}

	h := sha256.New()
	to := []io.Writer{out, h}
	if progress != nil {
		to = append(to, &counter{total: resp.ContentLength, report: progress})
	}
	if _, err := io.Copy(io.MultiWriter(to...), resp.Body); err != nil {
		return fail(fmt.Errorf("download %s: %w", u.Redacted(), err))
	}
	if err := ctx.Err(); err != nil {
		return fail(err)
	}
	got := hex.EncodeToString(h.Sum(nil))
	if want := strings.ToLower(strings.TrimSpace(wantSHA256)); want != "" && want != got {
		return fail(errors.New("sha256 mismatch: want " + want + ", got " + got))
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(dest)
		return File{}, fmt.Errorf("write %s: %w", dest, err)
	}
	return File{Path: dest, SHA256: got}, nil
}

type counter struct {
	done, total int64
	report      func(done, total int64)
}

func (c *counter) Write(p []byte) (int, error) {
	c.done += int64(len(p))
	c.report(c.done, c.total)
	return len(p), nil
}

// fileName derives a safe single-component name from the URL path. The name is
// taken from the escaped path and then decoded, so an encoded separator
// (%2F, %5C) is caught instead of becoming a subpath.
func fileName(u *url.URL) string {
	const fallback = "download"
	name, err := url.PathUnescape(path.Base(u.EscapedPath()))
	if err != nil || name == "" || name == "." || name == "/" ||
		strings.ContainsAny(name, "/\\\x00") || strings.Contains(name, "..") {
		return fallback
	}
	return name
}
