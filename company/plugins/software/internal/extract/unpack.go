// Package extract unpacks downloaded files into a staging directory. The
// archives come from the internet, so every entry is treated as hostile: names
// and link targets must stay inside the destination, nothing is ever written
// through a symlink, and size and entry count are capped.
package extract

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const (
	// maxTotalBytes caps the uncompressed size, against decompression bombs.
	maxTotalBytes = 4 << 30
	maxEntries    = 100000
	// maxLinkTarget bounds the content read for a zip symlink entry.
	maxLinkTarget = 4096
)

type limits struct {
	maxBytes   int64
	maxEntries int
}

// defaultLimits is a variable only so the test can assert the values; Unpack
// never changes it.
var defaultLimits = limits{maxBytes: maxTotalBytes, maxEntries: maxEntries}

// Unpack extracts src into dstDir. format is "binary" (copy src to
// dstDir/binName), "tar.gz" or "zip".
//
// On error dstDir may be left partially extracted: the caller owns it as a
// staging directory and must discard it. Nothing is written outside dstDir.
func Unpack(format, src, dstDir, binName string) error {
	return unpack(format, src, dstDir, binName, defaultLimits)
}

func unpack(format, src, dstDir, binName string, lim limits) error {
	switch format {
	case "binary", "tar.gz", "zip":
	default:
		return fmt.Errorf("unknown archive format %q", format)
	}
	if err := os.MkdirAll(dstDir, 0o755); err != nil {
		return err
	}
	x := &extractor{root: dstDir, lim: lim}
	switch format {
	case "binary":
		return x.binary(src, binName)
	case "tar.gz":
		return x.tarGz(src)
	default:
		return x.zip(src)
	}
}

type extractor struct {
	root    string
	lim     limits
	entries int
	written int64
}

func (x *extractor) binary(src, name string) error {
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\\\x00") {
		return fmt.Errorf("invalid binary name %q: must be a plain file name", name)
	}
	f, err := os.Open(src)
	if err != nil {
		return err
	}
	defer f.Close()
	return x.file(name, 0o755, f)
}

func (x *extractor) tarGz(src string) error {
	f, err := os.Open(src)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if h.Typeflag == tar.TypeXGlobalHeader {
			continue
		}
		if err := x.count(); err != nil {
			return err
		}
		rel, err := cleanRel(h.Name)
		if err != nil {
			return err
		}
		perm := os.FileMode(h.Mode) & 0o755
		switch h.Typeflag {
		case tar.TypeDir:
			err = x.ensureDir(rel)
		case tar.TypeReg:
			err = x.file(rel, perm, tr)
		case tar.TypeSymlink:
			err = x.symlink(rel, h.Linkname)
		case tar.TypeLink:
			err = x.hardlink(rel, h.Linkname)
		default:
			err = fmt.Errorf("unsupported entry type %q for %q", string(h.Typeflag), h.Name)
		}
		if err != nil {
			return err
		}
	}
}

