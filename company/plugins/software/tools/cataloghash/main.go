// Command cataloghash downloads one https URL the way the plugin does
// (private /tmp work dir, https-only redirects) and prints its sha256, ready to
// paste into a catalog file. Usage: go run ./tools/cataloghash <url>
package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"syscall"

	"software/internal/fetch"
)

// hashURL downloads url into a fresh work dir, prints "<sha256>  <url>" to out
// and removes the dir. Nothing is printed on failure.
func hashURL(ctx context.Context, client *http.Client, url string, out io.Writer) error {
	dir, err := fetch.NewWorkdir()
	if err != nil {
		return err
	}
	defer func() { _ = dir.Close() }()
	f, err := fetch.Fetch(ctx, client, dir.Path(), url, "", nil)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(out, "%s  %s\n", f.SHA256, url)
	return err
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if len(args) != 1 {
		fmt.Fprintln(stderr, "usage: cataloghash <https-url>")
		return 1
	}
	if err := hashURL(ctx, fetch.NewClient(), args[0], stdout); err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	return 0
}

func main() {
	// SIGHUP and SIGQUIT would otherwise exit without the deferred cleanup
	// and leave the download in /tmp.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGQUIT)
	code := run(ctx, os.Args[1:], os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}
