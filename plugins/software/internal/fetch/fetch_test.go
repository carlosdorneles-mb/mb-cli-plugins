package fetch

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

const payload = "hello software plugin"

func sum(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

// tlsClient trusts the test server and applies the production redirect policy.
func tlsClient(srv *httptest.Server) *http.Client {
	c := srv.Client()
	c.CheckRedirect = NewClient().CheckRedirect
	return c
}

func newDir(t *testing.T) *Workdir {
	t.Helper()
	w, err := NewWorkdir()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = w.Close() })
	return w
}

func TestFetch_ComputesAndMatchesSHA256(t *testing.T) {
	t.Parallel()
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(payload))
	}))
	t.Cleanup(srv.Close)

	tests := []struct {
		name string
		want string
	}{
		{"compute only", ""},
		{"lowercase match", sum(payload)},
		{"uppercase match", strings.ToUpper(sum(payload))},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// O_EXCL refuses to reuse a name, so each case gets its own dir.
			dir := newDir(t)
			f, err := Fetch(context.Background(), tlsClient(srv), dir.Path(), srv.URL+"/tool.tar.gz", tt.want, nil)
			if err != nil {
				t.Fatal(err)
			}
			if f.SHA256 != sum(payload) {
				t.Fatalf("sha = %s", f.SHA256)
			}
			if filepath.Dir(f.Path) != dir.Path() || filepath.Base(f.Path) != "tool.tar.gz" {
				t.Fatalf("path = %s", f.Path)
			}
			b, err := os.ReadFile(f.Path)
			if err != nil || string(b) != payload {
				t.Fatalf("content = %q, %v", b, err)
			}
		})
	}
}

func TestFetch_MismatchRemovesFile(t *testing.T) {
	t.Parallel()
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(payload))
	}))
	t.Cleanup(srv.Close)
	dir := newDir(t)

	want := strings.Repeat("0", 64)
	_, err := Fetch(context.Background(), tlsClient(srv), dir.Path(), srv.URL+"/x.bin", want, nil)
	if err == nil {
		t.Fatal("want error")
	}
	exp := "sha256 mismatch: want " + want + ", got " + sum(payload)
	if err.Error() != exp {
		t.Fatalf("err = %q, want %q", err, exp)
	}
	entries, _ := os.ReadDir(dir.Path())
	if len(entries) != 0 {
		t.Fatalf("leftover files: %v", entries)
	}
}

func TestFetch_RefusesPlainHTTP(t *testing.T) {
	t.Parallel()
	hit := false
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hit = true }))
	t.Cleanup(srv.Close)
	dir := newDir(t)

	for _, u := range []string{srv.URL + "/x", "ftp://example.com/x", "file:///etc/passwd", "/x"} {
		if _, err := Fetch(context.Background(), srv.Client(), dir.Path(), u, "", nil); err == nil {
			t.Fatalf("%s: want error", u)
		}
	}
	if hit {
		t.Fatal("plain http server was contacted")
	}
}

func TestFetch_RefusesRedirectToHTTP(t *testing.T) {
	t.Parallel()
	plainHit := false
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		plainHit = true
		_, _ = w.Write([]byte(payload))
	}))
	t.Cleanup(plain.Close)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, plain.URL+"/x", http.StatusFound)
	}))
	t.Cleanup(srv.Close)
	dir := newDir(t)

	_, err := Fetch(context.Background(), tlsClient(srv), dir.Path(), srv.URL+"/x", "", nil)
	if err == nil {
		t.Fatal("want error")
	}
	if plainHit {
		t.Fatal("redirect to http was followed")
	}
	entries, _ := os.ReadDir(dir.Path())
	if len(entries) != 0 {
		t.Fatalf("leftover files: %v", entries)
	}
}

func TestFetch_RefusesRedirectToHTTPWithBareClient(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	plainHits := 0
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		plainHits++
		mu.Unlock()
		_, _ = w.Write([]byte(payload))
	}))
	t.Cleanup(plain.Close)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, plain.URL+"/x", http.StatusFound)
	}))
	t.Cleanup(srv.Close)
	dir := newDir(t)

	// srv.Client() has no redirect policy of its own: Fetch must add it.
	if _, err := Fetch(context.Background(), srv.Client(), dir.Path(), srv.URL+"/x", "", nil); err == nil {
		t.Fatal("want error")
	}
	mu.Lock()
	defer mu.Unlock()
	if plainHits != 0 {
		t.Fatalf("plain server got %d requests", plainHits)
	}
	entries, _ := os.ReadDir(dir.Path())
	if len(entries) != 0 {
		t.Fatalf("leftover files: %v", entries)
	}
}

func TestFetch_CapsRedirects(t *testing.T) {
	t.Parallel()
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/loop", http.StatusFound)
	}))
	t.Cleanup(srv.Close)
	dir := newDir(t)

	if _, err := Fetch(context.Background(), tlsClient(srv), dir.Path(), srv.URL+"/loop", "", nil); err == nil {
		t.Fatal("want error")
	}
}

