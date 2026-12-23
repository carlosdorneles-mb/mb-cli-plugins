package installer

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"sync"

	"software/internal/fetch"
)

// parallelDownloads is how many downloads run at the same time.
const parallelDownloads = 4

// prefetched is a download made ahead of its install, or how it failed.
type prefetched struct {
	url  string
	file fetch.File
	err  error
}

// Prefetch downloads together what the installs of reqs would download one by
// one: apt, dpkg and the state file allow only one install at a time, but the
// network does not care. Each Install then takes its file, or the error of its
// download. What an Install would refuse, or has nothing to do for, is not
// downloaded, and neither is what apt, brew and uv bring on their own. The
// caller runs release when the installs are over. The error is only of ctx.
func (s *Service) Prefetch(ctx context.Context, reqs []Request) (release func(), err error) {
	release = func() {}
	if len(reqs) < 2 {
		return release, nil
	}
	// Any trouble here is left for the installs, which run into it and say so.
	unlock, err := s.Layout.Lock()
	if err != nil {
		return release, nil
	}
	defer unlock()
	var names []string
	var plans []plan
	for _, req := range reqs {
		if p, ok := s.toDownload(ctx, req); ok {
			names, plans = append(names, req.Name), append(plans, p)
		}
	}
	if len(plans) < 2 {
		return release, ctx.Err()
	}
	wd, err := fetch.NewWorkdir()
	if err != nil {
		return release, nil
	}
	release = func() {
		s.prefetched = nil
		_ = wd.Close()
	}

	if s.Together != nil {
		s.Together(len(plans))
		defer s.Together(0)
	}
	got := make([]prefetched, len(plans))
	slots := make(chan struct{}, parallelDownloads)
	var wg sync.WaitGroup
	for i, p := range plans {
		slots <- struct{}{}
		if ctx.Err() != nil {
			break
		}
		// Two downloads may have the same file name.
		dir := filepath.Join(wd.Path(), strconv.Itoa(i))
		if err := os.Mkdir(dir, 0o700); err != nil {
			got[i] = prefetched{url: p.art.URL, err: err}
			<-slots
			continue
		}
		s.sayDownload(names[i], p)
		wg.Go(func() {
			defer func() { <-slots }()
			file, err := s.fetch(ctx, dir, names[i], p)
			got[i] = prefetched{url: p.art.URL, file: file, err: err}
			if s.Progress != nil {
				s.Progress(names[i], "", 0, 0)
			}
		})
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return release, err
	}
	s.prefetched = map[string]prefetched{}
	for i, n := range names {
		s.prefetched[n] = got[i]
	}
	return release, nil
}

// toDownload is the plan of req when its install would start a download.
func (s *Service) toDownload(ctx context.Context, req Request) (plan, bool) {
	p, err := s.plan(req)
	if err != nil || p.ver.Source != "github" && p.ver.Source != "url" {
		return p, false
	}
	if p.system {
		return p, s.NeedsSudo(ctx, req)
	}
	st, err := s.Layout.LoadState()
	if err != nil {
		return p, false
	}
	u, err := s.checkUser(ctx, req, p, st)
	return p, err == nil && !u.current
}

// takePrefetched moves the download made ahead for name into dir. It is hashed
// again: it may have waited for minutes, and what comes next may run as root.
func (s *Service) takePrefetched(dir, name string, p plan) (file fetch.File, ok bool, err error) {
	got, ok := s.prefetched[name]
	if !ok || got.url != p.art.URL {
		return file, false, nil
	}
	delete(s.prefetched, name)
	if got.err != nil {
		return file, true, got.err
	}
	file = fetch.File{Path: filepath.Join(dir, filepath.Base(got.file.Path)), SHA256: got.file.SHA256}
	if err := os.Rename(got.file.Path, file.Path); err != nil {
		return file, true, err
	}
	sum, err := fileSHA256(file.Path)
	if err == nil && sum != p.art.SHA256 {
		err = errors.New("the file changed after the download")
	}
	return file, true, err
}
