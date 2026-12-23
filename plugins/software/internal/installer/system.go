package installer

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"software/internal/catalog"
	"software/internal/fetch"
	"software/internal/store"
	"software/internal/verify"
)

// ErrNeedsAdmin marks a scope system install on an account without sudo.
var ErrNeedsAdmin = errors.New("requires admin")

type adminError struct{ name string }

func (e *adminError) Error() string {
	return e.name + " requires admin rights (sudo), which were not granted"
}

// NeedsAdmin is the error of an operation on name that sudo was refused for.
func NeedsAdmin(name string) error { return &adminError{name} }

func (e *adminError) Is(target error) bool { return target == ErrNeedsAdmin }

// DefaultCanSudo reports whether privileged commands can run. A cached or
// passwordless sudo is enough; otherwise it asks for the password with
// `sudo -v`, but only when a person can answer (stdin and stderr are
// terminals). The prompt talks to the terminal directly, so it bypasses the
// Runner. Later commands use `sudo -n`, which relies on the credentials this
// caches and can never hang waiting for a password.
func DefaultCanSudo(ctx context.Context) bool {
	if _, err := exec.LookPath("sudo"); err != nil {
		return false
	}
	if exec.CommandContext(ctx, "sudo", "-n", "true").Run() == nil {
		return true
	}
	if !isTerminalFile(os.Stdin) || !isTerminalFile(os.Stderr) {
		return false
	}
	cmd := exec.CommandContext(ctx, "sudo", "-v")
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	return cmd.Run() == nil
}

// isTerminalFile avoids a dependency: a character device is a terminal except
// /dev/null, which is one too and is what a detached process gets.
func isTerminalFile(f *os.File) bool {
	fi, err := f.Stat()
	if err != nil || fi.Mode()&fs.ModeCharDevice == 0 {
		return false
	}
	null, err := os.Stat(os.DevNull)
	return err != nil || !os.SameFile(fi, null)
}

func (s *Service) canSudo(ctx context.Context) bool {
	return s.CanSudo != nil && s.CanSudo(ctx)
}

// sudoCmd builds a privileged command. -n makes sudo fail instead of waiting
// for a password.
func sudoCmd(args ...string) verify.Cmd {
	return verify.Cmd{Name: "sudo", Args: append([]string{"-n"}, args...)}
}

// planSystem accepts only a deb or pkg download. apt and brew would need the
// package manager to run as root on its own terms, which this plugin does
// not do.
func (s *Service) planSystem(name, version string, ver catalog.Version) (plan, error) {
	if ver.Source != "github" && ver.Source != "url" {
		return plan{}, fmt.Errorf("%s: source %s is not supported with scope system", name, ver.Source)
	}
	plat := s.Platform
	if plat == "" {
		plat = catalog.Current()
	}
	art, ok := ver.ArtifactFor(plat)
	if !ok {
		return plan{}, fmt.Errorf("%s %s has no download for %s", name, version, plat)
	}
	if art.Format != "deb" && art.Format != "pkg" {
		return plan{}, fmt.Errorf("%s: format %s is not supported with scope system", name, art.Format)
	}
	// Nothing is linked for a system install, so only dpkg can check it, and
	// only against the downloaded file.
	ver.Verify = ver.VerifyFor(art)
	if ver.Verify != nil && !(ver.Verify.Type == "dpkg" && art.Format == "deb") {
		return plan{}, fmt.Errorf("%s %s: verify %s is not supported with scope system", name, version, ver.Verify.Type)
	}
	art.Bin = nil
	// finishPlan refuses a download without a sha256, so root never runs
	// bytes that only vouch for themselves.
	p, err := finishPlan(name, version, ver, art)
	if err != nil {
		return p, err
	}
	p.system = true
	return p, nil
}

// NeedsSudo reports whether Install of req would run a command with sudo. What
// Install refuses needs none.
func (s *Service) NeedsSudo(ctx context.Context, req Request) bool {
	p, err := s.plan(req)
	if err != nil || !p.system {
		return false
	}
	st, err := s.Layout.LoadState()
	if err != nil {
		return false
	}
	if rec, had := st.Records[req.Name]; had && rec.Scope != "system" {
		return false
	}
	noop, have := s.nothingToInstall(ctx, req, p, st)
	return !noop && have == ""
}

