package installer

import (
	"context"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"software/internal/catalog"
	"software/internal/verify"
)

// versionTimeout bounds each version lookup, so one slow tool cannot hold the
// list. Python tools take close to a second to start.
const versionTimeout = 2 * time.Second

// Outside is a copy of a software that this plugin did not install. Where is
// empty when there is none, and Version when it could not be read.
type Outside struct{ Where, Version string }

// FoundOutside looks for a copy of sw that this plugin did not install. It is
// a hint for the person: a copy in an unusual place is missed, and a different
// program with the same command name is taken for it.
func (s *Service) FoundOutside(ctx context.Context, sw catalog.Software, version string, getenv func(string) string) Outside {
	ctx, cancel := context.WithTimeout(ctx, versionTimeout)
	defer cancel()
	if found := s.foundNative(ctx, sw, version, getenv); found.Where != "" {
		return found
	}
	return s.foundFlatpak(ctx, sw.Flatpak)
}

func (s *Service) foundNative(ctx context.Context, sw catalog.Software, version string, getenv func(string) string) Outside {
	ver := sw.Versions[version]
	art, _ := ver.ArtifactFor(s.CurrentPlatform())
	switch {
	case sw.Shell():
		// A shell function has no command in the PATH, only its own folder.
		where, env := s.foundShell(ver, art, getenv)
		return Outside{where, s.shellVersion(ctx, where, env, sw.VersionCommand)}
	case hasApp(art):
		for _, dir := range []string{"/Applications", s.Layout.Apps} {
			if p := filepath.Join(dir, art.App+".app"); art.App != "" && s.foreign(p) {
				return Outside{p, s.appVersion(ctx, p)}
			}
		}
		return Outside{}
	case sw.ScopeFor(version, s.CurrentPlatform()) == "system":
		for _, name := range []string{debPackage(art.URL), sw.Name} {
			if found := s.foundPackage(ctx, name); found.Where != "" {
				return found
			}
		}
		return Outside{}
	}
	where := s.foundCommand(sw.Name, append(slices.Clone(ver.Bin), art.Bin...))
	if name, ok := strings.CutPrefix(where, "/snap/bin/"); ok {
		return Outside{where, s.snapVersion(ctx, name)}
	}
	if art.Format == "deb" {
		if found := s.foundPackage(ctx, s.packageOf(ctx, where)); found.Where != "" {
			return found
		}
	}
	return Outside{where, s.commandVersion(ctx, where, s.versionCommand(sw, version))}
}

// versionCommand is what prints the version of sw, or nil when the catalog
// names no command for it.
func (s *Service) versionCommand(sw catalog.Software, version string) []string {
	if len(sw.VersionCommand) > 0 {
		return sw.VersionCommand
	}
	ver := sw.Versions[version]
	art, _ := ver.ArtifactFor(s.CurrentPlatform())
	if v := ver.VerifyFor(art); v != nil && v.Type == "command" {
		return append([]string{path.Base(v.Bin)}, v.Args...)
	}
	return nil
}

// PackagePrefix opens the Where of a copy that is a Debian package.
const PackagePrefix = "package "

// foundFlatpak asks flatpak, because its apps have no command in the PATH.
func (s *Service) foundFlatpak(ctx context.Context, id string) Outside {
	if id == "" || !s.onLinux() {
		return Outside{}
	}
	out, err := s.Runner.Run(ctx, verify.Cmd{Name: "flatpak", Args: []string{"list", "--app", "--columns=application,version"}})
	if err != nil {
		return Outside{}
	}
	for _, line := range strings.Split(out, "\n") {
		if app, version, _ := strings.Cut(line, "\t"); app == id {
			return Outside{"flatpak " + id, oneLine(strings.TrimSpace(version))}
		}
	}
	return Outside{}
}

// snapVersion takes the snap from the command, which is <snap> or <snap>.<app>.
func (s *Service) snapVersion(ctx context.Context, command string) string {
	name, _, _ := strings.Cut(command, ".")
	if s.Runner == nil {
		return ""
	}
	out, err := s.Runner.Run(ctx, verify.Cmd{Name: "snap", Args: []string{"list", name}})
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(out, "\n") {
		if f := strings.Fields(line); len(f) > 1 && f[0] == name {
			return oneLine(f[1])
		}
	}
	return ""
}

func (s *Service) onLinux() bool {
	return s.Runner != nil && strings.HasPrefix(string(s.CurrentPlatform()), "linux/")
}

