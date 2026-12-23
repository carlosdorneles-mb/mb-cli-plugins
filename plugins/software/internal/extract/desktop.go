package extract

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// maxDesktopBytes caps one .desktop file; real ones are a few KB.
const maxDesktopBytes = 1 << 20

// WriteDesktop copies root/usr/share/applications/*.desktop into destDir as
// <prefix>-<file> and returns the paths it created. Exec=, Path= and Icon= values
// that start with /usr/ or /opt/ now point into root, because the package was
// unpacked there instead of /; a bare command name stays as it is. The
// package is untrusted: only regular files that resolve inside root are read,
// and a symlink in destDir is replaced, never written through.
func WriteDesktop(root, destDir, prefix string) ([]string, error) {
	return WriteDesktopFrom(root, root, destDir, prefix)
}

// WriteDesktopFrom is WriteDesktop for a package that will be moved: entries
// are read from srcRoot but Exec= and Icon= name installRoot, where the
// tree will be once the install commits.
func WriteDesktopFrom(srcRoot, installRoot, destDir, prefix string) ([]string, error) {
	root := srcRoot
	if prefix == "" || prefix == "." || prefix == ".." || strings.ContainsAny(prefix, "/\\\x00") {
		return nil, fmt.Errorf("invalid desktop prefix %q", prefix)
	}
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nil, err
	}
	apps := filepath.Join(root, "usr", "share", "applications")
	realApps, err := filepath.EvalSymlinks(apps)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !within(realRoot, realApps) {
		return nil, fmt.Errorf("%s points outside the package", apps)
	}
	entries, err := os.ReadDir(realApps)
	if err != nil {
		return nil, err
	}
	var created []string
	fail := func(err error) ([]string, error) {
		for _, p := range created {
			_ = os.Remove(p)
		}
		return nil, err
	}
	for _, e := range entries {
		name := e.Name()
		if !e.Type().IsRegular() || !strings.HasSuffix(name, ".desktop") || !plainFileName(name) {
			continue
		}
		body, err := readCapped(filepath.Join(realApps, name))
		if err != nil {
			return fail(fmt.Errorf("%s: %w", name, err))
		}
		out, err := rewriteDesktop(body, installRoot)
		if err != nil {
			return fail(fmt.Errorf("%s: %w", name, err))
		}
		dest := filepath.Join(destDir, prefix+"-"+name)
		if err := writeAtomic(dest, out); err != nil {
			return fail(err)
		}
		created = append(created, dest)
	}
	sort.Strings(created)
	return created, nil
}

// within reports whether p is root or inside it; both must be resolved.
func within(root, p string) bool {
	rel, err := filepath.Rel(root, p)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func plainFileName(n string) bool {
	return n != "" && n != "." && n != ".." && !strings.Contains(n, "..") && !strings.ContainsAny(n, "/\\\x00")
}

func readCapped(p string) ([]byte, error) {
	f, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxDesktopBytes+1))
	if err != nil {
		return nil, err
	}
	if len(b) > maxDesktopBytes {
		return nil, errors.New("file is too large")
	}
	return b, nil
}

// packageTree reports whether v is an absolute path into the places a deb
// installs to: /usr (distro packages) or /opt (Electron and vendor apps).
func packageTree(v string) bool {
	return strings.HasPrefix(v, "/usr/") || strings.HasPrefix(v, "/opt/")
}

// envPrefixRe matches a leading "env VAR=value ...", which vendors put before
// the program to set variables for it.
var envPrefixRe = regexp.MustCompile(`^(?:/usr/bin/)?env[ \t]+(?:[A-Za-z_][A-Za-z0-9_]*=[^ \t"]*[ \t]+)*`)

// rewriteDesktop changes only Exec=, Path= and Icon= values that name a path
// under /usr/ or /opt/; in Exec= that is the program, also after a leading env.
func rewriteDesktop(body []byte, root string) ([]byte, error) {
	lines := strings.Split(string(body), "\n")
	for i, l := range lines {
		switch {
		case strings.HasPrefix(l, "Icon=") && packageTree(strings.TrimPrefix(l, "Icon=")):
			lines[i] = "Icon=" + root + strings.TrimPrefix(l, "Icon=")
		case strings.HasPrefix(l, "Path=") && packageTree(strings.TrimPrefix(l, "Path=")):
			lines[i] = "Path=" + root + strings.TrimPrefix(l, "Path=")
		case strings.HasPrefix(l, "Exec="):
			v := strings.TrimPrefix(l, "Exec=")
			env := envPrefixRe.FindString(v)
			v = v[len(env):]
			if !packageTree(v) {
				continue
			}
			cmd, rest := v, ""
			if j := strings.IndexAny(v, " \t"); j >= 0 {
				cmd, rest = v[:j], v[j:]
			}
			cmd = root + cmd
			q, err := quoteExec(cmd)
			if err != nil {
				return nil, err
			}
			lines[i] = "Exec=" + env + q + rest
		}
	}
	return []byte(strings.Join(lines, "\n")), nil
}

// quoteExec wraps a program path in double quotes when the desktop entry
// spec needs it. Characters that would need escaping inside the quotes are
// refused: an install folder with them is not worth a launcher that might
// run something else.
func quoteExec(p string) (string, error) {
	if strings.ContainsAny(p, "\"`$\\%\n\r") {
		return "", fmt.Errorf("path %q has a character a desktop entry cannot hold", p)
	}
	if strings.ContainsAny(p, " \t'<>~|&;*?#()") {
		return `"` + p + `"`, nil
	}
	return p, nil
}

// writeAtomic writes via a temp file in the same folder, so an interrupted
// write never leaves a half file and a symlink at dest is replaced.
func writeAtomic(dest string, b []byte) error {
	dir := filepath.Dir(dest)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".desktop-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	_, werr := f.Write(b)
	cerr := f.Close()
	if err := errors.Join(werr, cerr); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Chmod(tmp, 0o644); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, dest); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}