func TestFetch_FollowsHTTPSRedirect(t *testing.T) {
	t.Parallel()
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/start" {
			http.Redirect(w, r, "/final.bin", http.StatusFound)
			return
		}
		_, _ = w.Write([]byte(payload))
	}))
	t.Cleanup(srv.Close)
	dir := newDir(t)

	f, err := Fetch(context.Background(), tlsClient(srv), dir.Path(), srv.URL+"/start", sum(payload), nil)
	if err != nil {
		t.Fatal(err)
	}
	if f.SHA256 != sum(payload) {
		t.Fatalf("sha = %s", f.SHA256)
	}
}

func TestFetch_BadStatusLeavesNothing(t *testing.T) {
	t.Parallel()
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte("nope"))
	}))
	t.Cleanup(srv.Close)
	dir := newDir(t)

	if _, err := Fetch(context.Background(), tlsClient(srv), dir.Path(), srv.URL+"/x", "", nil); err == nil {
		t.Fatal("want error")
	}
	entries, _ := os.ReadDir(dir.Path())
	if len(entries) != 0 {
		t.Fatalf("leftover files: %v", entries)
	}
}

func TestFetch_ContextCancelMidBodyLeavesNothing(t *testing.T) {
	t.Parallel()
	started := make(chan struct{})
	var once sync.Once
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "1000000")
		_, _ = w.Write([]byte(payload))
		w.(http.Flusher).Flush()
		once.Do(func() { close(started) })
		<-r.Context().Done()
	}))
	t.Cleanup(srv.Close)
	dir, err := NewWorkdir()
	if err != nil {
		t.Fatal(err)
	}
	path := dir.Path()

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		<-started
		time.Sleep(50 * time.Millisecond)
		cancel()
	}()
	if _, err := Fetch(ctx, tlsClient(srv), path, srv.URL+"/big.bin", "", nil); err == nil {
		t.Fatal("want error")
	}
	entries, _ := os.ReadDir(path)
	if len(entries) != 0 {
		t.Fatalf("partial file left: %v", entries)
	}
	if err := dir.Close(); err != nil {
		t.Fatal(err)
	}
	tmp, _ := os.ReadDir("/tmp")
	for _, e := range tmp {
		if filepath.Join("/tmp", e.Name()) == path {
			t.Fatalf("%s still exists", path)
		}
	}
}

func TestFetch_FileNameIsSanitized(t *testing.T) {
	t.Parallel()
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(payload))
	}))
	t.Cleanup(srv.Close)
	dir := newDir(t)

	tests := []struct{ url, want string }{
		{"/a/b/tool.zip", "tool.zip"},
		{"/", "download"},
		{"", "download"},
		{"/a/..", "download"},
		{"/a/%2e%2e", "download"},
		{"/a/..%2Fevil", "download"},
		{"/a/x%5Cy", "download"},
		{"/a/tool.zip?x=../y", "tool.zip"},
	}
	for _, tt := range tests {
		t.Run(tt.url, func(t *testing.T) {
			f, err := Fetch(context.Background(), tlsClient(srv), dir.Path(), srv.URL+tt.url, "", nil)
			if err != nil {
				t.Fatal(err)
			}
			if filepath.Dir(f.Path) != dir.Path() {
				t.Fatalf("escaped dir: %s", f.Path)
			}
			if got := filepath.Base(f.Path); got != tt.want {
				t.Fatalf("name = %q, want %q", got, tt.want)
			}
			_ = os.Remove(f.Path)
		})
	}
}

func TestWorkdir_CloseIsIdempotentAndRemoves(t *testing.T) {
	t.Parallel()
	w, err := NewWorkdir()
	if err != nil {
		t.Fatal(err)
	}
	p := w.Path()
	if err := os.WriteFile(filepath.Join(p, "f"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err := w.Close(); err != nil {
			t.Fatalf("close %d: %v", i, err)
		}
	}
	if _, err := os.Stat(p); !os.IsNotExist(err) {
		t.Fatalf("stat = %v", err)
	}
}

func TestWorkdir_IsUnderTmp(t *testing.T) {
	t.Parallel()
	w := newDir(t)
	if filepath.Dir(w.Path()) != "/tmp" || !strings.HasPrefix(filepath.Base(w.Path()), "mb-software-") {
		t.Fatalf("path = %s", w.Path())
	}
	st, err := os.Stat(w.Path())
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o700 {
		t.Fatalf("mode = %v", st.Mode().Perm())
	}
}

func TestFetch_ReportsProgress(t *testing.T) {
	t.Parallel()
	body := strings.Repeat("x", 100_000)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", "100000")
		io.WriteString(w, body)
	}))
	defer srv.Close()
	dir, err := NewWorkdir()
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	var last, total int64
	_, err = Fetch(context.Background(), tlsClient(srv), dir.Path(), srv.URL+"/x", "", func(done, all int64) {
		if done <= last {
			t.Errorf("done went from %d to %d", last, done)
		}
		last, total = done, all
	})
	if err != nil || last != 100_000 || total != 100_000 {
		t.Errorf("done = %d of %d, err = %v", last, total, err)
	}
}
