package extract

import (
	"context"
	"fmt"
	"strings"

	"software/internal/verify"
)

// Deb unpacks the data of a .deb into dst with `dpkg-deb -x`, which needs no
// root and runs no maintainer script. A path that starts with "-" would be
// read as an option, so it is refused instead of escaped.
func Deb(ctx context.Context, r verify.Runner, src, dst string) error {
	if err := plainArg("deb", src); err != nil {
		return err
	}
	if err := plainArg("destination", dst); err != nil {
		return err
	}
	if _, err := r.Run(ctx, verify.Cmd{Name: "dpkg-deb", Args: []string{"-x", src, dst}}); err != nil {
		return fmt.Errorf("unpack deb: %w", err)
	}
	return nil
}

// plainArg refuses an empty path or one a tool could take for an option.
func plainArg(what, p string) error {
	if p == "" || strings.HasPrefix(p, "-") {
		return fmt.Errorf("invalid %s path %q", what, p)
	}
	return nil
}