// nothingToInstall says that the record is at the version of p already, or
// which installed version, taken there by apt, makes the install needless.
func (s *Service) nothingToInstall(ctx context.Context, req Request, p plan, st store.State) (noop bool, have string) {
	rec, recorded := st.Records[req.Name]
	if !recorded {
		return false, ""
	}
	rec, _ = s.Live(ctx, rec)
	if rec.Scope == "system" && rec.Version == p.version && !req.Force {
		return true, ""
	}
	return false, s.alreadyThere(ctx, req, rec, p.version)
}

// installSystem downloads and verifies the package as the current user and
// only then hands it to sudo. Nothing under the user's home changes except
// the state file, and that is written last.
func (s *Service) installSystem(ctx context.Context, req Request, p plan) (Result, error) {
	name := req.Name
	res := Result{Name: name, Version: p.version}
	// Read without the lock only to know whether there is anything to install:
	// a no-op must not ask for a password. It is read again under the lock.
	seen, err := s.Layout.LoadState()
	if err != nil {
		return res, err
	}
	noop, have := s.nothingToInstall(ctx, req, p, seen)
	// Checked before the lock, the work dir and the download: an account
	// without sudo must not wait for a file it can never install.
	if !noop && have == "" && !s.canSudo(ctx) {
		return res, &adminError{name}
	}
	if s.Runner == nil {
		return res, errors.New("no command runner to install the package")
	}

	unlock, err := s.Layout.Lock()
	if err != nil {
		return res, err
	}
	defer unlock()
	st, err := s.Layout.LoadState()
	if err != nil {
		return res, err
	}
	prev, had := st.Records[name]
	if had && prev.Scope != "system" {
		return res, fmt.Errorf("%s is installed for this user; remove it first (mb software remove %s)", name, name)
	}
	prev, _ = s.Live(ctx, prev)
	// There is no folder or link to inspect, so the record is all there is;
	// --force reinstalls.
	if had && prev.Version == p.version && !req.Force {
		return s.keepVersion(st, prev, req, res)
	}
	if had && have != "" {
		return s.catchUp(st, prev, have, res)
	}

	wd, err := fetch.NewWorkdir()
	if err != nil {
		return res, err
	}
	defer wd.Close()
	file, err := s.download(ctx, wd.Path(), name, p)
	if err != nil {
		return res, fmt.Errorf("%s %s: %w", name, p.version, err)
	}
	// apt-get takes an argument as a local file only when it ends in .deb, and
	// the download keeps the name from the URL. The hash was checked by Fetch.
	fixed := filepath.Join(wd.Path(), "package."+p.art.Format)
	if err := os.Rename(file.Path, fixed); err != nil {
		return res, fmt.Errorf("%s %s: %w", name, p.version, err)
	}
	file.Path = fixed
	if p.ver.Verify != nil {
		if err := verify.Check(ctx, s.Runner, *p.ver.Verify, verify.Target{Deb: file.Path}, "", "", p.version); err != nil {
			return res, fmt.Errorf("%s %s: %w", name, p.version, err)
		}
		s.log("debug", "Verified "+name+" "+p.version)
	}
	// An absolute path under /tmp: apt reads it as a local file, and no
	// argument can start with "-".
	if !filepath.IsAbs(file.Path) {
		return res, fmt.Errorf("%s %s: download path %q is not absolute", name, p.version, file.Path)
	}

	var install verify.Cmd
	pkg, preexisting := "", prev.Preexisting
	switch p.art.Format {
	case "deb":
		out, err := s.Runner.Run(ctx, verify.Cmd{Name: "dpkg-deb", Args: []string{"-f", file.Path, "Package"}})
		if err != nil {
			return res, fmt.Errorf("%s %s: read package name: %w", name, p.version, err)
		}
		pkg = strings.TrimSpace(out)
		if !aptPackageRe.MatchString(pkg) {
			return res, fmt.Errorf("%s %s: invalid package name %q in the .deb", name, p.version, pkg)
		}
		// Another package would go in next to the one it should replace.
		if req.TakeOver != "" && req.TakeOver != pkg {
			return res, fmt.Errorf("%s %s is the package %s, not the installed %s", name, p.version, pkg, req.TakeOver)
		}
		preexisting = preexisting || !had && s.installedPackage(ctx, pkg) != ""
		args := []string{"apt-get", "install", "-y"}
		if preexisting {
			// The person's own packages may count on the version that is
			// there, and -y alone would let apt remove them.
			args = append(args, "--no-remove")
		}
		if have := s.newerInstalled(ctx, pkg, p.version); have != "" {
			// apt moved the package past the catalog, through a repository of
			// its own: an update has nothing to do. The record takes the
			// catalog version, or every update would download it again.
			if had && req.Version == "" && !req.Force && !s.catalogReplaces(name, prev.Version, have) {
				return s.catchUp(st, prev, have, res)
			}
			// Otherwise the older version is what was asked for, by the person
			// or by a catalog that went back to it.
			if had || req.Version != "" {
				args = append(args, "--allow-downgrades")
			}
		}
		install = sudoCmd(append(args, file.Path)...)
	default:
		install = sudoCmd("installer", "-pkg", file.Path, "-target", "/")
	}

	// Asked again: the password cached before the download may have expired.
	if ctx.Err() == nil && !s.canSudo(ctx) && ctx.Err() == nil {
		return res, &adminError{name}
	}
	// Last point where giving up leaves the system as it was. Past it the
	// command runs to the end: killing sudo midway leaves dpkg half-configured
	// and the deferred cleanup would delete the file being installed.
	if err := ctx.Err(); err != nil {
		return res, err
	}
	s.step(name, "Installing", p.version+" with sudo")
	if _, err := s.Runner.Run(context.WithoutCancel(ctx), install); err != nil {
		return res, fmt.Errorf("%s %s: %s: %w", name, p.version, strings.Join(install.Args[1:3], " "), err)
	}

	previous := prev.Previous
	if had && prev.Version != p.version {
		previous = prev.Version
	}
	st.Records[name] = store.Record{
		Name: name, Version: p.version, Previous: previous, Scope: "system",
		Source: p.ver.Source, Pinned: req.Pin, Package: pkg, Format: p.art.Format,
		Companion:   isCompanion(prev, had, req),
		Preexisting: preexisting,
	}
	delete(st.Released, name)
	if err := s.Layout.SaveState(st); err != nil {
		return res, fmt.Errorf("%s %s IS installed on the system but was not recorded (save state: %w); "+
			"run the install again to record it", name, p.version, err)
	}
	res.Changed = true
	res.Reason = pinNote(prev, had, req)
	return res, nil
}

