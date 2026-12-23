package installer

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"software/internal/catalog"
)

// withMany adds names to the catalog, served by handler, and returns what asks
// for all of them. The body of each is its name.
func withMany(t *testing.T, handler http.HandlerFunc, names ...string) (*Service, []Request) {
	t.Helper()
	f := newFixture(t)
	srv := httptest.NewTLSServer(handler)
	t.Cleanup(srv.Close)
	f.svc.HTTP = srv.Client()
	var reqs []Request
	for _, n := range names {
		f.svc.Catalog[n] = catalog.Software{Name: n, Kind: "cli", Recommended: "1", Versions: map[string]catalog.Version{"1": {
			Source: "url", Artifacts: map[catalog.Platform]catalog.Artifact{testPlat: {
				URL: srv.URL + "/" + n, Format: "binary", Bin: []string{n}, SHA256: sum([]byte(n)),
			}},
		}}}
		reqs = append(reqs, Request{Name: n})
	}
	return f.svc, reqs
}

func TestPrefetch_DownloadsTogetherUpToTheLimit(t *testing.T) {
	t.Parallel()
	var running, most, hits atomic.Int32
	full := make(chan struct{})
	svc, reqs := withMany(t, func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		n := running.Add(1)
		defer running.Add(-1)
		for old := most.Load(); n > old && !most.CompareAndSwap(old, n); old = most.Load() {
		}
		// The first ones wait for each other, which one by one would never end.
		if n == parallelDownloads {
			close(full)
		}
		select {
		case <-full:
		case <-time.After(10 * time.Second):
		}
		_, _ = w.Write([]byte(path.Base(r.URL.Path)))
	}, "a", "b", "c", "d")
	release, err := svc.Prefetch(context.Background(), reqs)
	defer release()
	if err != nil || most.Load() != parallelDownloads {
		t.Fatalf("err = %v, %d at once", err, most.Load())
	}
	for _, r := range reqs {
		if res, err := svc.Install(context.Background(), r); err != nil || !res.Changed {
			t.Errorf("%s: %+v, %v", r.Name, res, err)
		}
	}
	if hits.Load() != 4 {
		t.Errorf("%d downloads", hits.Load())
	}
	// All of them are there, so nothing is downloaded again.
	again, err := svc.Prefetch(context.Background(), reqs)
	again()
	if err != nil || hits.Load() != 4 {
		t.Errorf("err = %v, %d downloads", err, hits.Load())
	}
}

func TestPrefetch_AFailureIsOnlyOfItsInstall(t *testing.T) {
	t.Parallel()
	svc, reqs := withMany(t, func(w http.ResponseWriter, r *http.Request) {
		if name := path.Base(r.URL.Path); name != "bad" {
			_, _ = w.Write([]byte(name))
		}
	}, "bad", "changed", "good")
	release, err := svc.Prefetch(context.Background(), reqs)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Dir(filepath.Dir(svc.prefetched["changed"].file.Path))
	if err := os.WriteFile(svc.prefetched["changed"].file.Path, []byte("other"), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{"bad": "sha256 mismatch", "changed": "changed after the download", "good": ""} {
		_, err := svc.Install(context.Background(), Request{Name: name})
		if (err == nil) != (want == "") || err != nil && !strings.Contains(err.Error(), want) {
			t.Errorf("%s: err = %v, want %q", name, err, want)
		}
	}
	release()
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("%s was left: %v", dir, err)
	}
}

func TestPrefetch_CancelStopsAll(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	svc, reqs := withMany(t, func(_ http.ResponseWriter, r *http.Request) {
		cancel()
		<-r.Context().Done()
	}, "a", "b", "c", "d", "e", "f")
	release, err := svc.Prefetch(ctx, reqs)
	release()
	if !errors.Is(err, context.Canceled) || svc.prefetched != nil {
		t.Errorf("err = %v, prefetched = %v", err, svc.prefetched)
	}
}
