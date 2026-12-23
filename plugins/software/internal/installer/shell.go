package installer

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"software/internal/catalog"
)

// A kind shell software (nvm) is a script the shell sources, not a command to
// link. Each one gets Data/shell/<name>.sh, rewritten on every install to
// point at the current version, and Data/init.sh sources them all, so the
// person adds one line to the rc file once. The plugin never edits rc files.

func (s *Service) shellDir() string { return filepath.Join(s.Layout.Data, "shell") }

func (s *Service) shellFile(name string) string {
	return filepath.Join(s.shellDir(), name+".sh")
}

// InitScript is the file the rc line sources.
func (s *Service) InitScript() string { return filepath.Join(s.Layout.Data, "init.sh") }

// InitLine is the line to add to ~/.zshrc or ~/.bashrc. It tolerates the file
// being gone, so removing the plugin never breaks a new shell.
func (s *Service) InitLine() string {
	q := shellQuote(s.InitScript())
	return "[ -f " + q + " ] && . " + q
}

func shellQuote(v string) string { return "'" + strings.ReplaceAll(v, "'", `'\''`) + "'" }

// shellScript loads one software. A variable the person already set wins, so
// an existing NVM_DIR keeps its Node versions where they are.
//
// EnvLinks are package files a tool expects in the folder a variable holds:
// nvm runs $NVM_DIR/nvm-exec, which loads the nvm.sh next to it. They are
// linked when the shell loads, because only then is the person's own value
// known. A file, or a link that does not point into ownDir, is left alone.
func shellScript(name, version, ownDir, dir string, art catalog.Artifact, env map[string]string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Written by mb software for %s %s; replaced on every install.\n", name, version)
	keys := make([]string, 0, len(env))
	for k := range env {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		v := env[k]
		val := shellQuote(v)
		if rest, ok := strings.CutPrefix(v, "~/"); ok {
			val = `"$HOME"/` + shellQuote(rest)
		}
		fmt.Fprintf(&b, "if [ -z \"${%s-}\" ]; then %s=%s; fi\nexport %s\n", k, k, val, k)
	}
	for _, k := range keys {
		for _, rel := range art.EnvLinks[k] {
			target := shellQuote(filepath.Join(dir, filepath.FromSlash(rel)))
			link := `"$` + k + `"/` + shellQuote(filepath.Base(rel))
			// -ef first: the usual case starts no extra process.
			fmt.Fprintf(&b, "if [ ! %s -ef %s ]; then\n", link, target)
			fmt.Fprintf(&b, "  if [ -e %s ]; then\n", link)
			fmt.Fprintf(&b, "    case \"$(command readlink %s)\" in\n      %s/*) command ln -sf %s %s ;;\n    esac\n",
				link, shellQuote(ownDir), target, link)
			fmt.Fprintf(&b, "  else\n    command mkdir -p \"$%s\" && command ln -sf %s %s\n  fi\nfi\n", k, target, link)
		}
	}
	fmt.Fprintf(&b, ". %s\n", shellQuote(filepath.Join(dir, filepath.FromSlash(art.Init))))
	return b.String()
}

// initSwap is the written shell script plus what is needed to take it back.
// The zero value (no script) does nothing.
type initSwap struct {
	s          *Service
	path       string
	old        []byte
	had, wrote bool
}

// placeInit writes Data/shell/<name>.sh for the version about to be swapped
// in, and refreshes init.sh. dir is the final version folder.
func (s *Service) placeInit(name string, p plan, dir string) (*initSwap, error) {
	a := &initSwap{s: s}
	if p.init == "" {
		return a, nil
	}
	path := s.shellFile(name)
	old, err := os.ReadFile(path)
	switch {
	case err == nil:
		a.old, a.had = old, true
	case !errors.Is(err, fs.ErrNotExist):
		return nil, err
	}
	if err := os.MkdirAll(s.shellDir(), 0o700); err != nil {
		return nil, err
	}
	body := shellScript(name, p.version, filepath.Join(s.Layout.Opt, name), dir, p.art, p.ver.Env)
	if err := writeAtomic(path, []byte(body)); err != nil {
		return nil, err
	}
	a.path, a.wrote = path, true
	if err := s.refreshInit(); err != nil {
		a.undo()
		return nil, err
	}
	return a, nil
}

func (a *initSwap) undo() {
	if a == nil || !a.wrote {
		return
	}
	if a.had {
		_ = writeAtomic(a.path, a.old)
	} else {
		_ = os.Remove(a.path)
	}
	_ = a.s.refreshInit()
	a.path = ""
}

// dropInit removes the script of name and refreshes init.sh.
func (s *Service) dropInit(name string) error {
	if err := removeGone(s.shellFile(name)); err != nil {
		return err
	}
	return s.refreshInit()
}

// refreshInit rewrites init.sh from the scripts in Data/shell. It lists each
// one by name instead of a glob: zsh stops on a glob that matches nothing.
func (s *Service) refreshInit() error {
	entries, err := os.ReadDir(s.shellDir())
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	var b strings.Builder
	b.WriteString("# Written by mb software: loads the shell tools it installed.\n")
	b.WriteString("# Add this line to ~/.zshrc or ~/.bashrc once:\n#   " + s.InitLine() + "\n")
	for _, e := range entries {
		n, ok := strings.CutSuffix(e.Name(), ".sh")
		if !ok || !e.Type().IsRegular() || !catalog.ValidName(n) {
			continue
		}
		q := shellQuote(s.shellFile(n))
		fmt.Fprintf(&b, "[ -f %s ] && . %s\n", q, q)
	}
	// The last test may be false; the rc file should not see a failure.
	b.WriteString(":\n")
	if err := os.MkdirAll(s.Layout.Data, 0o700); err != nil {
		return err
	}
	return writeAtomic(s.InitScript(), []byte(b.String()))
}

// writeAtomic replaces path through a temp file and rename, so a shell never
// sources half a script.
func writeAtomic(path string, b []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	_, werr := f.Write(b)
	cerr := f.Close()
	if err := errors.Join(werr, cerr, os.Chmod(tmp, 0o644)); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}