// isVersion reports whether have, as dpkg prints it, is the catalog version v.
func isVersion(have, v string) bool {
	if _, rest, ok := strings.Cut(have, ":"); ok && !strings.Contains(v, ":") {
		have = rest // the Debian epoch
	}
	return have == v || strings.HasPrefix(have, v+"-")
}

// RevokedVersion returns the revoked version of name that the installed have
// is, or "". Only the very version have names can clear it: a listed 16.16
// says nothing about its revision 16.16-1. Some tools print 2.9 for 2.9.0 or
// the other way round, so the zeros at the end do not count. A package
// revision does count: the next one may be the fix.
func (s *Service) RevokedVersion(name, have string) string {
	if have == "" {
		return ""
	}
	versions := s.Catalog[name].Versions
	for _, v := range []string{have, have[strings.Index(have, ":")+1:]} {
		if ver, ok := versions[v]; ok {
			if ver.Revoked {
				return v
			}
			return ""
		}
	}
	found := ""
	for v, ver := range versions {
		if ver.Revoked && (isVersion(have, v) || isVersion(trimZeros(have), trimZeros(v))) && len(v) > len(found) {
			found = v
		}
	}
	return found
}

func trimZeros(v string) string {
	for strings.HasSuffix(v, ".0") {
		v = strings.TrimSuffix(v, ".0")
	}
	return v
}

// Live is rec at the version it stands for now, and have is the one read from
// the machine, "" when it was not. apt may move a package, or an updater the
// loose files, after the record was made. A package only gets the revoked
// version it is at: the record alone would pass for up to date, and a revoked
// version must not go unnoticed, pinned or not.
func (s *Service) Live(ctx context.Context, rec store.Record) (live store.Record, have string) {
	switch {
	case s.Runner == nil:
	case isLoose(rec):
		if have = s.looseVersion(ctx, rec); have != "" {
			rec.Version = s.recordedAs(rec.Name, have)
		}
	case rec.Scope == "system" && rec.Format == "deb":
		have = s.PackageVersion(ctx, rec.Package)
		if v := s.RevokedVersion(rec.Name, have); v != "" {
			rec.Version = v
		}
	}
	return rec, have
}

