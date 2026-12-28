//go:build unix

package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"software/internal/catalog"
)

// TestHelperProcess is the plugin binary for TestSignal_*: it wires the
// signals as main does and runs the command after "--".
func TestHelperProcess(t *testing.T) {
	if os.Getenv("SOFTWARE_SIGNAL_HELPER") != "1" {
		t.Skip("helper process only")
	}
	args := os.Args
	for i, a := range args {
		if a == "--" {
			args = args[i+1:]
			break
		}
	}
	ctx, stop := signalContext()
	code := run(ctx, args, os.Getenv, os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

// mb forwards SIGHUP and SIGQUIT to the plugin, and closing the terminal
// sends SIGHUP. Go's default action for both exits at once, without running
// defers, which would leave the download in /tmp. Every one of these signals
// must cancel the install and let the work dir go.
func TestSignal_InstallCleansWorkDir(t *testing.T) {
	t.Parallel()
	for _, sig := range []syscall.Signal{syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGQUIT} {
		t.Run(sig.String(), func(t *testing.T) {
			t.Parallel()
			started := make(chan struct{}, 1)
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte("partial"))
				w.(http.Flusher).Flush()
				started <- struct{}{}
				select {
				case <-r.Context().Done():
				case <-time.After(20 * time.Second):
				}
			}))
			t.Cleanup(srv.Close)

			root := t.TempDir()
			file := fmt.Sprintf("sig-%d-%d-tool", os.Getpid(), int(sig))
			cmd := helperInstall(t, root, srv, file)
			done := make(chan error, 1)
			go func() { done <- cmd.Wait() }()
			t.Cleanup(func() { _ = cmd.Process.Kill() })

			select {
			case <-started:
			case err := <-done:
				t.Fatalf("helper exited before the download started: %v", err)
			case <-time.After(15 * time.Second):
				t.Fatal("download never started")
			}
			workdir := findWorkdir(t, file)
			// A leaked dir is removed by the test, never left in /tmp.
			t.Cleanup(func() { _ = os.RemoveAll(workdir) })

			if err := cmd.Process.Signal(sig); err != nil {
				t.Fatal(err)
			}
			var err error
			select {
			case err = <-done:
			case <-time.After(15 * time.Second):
				t.Fatal("helper did not exit after the signal")
			}
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != 130 {
				t.Fatalf("helper exit = %v, want code 130 (a handled cancel)", err)
			}
			if _, err := os.Lstat(workdir); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("work dir %s left behind after %s: %v", workdir, sig, err)
			}
		})
	}
}

// helperInstall starts the helper on "install tool", with a catalog whose
// only download is file on srv, trusted through SSL_CERT_FILE.
func helperInstall(t *testing.T, root string, srv *httptest.Server, file string) *exec.Cmd {
	t.Helper()
	certFile := filepath.Join(root, "cert.pem")
	cert := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})
	if err := os.WriteFile(certFile, cert, 0o600); err != nil {
		t.Fatal(err)
	}
	h := sha256.Sum256([]byte("never served whole"))
	entry := fmt.Sprintf("name: tool\ndescription: A tool\nkind: cli\nrecommended: \"1.0\"\nversions:\n  \"1.0\":\n    source: url\n"+
		"    artifacts:\n      %s:\n        url: %s/%s\n        sha256: %s\n        format: binary\n        bin: [tool]\n",
		catalog.Current(), srv.URL, file, hex.EncodeToString(h[:]))
	cat := filepath.Join(root, "plugin", "catalog")
	if err := os.MkdirAll(cat, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cat, "tool.yaml"), []byte(entry), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestHelperProcess$", "--", "install", "tool")
	// A PATH with nothing in it keeps the helper away from a real mbkit and
	// the real mb.log; the error line it would log does not matter here.
	cmd.Env = []string{
		"SOFTWARE_SIGNAL_HELPER=1",
		"PATH=" + filepath.Join(root, "nobin"),
		"HOME=" + filepath.Join(root, "home"),
		"MB_PLUGIN_DIR=" + filepath.Join(root, "plugin"),
		"MB_PLUGIN_DATA=" + filepath.Join(root, "data"),
		"SSL_CERT_FILE=" + certFile,
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	return cmd
}

// findWorkdir waits for the /tmp work dir that holds the download named file.
func findWorkdir(t *testing.T, file string) string {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		m, _ := filepath.Glob(filepath.Join("/tmp", "mb-software-*", file))
		if len(m) == 1 {
			return filepath.Dir(m[0])
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("no work dir holds %s", file)
	return ""
}
