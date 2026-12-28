package executor

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"vault/internal/store"
)

// Environ returns base, the environment of the plugin, as the person had it and
// with vars on top. No reference may be left in vars.
func Environ(base []string, vars []store.Resolved) []string {
	set := map[string]string{}
	for _, v := range vars {
		set[v.Name] = v.Value
	}
	// mb puts its own folder first in the PATH of a plugin, where a program would
	// win over the one of a virtualenv.
	runPath, changed := lookup(base, "MB_RUN_PATH")
	if _, ok := set["PATH"]; !ok && changed && runPath != "" {
		set["PATH"] = runPath
	}
	var out []string
	for _, entry := range base {
		name, _, _ := strings.Cut(entry, "=")
		_, replaced := set[name]
		// An empty MB_RUN_PATH is a person without a PATH.
		if replaced || madeByMB(name) || name == "PATH" && changed {
			continue
		}
		out = append(out, entry)
	}
	for name, value := range set {
		out = append(out, name+"="+value)
	}
	return out
}

// madeByMB reports whether mb created the variable for the plugin alone.
// MB_PLUGINS_DEV, a choice of the person, is not one of those.
func madeByMB(name string) bool {
	for _, prefix := range []string{"MB_FLAG_", "MB_SECRET_", "MB_PLUGIN_", "MB_COMPLETE"} {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	return slices.Contains([]string{"MB_PLUGIN", "MB_RUN_PATH", "MB_RUN_LIST", "MB_RUN_NAME", "MB_OUTPUT", "MB_YES"}, name)
}

func lookup(environ []string, name string) (string, bool) {
	for _, entry := range environ {
		if value, ok := strings.CutPrefix(entry, name+"="); ok {
			return value, true
		}
	}
	return "", false
}

// Argv returns what to run: one item is a line for the shell, more are a
// program and its arguments.
func Argv(args []string) []string {
	if len(args) == 1 {
		return []string{"/bin/sh", "-c", args[0]}
	}
	return args
}

// lookPath finds a program as a shell with this environment does. exec.LookPath
// uses the PATH of this process.
func lookPath(program string, environ []string) (string, error) {
	candidates := []string{program}
	byPath := strings.Contains(program, "/")
	if !byPath {
		candidates = nil
		path, _ := lookup(environ, "PATH")
		for _, dir := range filepath.SplitList(path) {
			if dir == "" {
				dir = "."
			}
			candidates = append(candidates, dir+"/"+program)
		}
	}
	const executable = 1
	err := &ExitError{codeNotFound, errors.New("command not found")}
	for _, candidate := range candidates {
		info, statErr := os.Stat(candidate)
		switch {
		case statErr != nil:
		case info.IsDir():
			// A folder in the PATH with the name of the program is not it.
			if byPath {
				err = &ExitError{CodeRefused, syscall.EISDIR}
			}
		case syscall.Access(candidate, executable) != nil:
			err = &ExitError{CodeRefused, syscall.EACCES}
		default:
			return candidate, nil
		}
	}
	return "", err
}
