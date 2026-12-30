package executor

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestExecEncrypted(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.global(t, "dev", "env:\n  API_TOKEN: "+typed+"\n")
	cmd := exec.Command(binary, "encrypt", "dev")
	cmd.Dir, cmd.Env = w.work, w.env
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("encrypt: %v, %s", err, out)
	}
	data, err := os.ReadFile(filepath.Join(w.data, "global", "dev.yaml"))
	if err != nil || strings.Contains(string(data), typed) {
		t.Fatalf("vault = %q, %v", data, err)
	}
	check := func(name string, env []string, code int, stdout, stderr string) {
		t.Helper()
		gotCode, gotOut, gotErr := w.run(t, env, "cat; echo $API_TOKEN")
		if gotCode != code || gotOut != stdout || !strings.Contains(gotErr, stderr) || strings.Contains(gotErr, typed) {
			t.Errorf("%s: code %d, stdout %q, stderr %q", name, gotCode, gotOut, gotErr)
		}
	}
	check("read", nil, 0, typed+"\n", "vault dev")
	check("locked", []string{"FAKE_LOCKED=1"}, 1, "", "cannot read the key")
	check("replaced, so the key is not needed", []string{"FAKE_LOCKED=1", `MB_FLAG_ENV=["API_TOKEN=x"]`}, 0, "x\n", "")
	if err := os.Remove(w.data + ".keychain"); err != nil {
		t.Fatal(err)
	}
	check("lost key", nil, 1, "", "set it again with mb vault set dev")
}
