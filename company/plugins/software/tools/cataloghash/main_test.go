package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"software/internal/fetch"
)

const payload = "catalog hash payload"

func mbSoftwareDirs(t *testing.T) map[string]bool {
	t.Helper()
	m, err := filepath.Glob("/tmp/mb-software-*")
	if err != nil {
		t.Fatal(err)
	}
	set := make(map[string]bool, len(m))
	for _, p := range m {
		set[p] = true
	}
	return set
}

// leaked returns mb-software-* dirs that appeared after before was taken and
// are still there. Tests of other packages run in parallel and create their
// own short-lived dirs under the same literal /tmp, so a new entry only counts
// once it outlives a grace period: a real leak never goes away.
func leaked(t *testing.T, before map[string]bool) []string {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		var out []string
		for p := range mbSoftwareDirs(t) {
			if !before[p] {
				out = append(out, p)
			}
		}
		if len(out) == 0 || time.Now().After(deadline) {
			return out
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func tlsClient(srv *httptest.Server) *http.Client {
	c := srv.Client()
	c.CheckRedirect = fetch.NewClient().CheckRedirect
	return c
}

func TestCatalogHash_PrintsSHA256AndCleansTmp(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(payload))
	}))
	t.Cleanup(srv.Close)
	before := mbSoftwareDirs(t)

	var out bytes.Buffer
	url := srv.URL + "/tool.tar.gz"
	if err := hashURL(context.Background(), tlsClient(srv), url, &out); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(payload))
	want := hex.EncodeToString(sum[:]) + "  " + url + "\n"
	if out.String() != want {
		t.Fatalf("output = %q, want %q", out.String(), want)
	}
	if l := leaked(t, before); len(l) != 0 {
		t.Fatalf("work dir left behind: %v", l)
	}
}

func TestCatalogHash_RefusesNonHTTPS(t *testing.T) {
	before := mbSoftwareDirs(t)
	var out bytes.Buffer
	err := hashURL(context.Background(), fetch.NewClient(), "http://example.com/a.tar.gz", &out)
	if err == nil || !strings.Contains(err.Error(), "https") {
		t.Fatalf("err = %v, want https refusal", err)
	}
	if out.Len() != 0 {
		t.Fatalf("printed %q on failure", out.String())
	}
	if l := leaked(t, before); len(l) != 0 {
		t.Fatalf("work dir left behind: %v", l)
	}
}

func TestCatalogHash_FailedDownloadLeavesNoTmp(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "nope", http.StatusNotFound)
	}))
	t.Cleanup(srv.Close)
	before := mbSoftwareDirs(t)

	var out bytes.Buffer
	if err := hashURL(context.Background(), tlsClient(srv), srv.URL+"/missing.deb", &out); err == nil {
		t.Fatal("want error for 404")
	}
	if out.Len() != 0 {
		t.Fatalf("printed %q on failure", out.String())
	}
	if l := leaked(t, before); len(l) != 0 {
		t.Fatalf("work dir left behind: %v", l)
	}
}

func TestRun_NeedsExactlyOneArg(t *testing.T) {
	for _, args := range [][]string{nil, {"a", "b"}} {
		var out, errb bytes.Buffer
		if code := run(context.Background(), args, &out, &errb); code != 1 || out.Len() != 0 {
			t.Fatalf("args %v: code=%d out=%q", args, code, out.String())
		}
	}
}
