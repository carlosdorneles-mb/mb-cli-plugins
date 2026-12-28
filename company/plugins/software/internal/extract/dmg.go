package extract

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"software/internal/verify"
)

// detachTimeout bounds the cleanup that runs after the install context may
// already be cancelled.
const detachTimeout = 30 * time.Second

// Dmg mounts src read-only, copies <app>.app into appsDir and detaches. app is
// the bundle name without ".app". The mount point is a fresh folder next to
// src (the download folder), never a fixed path, and the detach runs even when
// the copy fails or ctx is cancelled. appsDir/<app>.app must not exist: moving
// an old copy aside is the caller's decision, and ditto would merge into it.
func Dmg(ctx context.Context, r verify.Runner, src, appsDir, app string) (err error) {
	if err := plainArg("dmg", src); err != nil {
		return err
	}
	if err := plainArg("apps", appsDir); err != nil {
		return err
	}
	if err := PlainAppName(app); err != nil {
		return err
	}
	target := filepath.Join(appsDir, app+".app")
	if _, statErr := os.Lstat(target); statErr == nil {
		return fmt.Errorf("%s already exists", target)
	} else if !errors.Is(statErr, fs.ErrNotExist) {
		return statErr
	}

	mnt, err := os.MkdirTemp(filepath.Dir(src), "mnt-")
	if err != nil {
		return err
	}
	attach := verify.Cmd{Name: "hdiutil", Args: []string{"attach", "-nobrowse", "-readonly", "-mountpoint", mnt, src}}
	if _, err := r.Run(ctx, attach); err != nil {
		_ = os.Remove(mnt)
		return fmt.Errorf("mount dmg: %w", err)
	}
	defer func() {
		dctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), detachTimeout)
		defer cancel()
		_, derr := r.Run(dctx, verify.Cmd{Name: "hdiutil", Args: []string{"detach", mnt}})
		if derr != nil {
			err = errors.Join(err, fmt.Errorf("unmount dmg: %w", derr))
			return
		}
		// Not RemoveAll: if the volume is somehow still mounted it must not be
		// walked.
		_ = os.Remove(mnt)
	}()

	if err := os.MkdirAll(appsDir, 0o755); err != nil {
		return err
	}
	if _, err := r.Run(ctx, verify.Cmd{Name: "ditto", Args: []string{filepath.Join(mnt, app+".app"), target}}); err != nil {
		return fmt.Errorf("copy %s.app: %w", app, err)
	}
	return nil
}

// PlainAppName reports whether app is a bundle name without suffix, one path
// element long.
func PlainAppName(app string) error {
	switch {
	case app == "" || app == "." || app == "..",
		strings.ContainsAny(app, "/\\\x00"),
		strings.HasPrefix(app, "-"),
		strings.HasSuffix(strings.ToLower(app), ".app"):
		return fmt.Errorf("invalid app name %q", app)
	}
	for _, r := range app {
		if r < 0x20 || r == 0x7f {
			return fmt.Errorf("invalid app name %q", app)
		}
	}
	return nil
}