// alreadyThere returns the installed version of the package of rec when apt
// took it to version or past it, through a repository of its own, so that an
// update has nothing to download. It is "" when there is something to do.
func (s *Service) alreadyThere(ctx context.Context, req Request, rec store.Record, version string) string {
	if s.Runner == nil || rec.Format != "deb" || req.Version != "" || req.Force {
		return ""
	}
	have := s.installedPackage(ctx, rec.Package)
	if have == "" || s.catalogReplaces(req.Name, rec.Version, have) {
		return ""
	}
	if isVersion(have, version) {
		return have
	}
	return s.newerInstalled(ctx, rec.Package, version)
}

// catchUp records the catalog version for a package that is there already.
func (s *Service) catchUp(st store.State, prev store.Record, have string, res Result) (Result, error) {
	prev.Version = res.Version
	st.Records[prev.Name] = prev
	if err := s.Layout.SaveState(st); err != nil {
		return res, fmt.Errorf("save state: %w", err)
	}
	res.Reason = "the system has " + oneLine(have)
	return res, nil
}

// PackageVersion is the installed version of the Debian package pkg, or "".
func (s *Service) PackageVersion(ctx context.Context, pkg string) string {
	if pkg == "" || !s.onLinux() {
		return ""
	}
	return oneLine(s.installedPackage(ctx, pkg))
}

// newerInstalled returns the installed version of pkg when dpkg orders it
// after version, and "" when it is absent, not newer or unknown.
func (s *Service) newerInstalled(ctx context.Context, pkg, version string) string {
	have := s.installedPackage(ctx, pkg)
	if have == "" {
		return ""
	}
	if _, err := s.Runner.Run(ctx, verify.Cmd{Name: "dpkg", Args: []string{"--compare-versions", have, "gt", version}}); err != nil {
		return ""
	}
	return have
}

// installedPackage returns the version of pkg on the system, "" when absent.
func (s *Service) installedPackage(ctx context.Context, pkg string) string {
	out, err := s.Runner.Run(ctx, verify.Cmd{Name: "dpkg-query", Args: []string{"-W", "-f=${db:Status-Status} ${Version}", pkg}})
	if err != nil {
		return ""
	}
	// A removed package keeps its version, with the status config-files.
	have, _ := strings.CutPrefix(strings.TrimSpace(out), "installed ")
	if have == strings.TrimSpace(out) {
		return ""
	}
	return have
}

// catalogReplaces reports whether the installed version is one the catalog
// means to replace even by an older one: the version this plugin recorded, or
// a revoked one. A Debian revision ("-1") is not part of the catalog name.
func (s *Service) catalogReplaces(name, recorded, have string) bool {
	return isVersion(have, recorded) || s.RevokedVersion(name, have) != ""
}

// removeSystem undoes a scope system install. A .pkg leaves no uninstaller,
// so it is never guessed at.
func (s *Service) removeSystem(ctx context.Context, name string, rec store.Record) error {
	switch rec.Format {
	case "pkg":
		return fmt.Errorf("%s was installed from a .pkg and must be removed manually", name)
	case "deb":
	default:
		return fmt.Errorf("%s: cannot tell how this system install was made (format %q); remove it manually", name, rec.Format)
	}
	// The name goes into a command line run as root.
	if !aptPackageRe.MatchString(rec.Package) {
		return fmt.Errorf("%s: invalid recorded package name %q", name, rec.Package)
	}
	if !s.canSudo(ctx) {
		return &adminError{name}
	}
	if s.Runner == nil {
		return errors.New("no command runner to remove the package")
	}
	// dpkg -r, not apt-get remove -y: apt would also remove, as root and
	// without asking, every package that depends on this one. dpkg refuses
	// instead, so only the package the person named can go.
	s.step(name, "Removing", rec.Version+" with sudo")
	if _, err := s.Runner.Run(context.WithoutCancel(ctx), sudoCmd("dpkg", "-r", rec.Package)); err != nil {
		return fmt.Errorf("%s: dpkg -r %s: %w (dpkg refuses while another package depends on it)", name, rec.Package, err)
	}
	return nil
}
