// Package project finds the project of a folder: its git repository or, outside
// git, a folder marked with .mb.
package project

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// Project is where the vaults of a folder belong.
type Project struct{ Root, ID string }

var notInID = regexp.MustCompile(`[^a-z0-9-]`)

var errNoRepository = errors.New("not a git repository")

// git exports these to its hooks, and they name the repository whatever the
// folder is. The rest of its variables stay: the -c configuration among them
// can carry safe.directory.
var repositoryVars = []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_COMMON_DIR"}

// Find returns the project of dir.
func Find(ctx context.Context, dir string) (Project, error) {
	// git runs on the physical folder, and its relative answers start there.
	dir, err := filepath.Abs(dir)
	if err == nil {
		dir, err = filepath.EvalSymlinks(dir)
	}
	if err != nil {
		return Project{}, err
	}
	root, common, err := repository(ctx, dir)
	if errors.Is(err, errNoRepository) {
		root, err = markedFolder(dir)
		if err != nil {
			return Project{}, err
		}
		return newProject(root, filepath.Base(root), root), nil
	}
	if err != nil {
		return Project{}, err
	}
	// Named after the folder of the common dir, so that worktrees agree.
	return newProject(root, filepath.Base(filepath.Dir(common)), common), nil
}

func newProject(root, name, key string) Project {
	sum := sha256.Sum256([]byte(key))
	return Project{Root: root, ID: fmt.Sprintf("%s-%x", notInID.ReplaceAllString(strings.ToLower(name), "-"), sum[:8])}
}

// repository returns the root and the common git dir of the repository of dir.
// Without git, dir counts as outside one unless a .git says otherwise.
func repository(ctx context.Context, dir string) (root, common string, err error) {
	var stdout, stderr bytes.Buffer
	// Without it, a folder committed to look like a bare repository chooses the root.
	cmd := exec.CommandContext(ctx, "git", "-c", "safe.bareRepository=explicit", "rev-parse", "--show-toplevel", "--git-common-dir")
	cmd.Dir, cmd.Stdout, cmd.Stderr = dir, &stdout, &stderr
	// The message of git is matched below.
	cmd.Env = append(slices.DeleteFunc(os.Environ(), func(v string) bool {
		name, _, _ := strings.Cut(v, "=")
		return slices.Contains(repositoryVars, name)
	}), "LC_ALL=C")
	if err := cmd.Run(); err != nil {
		switch {
		case ctx.Err() != nil:
			return "", "", ctx.Err()
		case errors.Is(err, exec.ErrNotFound):
			return "", "", withoutGit(dir)
		// "(or any" leaves out a broken .git, which git reports with the same words.
		case strings.Contains(stderr.String(), "not a git repository (or any"):
			return "", "", errNoRepository
		}
		return "", "", fmt.Errorf("git rev-parse: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	root, common, ok := strings.Cut(strings.TrimSuffix(stdout.String(), "\n"), "\n")
	if !ok {
		return "", "", errors.New("git rev-parse: unexpected output")
	}
	if !filepath.IsAbs(common) {
		common = filepath.Join(dir, common)
	}
	if root, err = filepath.EvalSymlinks(root); err != nil {
		return "", "", err
	}
	common, err = filepath.EvalSymlinks(common)
	return root, common, err
}

// withoutGit refuses to guess the project of a repository: it would have another
// ID than with git, and so other vaults and approvals.
func withoutGit(dir string) error {
	for at := dir; ; at = filepath.Dir(at) {
		_, err := os.Lstat(filepath.Join(at, ".git"))
		switch {
		case err == nil:
			return fmt.Errorf("git is needed to find the project of %s: install it or add it to PATH", at)
		case !errors.Is(err, fs.ErrNotExist):
			return err
		case at == filepath.Dir(at):
			return errNoRepository
		}
	}
}

// markedFolder returns the nearest folder, from dir up, that has .mb, or dir.
func markedFolder(dir string) (string, error) {
	for at := dir; ; at = filepath.Dir(at) {
		info, err := os.Stat(filepath.Join(at, ".mb"))
		switch {
		case err == nil && info.IsDir():
			return at, nil
		case err != nil && !errors.Is(err, fs.ErrNotExist):
			return "", err
		case at == filepath.Dir(at):
			return dir, nil
		}
	}
}
