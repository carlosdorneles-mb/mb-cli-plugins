package installer

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"software/internal/catalog"
	"software/internal/fetch"
	"software/internal/verify"
)

// aptPackageRe is the Debian package name rule. apt-get download has no "--"
// separator, so a name that starts with "-" must never reach it.
var aptPackageRe = regexp.MustCompile(`^[a-z0-9][a-z0-9+.-]*$`)

// planApt gives an apt version the plan of a deb download: the .deb comes from
// apt-get instead of a URL, and everything after it is the deb path.
func planApt(name, version string, ver catalog.Version) (plan, error) {
	if !aptPackageRe.MatchString(ver.Package) {
		return plan{}, fmt.Errorf("%s %s: invalid apt package name %q", name, version, ver.Package)
	}
	// The catalog already limits version names to [A-Za-z0-9._+~-], but the
	// name is about to become an apt-get argument, so say it again here.
	if !catalog.ValidVersion(version) || strings.ContainsAny(version, " \t\r\n=") {
		return plan{}, fmt.Errorf("%s: invalid version %q", name, version)
	}
	if ver.Verify == nil {
		ver.Verify = &catalog.Verify{Type: "dpkg"}
	}
	art := catalog.Artifact{Format: "deb", SHA256: ver.SHA256, Bin: ver.Bin}
	return finishPlan(name, version, ver, art)
}

// aptDownload fetches package=version into dir as the current user and
// returns the single .deb it produced.
func (s *Service) aptDownload(ctx context.Context, dir string, p plan) (fetch.File, error) {
	if s.Runner == nil {
		return fetch.File{}, errors.New("no command runner to download from apt")
	}
	spec := p.ver.Package + "=" + p.version
	_, err := s.Runner.Run(ctx, verify.Cmd{Dir: dir, Name: "apt-get", Args: []string{"download", spec}})
	if err != nil {
		if ctx.Err() != nil {
			return fetch.File{}, ctx.Err()
		}
		if errors.Is(err, exec.ErrNotFound) {
			return fetch.File{}, errors.New("apt-get is not available on this system")
		}
		return fetch.File{}, fmt.Errorf("package %s is not available from apt: %w", spec, err)
	}
	debs, err := filepath.Glob(filepath.Join(dir, "*.deb"))
	if err != nil {
		return fetch.File{}, err
	}
	if len(debs) != 1 {
		return fetch.File{}, fmt.Errorf("apt-get download of %s left %d .deb files, want 1", spec, len(debs))
	}
	got, err := fileSHA256(debs[0])
	if err != nil {
		return fetch.File{}, err
	}
	if want := p.art.SHA256; want != "" && got != want {
		return fetch.File{}, fmt.Errorf("sha256 mismatch for %s: got %s, want %s", spec, got, want)
	}
	return fetch.File{Path: debs[0], SHA256: got}, nil
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
