// Command catalogversions keeps the catalog up with its vendors, for whoever
// maintains it:
//
//	go run ./tools/catalogversions <catalog-dir>          compare the versions
//	go run ./tools/catalogversions <catalog-dir> <name>   update one software
//
// Updating only edits the YAML. Publishing it stays a reviewed change.
package main

import (
	"cmp"
	"context"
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
	slots := make(chan struct{}, parallel)
	var wg sync.WaitGroup
	for i, ch := range checks {
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			rows[i] = c.run(ctx, ch)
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

func run(ctx context.Context, args []string, c *client, stdout, stderr io.Writer) int {
	if len(args) == 2 {
		if err := update(ctx, c, args[0], args[1], stdout); err != nil {
			fmt.Fprintln(stderr, "error:", err)
			fmt.Fprintln(stderr, "nothing was changed")
			return 1
		}
		return 0
	}
	if len(args) != 1 {
		fmt.Fprintln(stderr, "usage: catalogversions <catalog-dir> [software]")
		return 1
	}
	cat, err := catalog.Load(os.DirFS(args[0]))
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	rows := checkAll(ctx, c, checksOf(cat))

	count := map[string]int{}
	w := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "SOFTWARE\tCATALOG\tLATEST\tSOURCE\tSTATUS")
	for _, r := range rows {
		count[r.status]++
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", r.name, r.version, r.latest, r.source, r.status)
	}
	if err := w.Flush(); err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	fmt.Fprintf(stderr, "\n%d outdated, %d to check by hand, %d failed\n", count[outdated], count[byHand], count[failed])
	for _, r := range rows {
		if r.err != nil {
			fmt.Fprintf(stderr, "error: %s: %v\n", r.name, r.err)
		}
	}
	// An outdated software is an answer, not an error. A source that did not
	// answer is one: whoever runs this must not read the table as complete.
	if count[failed] > 0 {
		return 1
	}
	return 0
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	c := newClient(&http.Client{CheckRedirect: fetch.NewClient().CheckRedirect, Timeout: time.Minute}, time.Second)
	code := run(ctx, os.Args[1:], c, os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}