func (x *extractor) zip(src string) error {
	r, err := zip.OpenReader(src)
	if err != nil {
		return err
	}
	defer r.Close()
	if len(r.File) > x.lim.maxEntries {
		return fmt.Errorf("archive has too many entries (limit %d)", x.lim.maxEntries)
	}
	for _, f := range r.File {
		if err := x.count(); err != nil {
			return err
		}
		// Windows tools write backslashes; treat them as separators so
		// "..\evil" cannot hide from the ".." check.
		rel, err := cleanRel(strings.ReplaceAll(f.Name, "\\", "/"))
		if err != nil {
			return err
		}
		mode := f.Mode()
		switch {
		case mode.IsDir():
			err = x.ensureDir(rel)
		case mode&os.ModeSymlink != 0:
			err = x.zipSymlink(rel, f)
		case mode.IsRegular():
			err = x.zipFile(rel, f)
		default:
			err = fmt.Errorf("unsupported entry type for %q", f.Name)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// ZipMember extracts the file name of the zip src, and nothing else, into
// dstDir under its base name, and returns its path.
func ZipMember(src, name, dstDir string) (string, error) {
	r, err := zip.OpenReader(src)
	if err != nil {
		return "", err
	}
	defer r.Close()
	for _, f := range r.File {
		if f.Name != name || !f.Mode().IsRegular() {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return "", err
		}
		defer rc.Close()
		if err := os.MkdirAll(dstDir, 0o755); err != nil {
			return "", err
		}
		x := &extractor{root: dstDir, lim: defaultLimits}
		rel, err := cleanRel(filepath.Base(name))
		if err != nil {
			return "", err
		}
		return x.abs(rel), x.file(rel, 0o644, rc)
	}
	return "", fmt.Errorf("the zip has no file %q", name)
}

func (x *extractor) zipFile(rel string, f *zip.File) error {
	rc, err := f.Open()
	if err != nil {
		return err
	}
	defer rc.Close()
	return x.file(rel, f.Mode().Perm()&0o755, rc)
}

func (x *extractor) zipSymlink(rel string, f *zip.File) error {
	rc, err := f.Open()
	if err != nil {
		return err
	}
	defer rc.Close()
	b, err := io.ReadAll(io.LimitReader(rc, maxLinkTarget+1))
	if err != nil {
		return err
	}
	if len(b) > maxLinkTarget {
		return fmt.Errorf("symlink %q: target too long", f.Name)
	}
	return x.symlink(rel, strings.ReplaceAll(string(b), "\\", "/"))
}

func (x *extractor) count() error {
	x.entries++
	if x.entries > x.lim.maxEntries {
		return fmt.Errorf("archive has too many entries (limit %d)", x.lim.maxEntries)
	}
	return nil
}

// cleanRel turns an entry name into a slash-separated path relative to the
// root, or "" for the root itself. It refuses absolute names, drive letters,
// NUL and any ".." element, so the result cannot leave the root.
func cleanRel(name string) (string, error) {
	bad := func() (string, error) { return "", fmt.Errorf("unsafe path %q in archive", name) }
	if name == "" || strings.HasPrefix(name, "/") || strings.ContainsRune(name, 0) {
		return bad()
	}
	if len(name) >= 2 && name[1] == ':' && (name[0]|0x20 >= 'a' && name[0]|0x20 <= 'z') {
		return bad()
	}
	var parts []string
	for _, p := range strings.Split(name, "/") {
		switch p {
		case "", ".":
		case "..":
			return bad()
		default:
			parts = append(parts, p)
		}
	}
	return strings.Join(parts, "/"), nil
}

func (x *extractor) abs(rel string) string {
	return filepath.Join(x.root, filepath.FromSlash(rel))
}

// ensureDir creates rel and its parents with 0755. It refuses a component that
// is a symlink or not a directory, so nothing is ever written through a link.
func (x *extractor) ensureDir(rel string) error {
	if rel == "" {
		return nil
	}
	cur := ""
	for _, p := range strings.Split(rel, "/") {
		cur += p
		full := x.abs(cur)
		fi, err := os.Lstat(full)
		switch {
		case errors.Is(err, os.ErrNotExist):
			if err := os.Mkdir(full, 0o755); err != nil {
				return err
			}
			// Mkdir is subject to the umask; the staging tree must not depend on it.
			if err := os.Chmod(full, 0o755); err != nil {
				return err
			}
		case err != nil:
			return err
		case !fi.IsDir():
			return fmt.Errorf("refusing to write through %q: not a plain directory", cur)
		}
		cur += "/"
	}
	return nil
}

func parentOf(rel string) string {
	i := strings.LastIndex(rel, "/")
	if i < 0 {
		return ""
	}
	return rel[:i]
}

func (x *extractor) file(rel string, perm os.FileMode, r io.Reader) error {
	if rel == "" {
		return errors.New("file entry has no name")
	}
	if err := x.ensureDir(parentOf(rel)); err != nil {
		return err
	}
	// O_EXCL also refuses a final component that is a symlink.
	f, err := os.OpenFile(x.abs(rel), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	n, err := io.Copy(f, io.LimitReader(r, x.lim.maxBytes-x.written+1))
	x.written += n
	if err == nil && x.written > x.lim.maxBytes {
		err = fmt.Errorf("archive exceeds the uncompressed size limit of %d bytes", x.lim.maxBytes)
	}
	if err == nil {
		// Chmod, not the OpenFile mode: the umask must not decide the exec bit.
		err = f.Chmod(perm & 0o755)
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

// symlinkDepth is how many directories separate rel's parent from the root.
func symlinkDepth(rel string) int {
	p := parentOf(rel)
	if p == "" {
		return 0
	}
	return strings.Count(p, "/") + 1
}

// checkLinkTarget allows only targets that stay inside the root. ".." is
// accepted only as a leading run: a later one would be resolved by the OS
// after following earlier symlinks, which a lexical check cannot predict.
func checkLinkTarget(rel, target string) error {
	bad := func() error { return fmt.Errorf("symlink %q: target %q is not inside the archive", rel, target) }
	if target == "" || strings.HasPrefix(target, "/") || strings.ContainsRune(target, 0) {
		return bad()
	}
	if len(target) >= 2 && target[1] == ':' && (target[0]|0x20 >= 'a' && target[0]|0x20 <= 'z') {
		return bad()
	}
	up, seenName := 0, false
	for _, p := range strings.Split(target, "/") {
		switch p {
		case "", ".":
		case "..":
			if seenName {
				return bad()
			}
			up++
		default:
			seenName = true
		}
	}
	if up > symlinkDepth(rel) {
		return bad()
	}
	return nil
}

func (x *extractor) symlink(rel, target string) error {
	if rel == "" {
		return errors.New("symlink entry has no name")
	}
	if err := checkLinkTarget(rel, target); err != nil {
		return err
	}
	if err := x.ensureDir(parentOf(rel)); err != nil {
		return err
	}
	return os.Symlink(target, x.abs(rel))
}

func (x *extractor) hardlink(rel, linkname string) error {
	if rel == "" {
		return errors.New("hardlink entry has no name")
	}
	target, err := cleanRel(linkname)
	if err != nil || target == "" {
		return fmt.Errorf("hardlink %q: target %q is not inside the archive", rel, linkname)
	}
	// The target must already exist as a regular file reached without symlinks.
	cur := ""
	parts := strings.Split(target, "/")
	for i, p := range parts {
		cur += p
		fi, err := os.Lstat(x.abs(cur))
		if err != nil {
			return fmt.Errorf("hardlink %q: target %q does not exist in the archive", rel, linkname)
		}
		last := i == len(parts)-1
		if (last && !fi.Mode().IsRegular()) || (!last && !fi.IsDir()) {
			return fmt.Errorf("hardlink %q: target %q is not a regular file", rel, linkname)
		}
		cur += "/"
	}
	if err := x.ensureDir(parentOf(rel)); err != nil {
		return err
	}
	return os.Link(x.abs(target), x.abs(rel))
}
