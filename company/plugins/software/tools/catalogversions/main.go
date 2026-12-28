// Command catalogversions keeps the catalog up with its vendors, for whoever
// maintains it:
//
//	catalogversions outdated <catalog-dir>            compare the versions
//	catalogversions update <catalog-dir> [software]   update one, or all the outdated
//
// Updating only edits the YAML. Publishing it stays a reviewed change.
package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"slices"
	"sync"
	"syscall"
	"text/tabwriter"
	"time"

	"software/internal/catalog"
	"software/internal/fetch"
)

// Statuses, in the order the table shows them: what needs work comes first.
const (
	outdated = "outdated"
	failed   = "failed"
	byHand   = "check by hand"
	ahead    = "newer than published"
	upToDate = "ok"
)

var order = []string{outdated, failed, byHand, ahead, upToDate}

type row struct {
	check
	latest, status string
	err            error
}

// parallel keeps a slow vendor from holding the others, without opening a
// connection per software at once.
const parallel = 8

func checkAll(ctx context.Context, c *client, checks []check) []row {
	rows := make([]row, len(checks))
	left := &pending{total: len(checks)}
	for _, ch := range checks {
		left.names = append(left.names, ch.source)
	}
	defer c.progress.show(left.String)()
	slots := make(chan struct{}, parallel)
	var wg sync.WaitGroup
	for i, ch := range checks {
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			rows[i] = c.run(ctx, ch)
			left.finish(ch.source)
		})
	}
	wg.Wait()
	slices.SortStableFunc(rows, func(a, b row) int {
		return cmp.Or(
			cmp.Compare(slices.Index(order, a.status), slices.Index(order, b.status)),
			cmp.Compare(a.name, b.name),
		)
	})
	return rows
}

func (c *client) run(ctx context.Context, ch check) row {
	r := row{check: ch, latest: "?", status: byHand}
	if ch.latest == nil {
		return r
	}
	latest, err := ch.latest(ctx, c)
	if err != nil {
		r.status, r.err = failed, err
		return r
	}
	r.latest, r.status = latest, compare(ch.version, latest)
	return r
}

const usage = "usage: catalogversions outdated <catalog-dir> | update <catalog-dir> [software]"

func run(ctx context.Context, args []string, c *client, stdout, stderr io.Writer) int {
	var err error
	switch {
	case len(args) == 2 && args[0] == "outdated":
		_, err = showOutdated(ctx, c, args[1], stdout, stderr)
	case len(args) == 2 && args[0] == "update":
		err = updateAll(ctx, c, args[1], stdout, stderr)
	case len(args) == 3 && args[0] == "update":
		if err = update(ctx, c, args[1], args[2], stdout); err != nil {
			err = fmt.Errorf("%w\nnothing was changed", err)
		}
	default:
		fmt.Fprintln(stderr, usage)
		return 1
	}
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	return 0
}

// showOutdated prints the table and returns the software with a newer version,
// each once. An outdated software is an answer, not an error. A source that
// did not answer is one: whoever runs this must not read the table as complete.
func showOutdated(ctx context.Context, c *client, dir string, stdout, stderr io.Writer) ([]string, error) {
	cat, err := catalog.Load(os.DirFS(dir))
	if err != nil {
		return nil, err
	}
	rows := checkAll(ctx, c, checksOf(cat))

	var names []string
	count := map[string]int{}
	w := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "SOFTWARE\tCATALOG\tLATEST\tSOURCE\tSTATUS")
	for _, r := range rows {
		count[r.status]++
		if r.status == outdated && !slices.Contains(names, r.name) {
			names = append(names, r.name)
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", r.name, r.version, r.latest, r.source, r.status)
	}
	if err := w.Flush(); err != nil {
		return nil, err
	}
	fmt.Fprintf(stderr, "\n%d outdated, %d to check by hand, %d failed\n", count[outdated], count[byHand], count[failed])
	var errs []error
	for _, r := range rows {
		if r.err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", r.name, r.err))
		}
	}
	return names, errors.Join(errs...)
}

// updateAll updates every outdated software, one at a time: each is up to a
// gigabyte of downloads. One that cannot be updated does not stop the others.
func updateAll(ctx context.Context, c *client, dir string, stdout, stderr io.Writer) error {
	names, err := showOutdated(ctx, c, dir, stdout, stderr)
	if err != nil && names == nil {
		return err
	}
	errs := []error{err}
	for i, name := range names {
		if ctx.Err() != nil {
			errs = append(errs, ctx.Err())
			break
		}
		fmt.Fprintf(stdout, "\n[%d of %d] %s\n", i+1, len(names), name)
		if err := update(ctx, c, dir, name, stdout); err != nil {
			fmt.Fprintf(stdout, "%s was not changed; the reason is at the end\n", name)
			errs = append(errs, fmt.Errorf("%s was not changed: %w", name, err))
		}
	}
	return errors.Join(errs...)
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	c := newClient(&http.Client{CheckRedirect: fetch.NewClient().CheckRedirect, Timeout: time.Minute}, time.Second)
	c.progress = newProgress(os.Stderr)
	code := run(ctx, os.Args[1:], c, os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}
