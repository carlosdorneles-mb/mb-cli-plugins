package extract

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type tarEntry struct {
	hdr  tar.Header
	body string
}

func writeTarGz(t *testing.T, entries []tarEntry) string {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, e := range entries {
		h := e.hdr
		if h.Typeflag == tar.TypeReg || h.Typeflag == 0 {
			h.Typeflag = tar.TypeReg
			h.Size = int64(len(e.body))
		}
		if err := tw.WriteHeader(&h); err != nil {
			t.Fatal(err)
		}
		if h.Typeflag == tar.TypeReg {
			if _, err := tw.Write([]byte(e.body)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), "a.tar.gz")
	if err := os.WriteFile(p, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

type zipEntry struct {
	name string
	mode os.FileMode
	body string
}

func writeZip(t *testing.T, entries []zipEntry) string {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, e := range entries {
		h := &zip.FileHeader{Name: e.name, Method: zip.Deflate}
		h.SetMode(e.mode)
		w, err := zw.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(e.body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), "a.zip")
	if err := os.WriteFile(p, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func mustErr(t *testing.T, err error, contains string) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected error containing %q, got nil", contains)
	}
	if !strings.Contains(err.Error(), contains) {
		t.Fatalf("error %q does not contain %q", err, contains)
	}
}

func modeOf(t *testing.T, p string) os.FileMode {
	t.Helper()
	fi, err := os.Lstat(p)
	if err != nil {
		t.Fatal(err)
	}
	return fi.Mode()
}

func exists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}

func TestUnpackBinary_Mode0755(t *testing.T) {
	t.Parallel()
	src := filepath.Join(t.TempDir(), "dl")
	if err := os.WriteFile(src, []byte("bin"), 0o600); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(t.TempDir(), "stage")
	if err := Unpack("binary", src, dst, "tool"); err != nil {
		t.Fatal(err)
	}
	if got := modeOf(t, filepath.Join(dst, "tool")).Perm(); got != 0o755 {
		t.Fatalf("mode = %o, want 755", got)
	}
	b, _ := os.ReadFile(filepath.Join(dst, "tool"))
	if string(b) != "bin" {
		t.Fatalf("content = %q", b)
	}
}

func TestUnpackBinary_RefusesBadName(t *testing.T) {
	t.Parallel()
	src := filepath.Join(t.TempDir(), "dl")
	if err := os.WriteFile(src, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"", ".", "..", "a/b", "../x", `a\b`, "/abs"} {
		dst := t.TempDir()
		mustErr(t, Unpack("binary", src, dst, name), "binary name")
	}
}

func TestUnpackTarGz_PreservesExecBit(t *testing.T) {
	t.Parallel()
	src := writeTarGz(t, []tarEntry{
		{hdr: tar.Header{Name: "pkg/", Typeflag: tar.TypeDir, Mode: 0o700}},
		{hdr: tar.Header{Name: "pkg/run", Mode: 0o4755}, body: "x"},
		{hdr: tar.Header{Name: "./pkg/data", Mode: 0o644}, body: "y"},
	})
	dst := t.TempDir()
	if err := Unpack("tar.gz", src, dst, ""); err != nil {
		t.Fatal(err)
	}
	if got := modeOf(t, filepath.Join(dst, "pkg/run")); got != 0o755 {
		t.Fatalf("run mode = %v, want 0755 without setuid", got)
	}
	if got := modeOf(t, filepath.Join(dst, "pkg/data")).Perm(); got != 0o644 {
		t.Fatalf("data mode = %o", got)
	}
	if got := modeOf(t, filepath.Join(dst, "pkg")).Perm(); got != 0o755 {
		t.Fatalf("dir mode = %o", got)
	}
}

func TestUnpackTarGz_SafeSymlinkAndHardlink(t *testing.T) {
	t.Parallel()
	src := writeTarGz(t, []tarEntry{
		{hdr: tar.Header{Name: "lib/real", Mode: 0o644}, body: "z"},
		{hdr: tar.Header{Name: "lib/sym", Typeflag: tar.TypeSymlink, Linkname: "real"}},
		{hdr: tar.Header{Name: "bin/up", Typeflag: tar.TypeSymlink, Linkname: "../lib/real"}},
		{hdr: tar.Header{Name: "lib/hard", Typeflag: tar.TypeLink, Linkname: "lib/real"}},
	})
	dst := t.TempDir()
	if err := Unpack("tar.gz", src, dst, ""); err != nil {
		t.Fatal(err)
	}
	if got, err := os.Readlink(filepath.Join(dst, "bin/up")); err != nil || got != "../lib/real" {
		t.Fatalf("readlink = %q, %v", got, err)
	}
	b, err := os.ReadFile(filepath.Join(dst, "lib/hard"))
	if err != nil || string(b) != "z" {
		t.Fatalf("hardlink content = %q, %v", b, err)
	}
}

func TestUnpackZip_PreservesExecBit(t *testing.T) {
	t.Parallel()
	src := writeZip(t, []zipEntry{
		{name: "app/", mode: os.ModeDir | 0o700},
		{name: "app/run", mode: 0o755 | os.ModeSetuid, body: "x"},
		{name: "app/data", mode: 0o644, body: "y"},
	})
	dst := t.TempDir()
	if err := Unpack("zip", src, dst, ""); err != nil {
		t.Fatal(err)
	}
	if got := modeOf(t, filepath.Join(dst, "app/run")); got != 0o755 {
		t.Fatalf("run mode = %v, want 0755", got)
	}
	if got := modeOf(t, filepath.Join(dst, "app/data")).Perm(); got != 0o644 {
		t.Fatalf("data mode = %o", got)
	}
}

func TestUnpackZip_RefusesTraversal(t *testing.T) {
	t.Parallel()
	for _, name := range []string{
		"../evil",
		"a/../../evil",
		`..\evil`,
		`a\..\..\evil`,
		"/abs/evil",
		`\abs\evil`,
		`C:\evil`,
	} {
		parent := t.TempDir()
		dst := filepath.Join(parent, "dst")
		src := writeZip(t, []zipEntry{{name: name, mode: 0o644, body: "x"}})
		if err := Unpack("zip", src, dst, ""); err == nil {
			t.Fatalf("%q: expected error", name)
		}
		var found []string
		_ = filepath.WalkDir(parent, func(p string, d os.DirEntry, _ error) error {
			if !d.IsDir() {
				found = append(found, p)
			}
			return nil
		})
		if len(found) != 0 {
			t.Fatalf("%q: files written: %v", name, found)
		}
	}
}

func TestUnpackZip_RefusesSymlinkEscape(t *testing.T) {
	t.Parallel()
	for _, target := range []string{"../../etc/passwd", "/etc/passwd", "a/../../x"} {
		src := writeZip(t, []zipEntry{{name: "l", mode: os.ModeSymlink | 0o777, body: target}})
		dst := t.TempDir()
		if err := Unpack("zip", src, dst, ""); err == nil {
			t.Fatalf("%q: expected error", target)
		}
		if exists(filepath.Join(dst, "l")) {
			t.Fatalf("%q: symlink created", target)
		}
	}
}

func TestUnpackTar_RefusesAbsolutePath(t *testing.T) {
	t.Parallel()
	parent := t.TempDir()
	abs := filepath.Join(parent, "outside")
	src := writeTarGz(t, []tarEntry{{hdr: tar.Header{Name: abs, Mode: 0o644}, body: "x"}})
	dst := filepath.Join(parent, "dst")
	mustErr(t, Unpack("tar.gz", src, dst, ""), "unsafe")
	if exists(abs) {
		t.Fatal("file written at absolute path")
	}
}

func TestUnpackTar_RefusesDotDot(t *testing.T) {
	t.Parallel()
	parent := t.TempDir()
	src := writeTarGz(t, []tarEntry{{hdr: tar.Header{Name: "a/../../outside", Mode: 0o644}, body: "x"}})
	dst := filepath.Join(parent, "dst")
	mustErr(t, Unpack("tar.gz", src, dst, ""), "unsafe")
	if exists(filepath.Join(parent, "outside")) {
		t.Fatal("file written outside dst")
	}
}

func TestUnpackTar_RefusesSymlinkEscape(t *testing.T) {
	t.Parallel()
	for _, target := range []string{"../outside", "/etc", "a/../../outside", "../dst2"} {
		src := writeTarGz(t, []tarEntry{{hdr: tar.Header{Name: "l", Typeflag: tar.TypeSymlink, Linkname: target}}})
		dst := t.TempDir()
		mustErr(t, Unpack("tar.gz", src, dst, ""), "symlink")
		if exists(filepath.Join(dst, "l")) {
			t.Fatalf("%q: symlink created", target)
		}
	}
}

func TestUnpackTar_RefusesWriteThroughSymlink(t *testing.T) {
	t.Parallel()
	parent := t.TempDir()
	dst := filepath.Join(parent, "dst")
	// "dir -> ." is a legal link, but writing dir/x through it must not be.
	src := writeTarGz(t, []tarEntry{
		{hdr: tar.Header{Name: "sub/", Typeflag: tar.TypeDir, Mode: 0o755}},
		{hdr: tar.Header{Name: "sub/up", Typeflag: tar.TypeSymlink, Linkname: ".."}},
		{hdr: tar.Header{Name: "sub/up/x", Mode: 0o644}, body: "x"},
	})
	if err := Unpack("tar.gz", src, dst, ""); err == nil {
		t.Fatal("expected error")
	}
	if exists(filepath.Join(dst, "x")) {
		t.Fatal("wrote through symlink")
	}
}

func TestUnpackTar_RefusesDotDotThroughSymlink(t *testing.T) {
	t.Parallel()
	// s1 -> "." then s2 -> "s1/.." looks inside lexically but the OS resolves
	// it to the parent of dst.
	src := writeTarGz(t, []tarEntry{
		{hdr: tar.Header{Name: "s1", Typeflag: tar.TypeSymlink, Linkname: "."}},
		{hdr: tar.Header{Name: "s2", Typeflag: tar.TypeSymlink, Linkname: "s1/.."}},
	})
	dst := t.TempDir()
	mustErr(t, Unpack("tar.gz", src, dst, ""), "symlink")
}

func TestUnpackTar_RefusesHardlinkEscape(t *testing.T) {
	t.Parallel()
	parent := t.TempDir()
	secret := filepath.Join(parent, "secret")
	if err := os.WriteFile(secret, []byte("s"), 0o600); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(parent, "dst")
	for _, target := range []string{"../secret", secret, "missing"} {
		src := writeTarGz(t, []tarEntry{{hdr: tar.Header{Name: "h", Typeflag: tar.TypeLink, Linkname: target}}})
		mustErr(t, Unpack("tar.gz", src, dst, ""), "hardlink")
		if exists(filepath.Join(dst, "h")) {
			t.Fatalf("%q: hardlink created", target)
		}
	}
}

func TestUnpackTar_RefusesSpecialFiles(t *testing.T) {
	t.Parallel()
	for _, typ := range []byte{tar.TypeChar, tar.TypeBlock, tar.TypeFifo} {
		src := writeTarGz(t, []tarEntry{{hdr: tar.Header{Name: "dev", Typeflag: typ, Mode: 0o644}}})
		dst := t.TempDir()
		mustErr(t, Unpack("tar.gz", src, dst, ""), "unsupported")
		if exists(filepath.Join(dst, "dev")) {
			t.Fatalf("type %c: created", typ)
		}
	}
}

func TestUnpackZip_RefusesSpecialFiles(t *testing.T) {
	t.Parallel()
	src := writeZip(t, []zipEntry{{name: "dev", mode: os.ModeNamedPipe | 0o644}})
	mustErr(t, Unpack("zip", src, t.TempDir(), ""), "unsupported")
}

func TestUnpackTar_DuplicateEntryIsError(t *testing.T) {
	t.Parallel()
	src := writeTarGz(t, []tarEntry{
		{hdr: tar.Header{Name: "f", Mode: 0o644}, body: "1"},
		{hdr: tar.Header{Name: "f", Mode: 0o644}, body: "2"},
	})
	if err := Unpack("tar.gz", src, t.TempDir(), ""); err == nil {
		t.Fatal("expected error for duplicate entry")
	}
}

func TestUnpack_SizeCap(t *testing.T) {
	t.Parallel()
	tarSrc := writeTarGz(t, []tarEntry{
		{hdr: tar.Header{Name: "a", Mode: 0o644}, body: "12345"},
		{hdr: tar.Header{Name: "b", Mode: 0o644}, body: "67890"},
	})
	zipSrc := writeZip(t, []zipEntry{
		{name: "a", mode: 0o644, body: "12345"},
		{name: "b", mode: 0o644, body: "67890"},
	})
	lim := limits{maxBytes: 8, maxEntries: 10}
	mustErr(t, unpack("tar.gz", tarSrc, t.TempDir(), "", lim), "size limit")
	mustErr(t, unpack("zip", zipSrc, t.TempDir(), "", lim), "size limit")
	lim.maxBytes = 10
	if err := unpack("tar.gz", tarSrc, t.TempDir(), "", lim); err != nil {
		t.Fatalf("exact size must pass: %v", err)
	}
}

func TestUnpack_EntryCap(t *testing.T) {
	t.Parallel()
	tarSrc := writeTarGz(t, []tarEntry{
		{hdr: tar.Header{Name: "a", Mode: 0o644}},
		{hdr: tar.Header{Name: "b", Mode: 0o644}},
		{hdr: tar.Header{Name: "c", Mode: 0o644}},
	})
	zipSrc := writeZip(t, []zipEntry{
		{name: "a", mode: 0o644}, {name: "b", mode: 0o644}, {name: "c", mode: 0o644},
	})
	lim := limits{maxBytes: 100, maxEntries: 2}
	mustErr(t, unpack("tar.gz", tarSrc, t.TempDir(), "", lim), "too many entries")
	mustErr(t, unpack("zip", zipSrc, t.TempDir(), "", lim), "too many entries")
}

func TestUnpack_DefaultLimits(t *testing.T) {
	t.Parallel()
	if defaultLimits.maxBytes != 4<<30 || defaultLimits.maxEntries != 100000 {
		t.Fatalf("defaults = %+v", defaultLimits)
	}
}

func TestUnpack_UnknownFormat(t *testing.T) {
	t.Parallel()
	mustErr(t, Unpack("rar", "x", t.TempDir(), ""), `"rar"`)
}
