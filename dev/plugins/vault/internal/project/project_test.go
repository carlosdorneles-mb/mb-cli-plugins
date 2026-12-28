package project

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// isolate keeps git away from the configuration and the repositories of the
// user, and returns an empty folder with its symlinks resolved.
func isolate(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", dir)
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(dir, "gitconfig"))
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(dir))
	return dir
}

func git(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@t"}, args...)...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func mkdir(t *testing.T, parts ...string) string {
	t.Helper()
	dir := filepath.Join(parts...)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

func find(t *testing.T, dir string) Project {
	t.Helper()
	p, err := Find(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestFind(t *testing.T) {
	base := isolate(t)
	repo := mkdir(t, base, "My Repo_1")
	git(t, repo, "init", "-q")
	git(t, repo, "commit", "-q", "--allow-empty", "-m", "x")
	sub := mkdir(t, repo, "a", "b")

	main := find(t, sub)
	if main.Root != repo {
		t.Errorf("Root = %q, want %q", main.Root, repo)
	}
	if !regexp.MustCompile(`^my-repo-1-[0-9a-f]{16}$`).MatchString(main.ID) {
		t.Errorf("ID = %q", main.ID)
	}
	if got := find(t, repo); got != main {
		t.Errorf("Find(root) = %+v, want %+v", got, main)
	}

	link := filepath.Join(base, "link")
	if err := os.Symlink(sub, link); err != nil {
		t.Fatal(err)
	}
	if got := find(t, link); got != main {
		t.Errorf("Find(symlink) = %+v, want %+v", got, main)
	}

	tree := filepath.Join(base, "other-tree")
	git(t, repo, "worktree", "add", "-q", tree)
	if got := find(t, tree); got.ID != main.ID || got.Root != tree {
		t.Errorf("Find(worktree) = %+v, want root %q and ID %q", got, tree, main.ID)
	}

	clone := filepath.Join(mkdir(t, base, "elsewhere"), "My Repo_1")
	git(t, base, "clone", "-q", repo, clone)
	if got := find(t, clone); got.ID == main.ID {
		t.Errorf("clone has the ID of the original, %q", got.ID)
	}
}

func TestFindOutsideGit(t *testing.T) {
	for _, withoutGit := range []bool{false, true} {
		base := isolate(t)
		if withoutGit {
			t.Setenv("PATH", t.TempDir())
		}
		marked := mkdir(t, base, "marked")
		mkdir(t, marked, ".mb")
		deep := mkdir(t, marked, "a", "b")
		plain := mkdir(t, base, "plain")
		// A file called .mb does not mark a project.
		if err := os.WriteFile(filepath.Join(plain, ".mb"), nil, 0o644); err != nil {
			t.Fatal(err)
		}
		if got := find(t, deep); got.Root != marked || got.ID != find(t, marked).ID {
			t.Errorf("without git %v: Find(deep) = %+v, want root %q", withoutGit, got, marked)
		}
		if got := find(t, plain); got.Root != plain || got.ID == find(t, marked).ID {
			t.Errorf("without git %v: Find(plain) = %+v, want root %q", withoutGit, got, plain)
		}
	}
}

// git sets these for its hooks, and they would name another repository.
func TestFindIgnoresRepositoryVariables(t *testing.T) {
	base := isolate(t)
	victim, other := mkdir(t, base, "victim"), mkdir(t, base, "other")
	git(t, victim, "init", "-q")
	git(t, other, "init", "-q")
	deep := mkdir(t, victim, "deep")
	want := find(t, deep)
	for name, value := range map[string]string{
		"GIT_DIR":        filepath.Join(other, ".git"),
		"GIT_WORK_TREE":  other,
		"GIT_COMMON_DIR": filepath.Join(other, ".git"),
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv(name, value)
			if got := find(t, deep); got != want {
				t.Errorf("Find = %+v, want %+v", got, want)
			}
		})
	}
}

// Not a test of its own: the hook of TestFindFromHook runs this binary.
func TestHookHelper(t *testing.T) {
	out := os.Getenv("VAULT_TEST_OUT")
	if out == "" {
		t.Skip("only runs inside a git hook")
	}
	var lines string
	for _, dir := range filepath.SplitList(os.Getenv("VAULT_TEST_DIRS")) {
		p := find(t, dir)
		lines += p.Root + " " + p.ID + "\n"
	}
	if err := os.WriteFile(out, []byte(lines), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestFindFromHook(t *testing.T) {
	base := isolate(t)
	victim, other := mkdir(t, base, "victim"), mkdir(t, base, "other")
	git(t, victim, "init", "-q")
	git(t, other, "init", "-q")
	git(t, other, "commit", "-q", "--allow-empty", "-m", "x")
	tree := filepath.Join(base, "tree")
	git(t, other, "worktree", "add", "-q", tree)
	dirs := []string{victim, mkdir(t, tree, "deep")}
	var want string
	for _, dir := range dirs {
		p := find(t, dir)
		want += p.Root + " " + p.ID + "\n"
	}

	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(base, "out")
	t.Setenv("VAULT_TEST_BIN", self)
	t.Setenv("VAULT_TEST_OUT", out)
	t.Setenv("VAULT_TEST_DIRS", strings.Join(dirs, string(os.PathListSeparator)))
	hook := filepath.Join(other, ".git", "hooks", "pre-commit")
	mkdir(t, filepath.Dir(hook))
	if err := os.WriteFile(hook, []byte("#!/bin/sh\nexec \"$VAULT_TEST_BIN\" -test.run='^TestHookHelper$'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	git(t, tree, "commit", "-q", "--allow-empty", "-m", "y")

	if got, err := os.ReadFile(out); err != nil || string(got) != want {
		t.Errorf("inside the hook: %q, %v; want %q", got, err, want)
	}
}

// A repository can commit a folder shaped like a bare repository, whose
// configuration puts the work tree wherever it wants.
func TestFindIgnoresBareRepositoryInside(t *testing.T) {
	base := isolate(t)
	out, err := exec.Command("git", "version").Output()
	if err != nil {
		t.Fatal(err)
	}
	var major, minor int
	if _, err := fmt.Sscanf(string(out), "git version %d.%d", &major, &minor); err != nil {
		t.Fatal(err)
	}
	if major < 2 || major == 2 && minor < 38 {
		t.Skip("safe.bareRepository needs git 2.38")
	}

	clone := mkdir(t, base, "clone")
	git(t, clone, "init", "-q")
	fake := mkdir(t, clone, "fake")
	mkdir(t, fake, "refs")
	mkdir(t, fake, "objects")
	for name, content := range map[string]string{
		"HEAD":   "ref: refs/heads/main\n",
		"config": "[core]\n\trepositoryformatversion = 0\n\tbare = false\n\tworktree = ../../\n",
	} {
		if err := os.WriteFile(filepath.Join(fake, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	p, err := Find(context.Background(), fake)
	if err == nil && p.Root != clone {
		t.Errorf("Root = %q, outside of %q", p.Root, clone)
	}
}

func TestFindNeedsGitInRepository(t *testing.T) {
	base := isolate(t)
	repo := mkdir(t, base, "repo")
	git(t, repo, "init", "-q")
	linked := mkdir(t, base, "linked")
	if err := os.WriteFile(filepath.Join(linked, ".git"), []byte("gitdir: x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	dirs := []string{repo, mkdir(t, repo, "a", ".mb"), linked}
	t.Setenv("PATH", t.TempDir())
	for _, dir := range dirs {
		if p, err := Find(context.Background(), dir); err == nil || !strings.Contains(err.Error(), "git is needed") {
			t.Errorf("Find(%q) = %+v, %v; want an error that says git is needed", dir, p, err)
		}
	}
}

func TestFindReturnsGitErrors(t *testing.T) {
	repo := mkdir(t, isolate(t), "repo")
	git(t, repo, "init", "-q")
	mkdir(t, repo, ".mb")

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Find(ctx, repo); !errors.Is(err, context.Canceled) {
		t.Errorf("canceled: error = %v", err)
	}

	// Makes git refuse the repository as one of another user (safe.directory).
	t.Setenv("GIT_TEST_ASSUME_DIFFERENT_OWNER", "1")
	p, err := Find(context.Background(), repo)
	if err == nil || !regexp.MustCompile(`safe\.directory`).MatchString(err.Error()) {
		t.Errorf("Find = %+v, %v; want the safe.directory error of git", p, err)
	}
}