// commandVersion runs only a command the catalog names for this: any other,
// such as a desktop app, could open a window.
func (s *Service) commandVersion(ctx context.Context, where string, command []string) string {
	if s.Runner == nil || where == "" || len(command) == 0 || command[0] != filepath.Base(where) {
		return ""
	}
	found, err := verify.CommandVersion(ctx, s.Runner, verify.Cmd{Name: where, Args: command[1:], WaitDelay: 100 * time.Millisecond})
	if err != nil {
		return ""
	}
	return found
}

// shellVersion loads the script in a bash of its own and calls the function
// there. The paths and the command are arguments, never part of the program.
// --no-use is for nvm, which would otherwise activate a Node.js version.
func (s *Service) shellVersion(ctx context.Context, where, env string, command []string) string {
	if s.Runner == nil || where == "" || len(command) == 0 {
		return ""
	}
	args := append([]string{"-c", `. "$0" --no-use >/dev/null && "$@"`, where}, command...)
	found, err := verify.CommandVersion(ctx, s.Runner, verify.Cmd{
		Name: "bash", Args: args, Env: []string{env}, WaitDelay: 100 * time.Millisecond,
	})
	if err != nil {
		return ""
	}
	return found
}

func (s *Service) appVersion(ctx context.Context, app string) string {
	if s.Runner == nil {
		return ""
	}
	found, err := verify.AppVersion(ctx, s.Runner, app)
	if err != nil {
		return ""
	}
	return oneLine(found)
}

func (s *Service) foundCommand(name string, bins []string) string {
	look := s.LookPath
	if look == nil {
		look = exec.LookPath
	}
	// The software name is a guess for a package that declares no command. With
	// commands, only their exact names count: "postman" is the Postman CLI,
	// while the app is "Postman".
	if len(bins) == 0 {
		bins = []string{name}
	}
	for _, b := range bins {
		if p, err := look(path.Base(b)); err == nil && s.foreign(p) {
			return p
		}
	}
	return ""
}

// debPackage takes the package name from a file named as Debian does,
// <package>_<version>_<arch>.deb. Vendors that name the file otherwise get "",
// and the software name is the guess left: only the download has the real one.
func debPackage(url string) string {
	file, ok := strings.CutSuffix(path.Base(url), ".deb")
	if parts := strings.Split(file, "_"); ok && len(parts) == 3 {
		return parts[0]
	}
	return ""
}

// packageOf names the Debian package that owns the command at where, or "".
func (s *Service) packageOf(ctx context.Context, where string) string {
	if where == "" || !s.onLinux() {
		return ""
	}
	// The command is often a link made by the package's scripts, which dpkg
	// does not know; the file it leads to is in the package.
	file, err := filepath.EvalSymlinks(where)
	if err != nil {
		return ""
	}
	out, err := s.Runner.Run(ctx, verify.Cmd{Name: "dpkg", Args: []string{"-S", file}})
	if err != nil {
		return ""
	}
	owner, _, _ := strings.Cut(out, ": ")
	name, _, _ := strings.Cut(owner, ":") // the architecture: "tool:amd64"
	if !aptPackageRe.MatchString(name) {
		return ""
	}
	return name
}

func (s *Service) foundPackage(ctx context.Context, name string) Outside {
	if name == "" || !s.onLinux() {
		return Outside{}
	}
	version := s.installedPackage(ctx, name)
	if version == "" {
		return Outside{}
	}
	return Outside{PackagePrefix + name, oneLine(version)}
}

// foundShell also returns the variable, as NAME=folder, the script is loaded with.
func (s *Service) foundShell(ver catalog.Version, art catalog.Artifact, getenv func(string) string) (where, env string) {
	for k, def := range ver.Env {
		dir := getenv(k)
		if rest, ok := strings.CutPrefix(def, "~/"); dir == "" && ok {
			dir = filepath.Join(getenv("HOME"), rest)
		}
		if p := filepath.Join(dir, path.Base(art.Init)); filepath.IsAbs(p) && s.foreign(p) {
			return p, k + "=" + dir
		}
	}
	return "", ""
}

// foreign reports whether p exists and is not a link this plugin left behind.
func (s *Service) foreign(p string) bool {
	target, err := filepath.EvalSymlinks(p)
	if err != nil {
		return false
	}
	opt, err := filepath.EvalSymlinks(s.Layout.Opt)
	return err != nil || !strings.HasPrefix(target, opt+string(os.PathSeparator))
}
