// Package trust remembers which contents of the team vaults were approved. A
// team vault comes from the repository and can run code on whoever loads it.
package trust

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"vault/internal/atomicfile"
)

// Trust keeps the approvals of a project.
type Trust struct{ dir string }

// New returns the approvals kept in dir, the personal folder of the project.
func New(dir string) *Trust { return &Trust{dir: dir} }

func (t *Trust) path() string { return filepath.Join(t.dir, "trust.json") }

// load returns the approved hashes by vault name.
func (t *Trust) load() (map[string][]string, error) {
	data, err := os.ReadFile(t.path())
	if errors.Is(err, fs.ErrNotExist) {
		return map[string][]string{}, nil
	}
	if err != nil {
		return nil, err
	}
	var hashes map[string][]string
	// "null" decodes without an error into no map at all.
	if json.Unmarshal(data, &hashes) != nil || hashes == nil {
		return nil, fmt.Errorf("%s is not valid: delete it and approve the vaults again", t.path())
	}
	return hashes, nil
}

// Approved reports whether this exact content of the vault was approved.
func (t *Trust) Approved(name string, content []byte) (bool, error) {
	hashes, err := t.load()
	if err != nil {
		return false, err
	}
	return slices.Contains(hashes[name], hash(content)), nil
}

// Approve records this content. Earlier ones stay approved: worktrees of one
// project can have different versions of the file.
func (t *Trust) Approve(ctx context.Context, name string, content []byte) error {
	// Not the lock of the store, which who saves a team vault already holds.
	unlock, err := atomicfile.Lock(ctx, filepath.Join(t.dir, "trust.lock"))
	if err != nil {
		return err
	}
	defer unlock()
	hashes, err := t.load()
	if err != nil {
		return err
	}
	sum := hash(content)
	if slices.Contains(hashes[name], sum) {
		return nil
	}
	hashes[name] = append(hashes[name], sum)
	data, err := json.Marshal(hashes)
	if err != nil {
		return err
	}
	return atomicfile.Write(t.path(), data, 0o600)
}

func hash(content []byte) string {
	return fmt.Sprintf("%x", sha256.Sum256(content))
}
