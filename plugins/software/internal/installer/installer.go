// Package installer turns a catalog entry into an installed, linked version.
// It downloads, verifies and unpacks into a staging folder before anything
// visible changes, so a failure leaves the previous install as it was.
package installer

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"software/internal/catalog"
	"software/internal/extract"
	"software/internal/fetch"
	"software/internal/store"
	"software/internal/verify"
)

// Service installs software from Catalog into Layout. HTTP is nil in
// production (fetch.NewClient is used); Runner is verify.ExecRunner{}, passed
// unwrapped so verify keeps its stderr fallback. Log may be nil.
type Service struct {
	Catalog  map[string]catalog.Software
	Layout   store.Layout
	HTTP     *http.Client
	Runner   verify.Runner
	Platform catalog.Platform
	// OS and OSVersion are the system release, as in catalog.Host.
	OS, OSVersion string
	// CanSudo makes sure "sudo -n" can run, asking for the password if it has to.
	CanSudo func(context.Context) bool
	// LookPath finds a command in the PATH; nil means exec.LookPath.
	LookPath func(string) (string, error)
	Log      func(level, msg string, attrs ...string)
	// Progress shows the current step of a software in place of a log line for
	// each. done and total are bytes: both 0 for a step without a size, and
	// total negative for a download of unknown size. Nil keeps the log lines.
	// Downloads made together call it from several goroutines, and with an empty
	// step when one ends.
	Progress func(name, step string, done, total int64)
	// Together announces that n downloads go on at once, and 0 that they ended.
	Together func(n int)

	prefetched map[string]prefetched
}

// Request asks for one software. An empty Version means the one
// recommended for this machine;
// Pin is recorded as is, Force reinstalls the same version. Companion says it
// goes in along with another software; it counts on the first install only.
// TakeOver is the system package already on the machine that the install must
// replace: a download with another one is refused.
type Request struct {
	Name, Version string
	Pin, Force    bool
	Companion     bool
	TakeOver      string
}

// Result says which version Install settled on and whether it changed disk.
// From is the version Update started from; Skipped marks a software Update
// left alone, and Reason is a short note for the person (why it was skipped,
// or a pin that changed). Adopted means nothing was installed, but the package
// that was already there is now recorded.
type Result struct {
	Name, Version string
	Changed       bool
	From          string
	Skipped       bool
	Adopted       bool
	Reason        string
}

// plan is everything Install decides from the catalog alone, before it takes
// the lock or touches the disk.
type plan struct {
	version string
	ver     catalog.Version
	art     catalog.Artifact
	bins    []store.BinLink
	// verifyRel is the bin the verify command runs, "" for the other types.
	verifyRel string
	// app is the .app name (no suffix) of a dmg, "" for the other formats.
	app string
	// init is the script, relative to the version folder, that the
	// shell loads the software from; "" for one with executables.
	init string
	// system marks scope system: a deb or pkg installed with sudo.
	system bool
	// versionsDir is the folder shared with the software's own installer, ""
	// when the versions go under Opt.
	versionsDir string
}

var sha256Re = regexp.MustCompile(`^[0-9a-f]{64}$`)

func (s *Service) log(level, msg string, attrs ...string) {
	if s.Log != nil {
		s.Log(level, msg, attrs...)
	}
}

// strong is bold in the style mbkit log reads from a message.
func strong(text string) string { return "**" + text + "**" }

// step says what starts now. The log file has it either way.
func (s *Service) step(name, verb, rest string, attrs ...string) {
	level := "info"
	if s.Progress != nil {
		s.Progress(name, strings.ToLower(verb), 0, 0)
		level = "debug"
	}
	s.log(level, verb+" "+strong(name)+" "+rest, attrs...)
}

// download returns the file of p in dir, the one made ahead when there is one.
func (s *Service) download(ctx context.Context, dir, name string, p plan) (fetch.File, error) {
	file, ok, err := s.takePrefetched(dir, name, p)
	if !ok {
		s.sayDownload(name, p)
		file, err = s.fetch(ctx, dir, name, p)
	}
	if err != nil || p.art.Inner == "" {
		return file, err
	}
	file.Path, err = extract.ZipMember(file.Path, p.art.Inner, filepath.Join(dir, "inner"))
	return file, err
}

func (s *Service) sayDownload(name string, p plan) {
	s.step(name, "Downloading", p.version)
	// The long URL stays off the screen, unless --verbose.
	s.log("debug", "Download source", "url", p.art.URL)
}

func (s *Service) fetch(ctx context.Context, dir, name string, p plan) (fetch.File, error) {
	client := s.HTTP
	if client == nil {
		client = fetch.NewClient()
	}
	var progress func(done, total int64)
	if s.Progress != nil {
		progress = func(done, total int64) { s.Progress(name, "downloading", done, total) }
	}
	return fetch.Fetch(ctx, client, dir, p.art.URL, p.art.SHA256, progress)
}

// userInstall is what an install in the home starts from. current says that
// there is nothing to install, and reason why when it is not plain.
type userInstall struct {
	prev                store.Record
	had, owned, current bool
	reason              string
	dir, optName        string
}

// checkUser finds what would stop an install in the home, or make it needless,
// before anything is downloaded.
func (s *Service) checkUser(ctx context.Context, req Request, p plan, st store.State) (u userInstall, err error) {
	name := req.Name
	u.prev, u.had = st.Records[name]
	if u.had && u.prev.Scope == "system" {
		return u, systemRecordError(name)
	}
	if u.had {
		if err := sourceSwitchError(name, u.prev, p.ver.Source); err != nil {
			return u, err
		}
	}
	if u.dir, err = s.Layout.VersionDir(name, p.version); err != nil {
		return u, err
	}
	// Whatever is under Opt is this plugin's only after an install of its own.
	u.owned = u.had && !isLoose(u.prev)
	if u.had && !u.owned {
		var have string
		u.prev, have = s.Live(ctx, u.prev)
		if have != "" && u.prev.Version == p.version && !req.Force && !req.Pin {
			if catalog.CompareInstalled(have, p.version) > 0 {
				u.reason = "the system has " + have
			}
			u.current = true
			return u, nil
		}
	}
	if p.versionsDir != "" {
		return u, s.checkShared(ctx, req, p, &u)
	}
	if u.owned && u.prev.Version == p.version && !req.Force && s.intact(u.dir, p, u.prev) {
		u.current = true
		return u, nil
	}

	u.optName = filepath.Join(s.Layout.Opt, name)
	if err := plainDirOrAbsent(u.optName); err != nil {
		return u, err
	}
	if !u.owned {
		if err := unclaimedOptDir(u.optName); err != nil {
			return u, err
		}
	}
	if err := s.checkLinks(name, p.bins, u.owned, s.OriginalFiles(u.prev)); err != nil {
		return u, err
	}
	return u, s.checkApp(p, u.prev, u.owned)
}

// checkShared is the rest of checkUser for a software in a shared folder. Its
// own updater may have moved it, whoever installed it.
func (s *Service) checkShared(ctx context.Context, req Request, p plan, u *userInstall) error {
	if u.had && !req.Force {
		live, have := s.Live(ctx, u.prev)
		switch {
		case have == p.version:
			u.prev.Version, u.prev.VersionsDir, u.current = have, p.versionsDir, true
			return nil
		case have != "" && live.Version == p.version && !req.Pin:
			u.reason, u.current = "the system has "+have, true
			return nil
		}
	}
	u.dir = filepath.Join(p.versionsDir, p.version)
	u.optName = filepath.Join(filepath.Dir(p.versionsDir), workName)
	for _, d := range []string{p.versionsDir, u.optName} {
		if err := plainDirOrAbsent(d); err != nil {
			return err
		}
	}
	if fi, err := os.Lstat(u.dir); err == nil && !fi.Mode().IsRegular() {
		return fmt.Errorf("%s is not a plain file; move it away first", u.dir)
	}
	for _, b := range p.bins {
		if _, ok := store.LinkInto(filepath.Join(s.Layout.Bin, b.Name), p.versionsDir); ok {
			return nil
		}
	}
	return s.checkLinks(req.Name, p.bins, u.owned, s.OriginalFiles(u.prev))
}

// Install installs req.Name at the requested version and links its
// executables. A repeated install of an intact version is a no-op.
func (s *Service) Install(ctx context.Context, req Request) (Result, error) {
	name := req.Name
	p, err := s.plan(req)
	if err != nil {
		return Result{}, err
	}
	res := Result{Name: name, Version: p.version}
	if p.system {
		return s.installSystem(ctx, req, p)
	}
	if p.ver.Source == "brew" {
		return s.installBrew(ctx, req, p)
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
	u, err := s.checkUser(ctx, req, p, st)
	switch {
	case err != nil:
		return res, err
	case u.current && u.reason == "":
		return s.keepVersion(st, u.prev, req, res)
	case u.current:
		res.Reason = u.reason
		return res, nil
	}
	prev, had, owned, dir, optName := u.prev, u.had, u.owned, u.dir, u.optName

	if p.versionsDir != "" {
		defer tidyShared(p.versionsDir)
	}
	staging, err := s.stage(ctx, name, p, optName)
	// After the rename below the path is gone, so this only cleans up failures.
	defer os.RemoveAll(staging)
	if err != nil {
		return res, err
	}
	if p.versionsDir != "" {
		// The version is the file itself, not a folder with it.
		staging = filepath.Join(staging, p.bins[0].Name)
		if err := os.MkdirAll(p.versionsDir, 0o755); err != nil {
			return res, err
		}
	}
	// Last point where giving up leaves nothing changed.
	if err := ctx.Err(); err != nil {
		return res, err
	}
	desk, err := s.stageDesktops(name, dir, staging, p, prev.Desktop)
	if err != nil {
		return res, err
	}
	app, err := s.placeApp(p, optName, staging, prev, owned)
	if err != nil {
		desk.undo()
		return res, err
	}
	if err := desk.apply(); err != nil {
		desk.undo()
		app.undo()
		return res, err
	}
	ini, err := s.placeInit(name, p, dir)
	if err != nil {
		desk.undo()
		app.undo()
		return res, err
	}
	swap, err := s.swapIn(name, p, optName, staging, dir, s.OriginalFiles(prev))
	if err != nil {
		desk.undo()
		app.undo()
		ini.undo()
		return res, err
	}
	desktop := desk.paths()

	links := make([]string, 0, len(p.bins))
	for _, b := range p.bins {
		links = append(links, filepath.Join(s.Layout.Bin, b.Name))
	}
	previous := prev.Previous
	if owned && prev.Version != p.version {
		previous = prev.Version
	}
	if owned && prev.VersionsDir != p.versionsDir {
		previous = "" // it is not in the folder of this version
	}
	st.Records[name] = store.Record{
		Name: name, Version: p.version, Previous: previous, Scope: "user",
		Source: p.ver.Source, Pinned: req.Pin, Links: links,
		Desktop: desktop, App: app.path(), Init: ini.path,
		Companion: isCompanion(prev, had, req), VersionsDir: p.versionsDir,
	}
	// Saved while everything can still be taken back: files on disk without a
	// record could be neither installed over nor removed.
	if err := s.Layout.SaveState(st); err != nil {
		swap.undo()
		desk.undo()
		app.undo()
		ini.undo()
		return res, fmt.Errorf("save state: %w", err)
	}
	swap.commit()
	desk.commit()
	app.commit()
	if prev.Init != "" && ini.path == "" {
		if err := s.dropInit(name); err != nil {
			s.log("warn", "Could not remove the old shell script", "software", name, "error", err.Error())
		}
	}
	s.removeStaleLinks(name, prev.Links, links)
	s.removeStaleDesktops(name, prev.Desktop, desktop)
	if err := s.dropOld(name, p, prev, previous, owned); err != nil {
		// The install itself succeeded; old folders only cost disk space.
		s.log("warn", "Could not remove old versions", "software", name, "error", err.Error())
	}
	res.Changed = true
	res.Reason = pinNote(prev, had, req)
	if !had && ini.path != "" {
		s.log("info", "To load "+name+" in new shells, add this line to ~/.zshrc or ~/.bashrc once: "+s.InitLine())
	}
	return res, nil
}

// dropOld deletes the versions before previous. In a shared folder that is only
// the one this plugin recorded: the others belong to the software's updater.
func (s *Service) dropOld(name string, p plan, prev store.Record, previous string, owned bool) error {
	switch {
	case p.versionsDir == "":
		return s.Layout.Prune(name, p.version, previous)
	case !owned:
		return nil
	case prev.VersionsDir == "":
		return s.Layout.RemoveAll(name) // from before it had a versions_dir
	case !catalog.VersionFile(prev.Previous) || prev.Previous == previous || prev.Previous == p.version:
		return nil
	}
	return removeGone(filepath.Join(p.versionsDir, prev.Previous))
}

func (s *Service) plan(req Request) (plan, error) {
	if !catalog.ValidName(req.Name) {
		return plan{}, fmt.Errorf("invalid software name %q", req.Name)
	}
	if req.Version != "" && !catalog.ValidVersion(req.Version) {
		return plan{}, fmt.Errorf("%s: invalid version %q", req.Name, req.Version)
	}
	sw, ok := s.Catalog[req.Name]
	if !ok {
		return plan{}, fmt.Errorf("%s is not in the catalog", req.Name)
	}
	host := s.CurrentHost()
	ask := req.Version
	if ask == "" {
		ask, _ = sw.RecommendedFor(host)
	}
	ver, version, err := sw.Resolve(ask)
	if err != nil {
		return plan{}, err
	}
	if ver.Revoked {
		return plan{}, fmt.Errorf("%s %s is revoked and cannot be installed", req.Name, version)
	}
	if why := ver.Unsupported(host); why != "" {
		return plan{}, fmt.Errorf("%s %s %s", req.Name, version, why)
	}
	if sw.ScopeFor(version, host.Platform) == "system" || s.isSystemPackage(req, ver) {
		return s.planSystem(req.Name, version, ver)
	}
	switch ver.Source {
	case "apt":
		return planApt(req.Name, version, ver)
	case "brew":
		return planBrew(req.Name, version, ver)
	case "uv":
		return planUV(req.Name, version, ver)
	}
	if ver.Source != "github" && ver.Source != "url" {
		return plan{}, fmt.Errorf("%s: source %s is not supported yet", req.Name, ver.Source)
	}
	plat := s.Platform
	if plat == "" {
		plat = catalog.Current()
	}
	art, ok := ver.ArtifactFor(plat)
	if !ok {
		return plan{}, fmt.Errorf("%s %s has no download for %s", req.Name, version, plat)
	}
	switch art.Format {
	case "binary", "tar.gz", "zip", "deb", "dmg":
	default:
		return plan{}, fmt.Errorf("%s: format %s is not supported yet", req.Name, art.Format)
	}
	pl, err := finishPlan(req.Name, version, ver, art)
	if pl.versionsDir = s.versionsDir(req.Name); err == nil && pl.versionsDir != "" && (art.Format != "binary" || !catalog.VersionFile(version)) {
		return plan{}, fmt.Errorf("%s %s cannot go into %s", req.Name, version, pl.versionsDir)
	}
	if err != nil || !sw.Shell() {
		return pl, err
	}
	if art.Init == "" || !fs.ValidPath(art.Init) || strings.ContainsAny(art.Init, "\\\x00") {
		return plan{}, fmt.Errorf("%s %s: invalid init path %q", req.Name, version, art.Init)
	}
	pl.init = art.Init
	return pl, nil
}

// isSystemPackage reports whether req is about a package that is already on
// the system, which stays there even when the catalog installs the same .deb
// under the home.
func (s *Service) isSystemPackage(req Request, ver catalog.Version) bool {
	if art, _ := ver.ArtifactFor(s.CurrentPlatform()); art.Format != "deb" {
		return false
	}
	if req.TakeOver != "" {
		return true
	}
	st, err := s.Layout.LoadState()
	if err != nil {
		return false // the install reads it again and reports the error
	}
	rec := st.Records[req.Name]
	return rec.Scope == "system" && rec.Format == "deb"
}

// finishPlan checks the hash and verify rules and derives the links from art.
// apt builds its art from the version, so both paths share these checks.
func finishPlan(name, version string, ver catalog.Version, art catalog.Artifact) (plan, error) {
	// Fetch skips the check for a hash that trims to "", so a blank value must
	// count as missing here, and anything else must be a real sha256.
	art.SHA256 = strings.ToLower(strings.TrimSpace(art.SHA256))
	if art.SHA256 != "" && !sha256Re.MatchString(art.SHA256) {
		return plan{}, fmt.Errorf("%s %s: sha256 %q is not 64 hex characters", name, version, art.SHA256)
	}
	// A github or url download has nothing but this hash to vouch for it:
	// verify reads what the file says about itself, and a command verify runs
	// it first. apt reaches here with its own signed index behind it. The
	// catalog validator forbids a missing hash too, but an unchecked catalog
	// must never lead to running bytes nobody vouched for.
	// uv has no download of its own to hash: it resolves the package on PyPI,
	// which the catalog trusts for this source as it trusts apt and brew.
	if art.SHA256 == "" && ver.Source != "uv" && (ver.Source != "apt" || ver.Verify == nil) {
		return plan{}, fmt.Errorf("%s %s has no sha256; refusing a download nobody vouched for (verify is only an extra check)", name, version)
	}
	bins, err := binLinks(art)
	if err != nil {
		return plan{}, fmt.Errorf("%s %s: %w", name, version, err)
	}
	ver.Verify = ver.VerifyFor(art)
	verifyRel, err := verifyTarget(ver.Verify, bins, art)
	if err != nil {
		return plan{}, fmt.Errorf("%s %s: %w", name, version, err)
	}
	app := ""
	if hasApp(art) {
		if err := extract.PlainAppName(art.App); err != nil {
			return plan{}, fmt.Errorf("%s %s: %w", name, version, err)
		}
		app = art.App
	}
	return plan{version: version, ver: ver, art: art, bins: bins, verifyRel: verifyRel, app: app}, nil
}

// binLinks names each link after the base name of its catalog path. A loose
// binary is saved under that same name at the top of the version folder.
func binLinks(a catalog.Artifact) ([]store.BinLink, error) {
	if hasApp(a) && len(a.Bin) != 0 {
		return nil, fmt.Errorf("format %s with app takes no bin entries", a.Format)
	}
	if a.Format == "binary" && len(a.Bin) != 1 {
		return nil, fmt.Errorf("format binary needs exactly one bin, got %d", len(a.Bin))
	}
	seen := map[string]bool{}
	out := make([]store.BinLink, 0, len(a.Bin))
	for _, rel := range a.Bin {
		if rel == "" || rel == "." || !fs.ValidPath(rel) || strings.ContainsAny(rel, "\\\x00") {
			return nil, fmt.Errorf("invalid bin path %q", rel)
		}
		name := path.Base(rel)
		if seen[name] {
			return nil, fmt.Errorf("duplicate bin name %q", name)
		}
		seen[name] = true
		if a.Format == "binary" {
			rel = name
		}
		out = append(out, store.BinLink{Name: name, Rel: rel})
	}
	return out, nil
}

// hasApp reports whether the download carries a macOS .app that goes to the
// Applications folder: always for a dmg, and for a zip that names one.
func hasApp(a catalog.Artifact) bool {
	return a.Format == "dmg" || (a.Format == "zip" && a.App != "")
}

// verifyTarget checks the verify type fits the format and, for "command",
// finds the linked executable it runs. dpkg inspects the downloaded .deb and
// plist the staged .app; brew has no download to inspect.
func verifyTarget(v *catalog.Verify, bins []store.BinLink, art catalog.Artifact) (string, error) {
	if v == nil {
		return "", nil
	}
	switch {
	case v.Type == "dpkg" && art.Format == "deb", v.Type == "plist" && hasApp(art):
		return "", nil
	case v.Type != "command" || hasApp(art):
		return "", fmt.Errorf("verify %s is not supported for this download", v.Type)
	}
	for _, b := range bins {
		if v.Bin == b.Name || v.Bin == b.Rel {
			return b.Rel, nil
		}
	}
	return "", fmt.Errorf("verify bin %q is not one of the artifact's bin entries", v.Bin)
}

// intact reports whether the version folder and every link are still where
// this install would put them: the state file alone can lie after a manual
// delete.
func (s *Service) intact(dir string, p plan, rec store.Record) bool {
	if fi, err := os.Lstat(dir); err != nil || !fi.IsDir() {
		return false
	}
	if !intactExtras(p, rec) {
		return false
	}
	if p.init != "" {
		for _, f := range []string{filepath.Join(dir, filepath.FromSlash(p.init)), s.InitScript()} {
			if fi, err := os.Stat(f); err != nil || !fi.Mode().IsRegular() {
				return false
			}
		}
	}
	for _, b := range p.bins {
		want := filepath.Join(dir, filepath.FromSlash(b.Rel))
		got, err := os.Readlink(filepath.Join(s.Layout.Bin, b.Name))
		if err != nil || got != want {
			return false
		}
		if _, err := os.Stat(want); err != nil {
			return false
		}
	}
	return true
}

// plainDirOrAbsent refuses Opt/<name> when it is a symlink or a file: every
// later write and delete under it would otherwise land somewhere else.
func plainDirOrAbsent(p string) error {
	fi, err := os.Lstat(p)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !fi.IsDir() {
		return fmt.Errorf("%s is not a plain directory; move it away first", p)
	}
	return nil
}

// unclaimedOptDir refuses, when there is no record, an Opt/<name> that holds
// anything but this plugin's own leftovers: people install tools by hand
// under ~/.local/opt/<tool>, and the Prune after the install would delete
// every entry in it. An empty folder from a failed first install passes.
func unclaimedOptDir(optName string) error {
	entries, err := os.ReadDir(optName)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, e := range entries {
		n := e.Name()
		if !strings.HasPrefix(n, ".staging-") && !strings.HasPrefix(n, ".replaced-") {
			return fmt.Errorf("%s exists and was not installed by this plugin; move it away first", optName)
		}
	}
	return nil
}

// ownerOf returns the software folder under Opt that the symlink at dest
// points into ("" when it points elsewhere) and the raw link target ("" when
// dest is not a symlink).
func (s *Service) ownerOf(dest string) (owner, target string, err error) {
	fi, err := os.Lstat(dest)
	if err != nil {
		return "", "", err
	}
	if fi.Mode()&fs.ModeSymlink == 0 {
		return "", "", nil
	}
	if target, err = os.Readlink(dest); err != nil {
		return "", "", err
	}
	abs := target
	if !filepath.IsAbs(abs) {
		abs = filepath.Join(filepath.Dir(dest), abs)
	}
	rel, err := filepath.Rel(filepath.Clean(s.Layout.Opt), filepath.Clean(abs))
	if err != nil {
		return "", target, nil
	}
	first, _, _ := strings.Cut(filepath.ToSlash(rel), "/")
	if first == "." || first == ".." || !catalog.ValidName(first) {
		return "", target, nil
	}
	return first, target, nil
}

// checkLinks refuses, before any download, a link name that is taken. The
// store counts any link into Opt as its own, which would let one software
// take over another's command, so a link into Opt/<other> is refused here.
// A link into Opt/<name> is ours only when name has a record (had): without
// one, the person made it, for a tool they put there by hand. originals are the
// recorded files that the links may replace.
func (s *Service) checkLinks(name string, bins []store.BinLink, had bool, originals []string) error {
	for _, b := range bins {
		dest := filepath.Join(s.Layout.Bin, b.Name)
		if slices.Contains(originals, dest) {
			continue
		}
		owner, target, err := s.ownerOf(dest)
		switch {
		case errors.Is(err, fs.ErrNotExist):
		case err != nil:
			return err
		case owner == name && had:
		case owner == name:
			return fmt.Errorf("%w (it links to %s)", &store.ForeignFileError{Path: dest}, target)
		case owner != "":
			return fmt.Errorf("%s belongs to software %s; remove it first (mb software remove %s)", dest, owner, owner)
		case target != "":
			return fmt.Errorf("%w (it links to %s)", &store.ForeignFileError{Path: dest}, target)
		default:
			return &store.ForeignFileError{Path: dest}
		}
	}
	return nil
}

// stage downloads the artifact into a fresh /tmp folder, unpacks it into
// Opt/<name>/.staging-* and verifies it there. It returns the staging path,
// which the caller removes on failure, even when err is not nil.
func (s *Service) stage(ctx context.Context, name string, p plan, optName string) (string, error) {
	if p.ver.Source == "uv" {
		return s.stageUV(ctx, name, p, optName)
	}
	wd, err := fetch.NewWorkdir()
	if err != nil {
		return "", err
	}
	defer wd.Close()
	var file fetch.File
	if p.ver.Source == "apt" {
		s.step(name, "Downloading", p.version, "package", p.ver.Package)
		file, err = s.aptDownload(ctx, wd.Path(), p)
	} else {
		file, err = s.download(ctx, wd.Path(), name, p)
	}
	if err != nil {
		return "", fmt.Errorf("%s %s: %w", name, p.version, err)
	}
	if s.Progress != nil {
		s.Progress(name, "installing", 0, 0)
	}

	staging, err := newStaging(optName)
	if err != nil {
		return staging, err
	}
	binName := ""
	if p.art.Format == "binary" {
		binName = p.bins[0].Name
	}
	if err := s.unpack(ctx, p, file.Path, staging, binName); err != nil {
		return staging, fmt.Errorf("%s %s: unpack: %w", name, p.version, err)
	}
	return staging, s.checkStaging(ctx, name, p, staging, file.Path)
}

// newStaging creates Opt/<name>/.staging-*, where a version is built before
// it is renamed into place. The path is returned even on error, for cleanup.
func newStaging(optName string) (string, error) {
	if err := os.MkdirAll(optName, 0o755); err != nil {
		return "", err
	}
	staging, err := os.MkdirTemp(optName, ".staging-")
	if err != nil {
		return "", err
	}
	// MkdirTemp creates 0700; the version folder must be readable like any
	// other installed program.
	return staging, os.Chmod(staging, 0o755)
}

// checkStaging checks what was built in staging: the bins, the app, the init
// script and the version. deb is the downloaded file, "" when there is none.
func (s *Service) checkStaging(ctx context.Context, name string, p plan, staging, deb string) error {
	if err := checkStaged(staging, p.bins); err != nil {
		return fmt.Errorf("%s %s: %w", name, p.version, err)
	}
	if p.app != "" {
		// A zip names its app in the catalog; a wrong name must fail here, not
		// after the old app was moved aside.
		if fi, err := os.Lstat(filepath.Join(staging, p.app+".app")); err != nil || !fi.IsDir() {
			return fmt.Errorf("%s %s: the download has no %s.app", name, p.version, p.app)
		}
	}
	if p.init != "" {
		// Lstat, not Stat: the shell sources these paths, so each must be the
		// package's own file, never a link out of the version folder.
		files := []string{p.init}
		for _, l := range p.art.EnvLinks {
			files = append(files, l...)
		}
		for _, f := range files {
			if fi, err := os.Lstat(filepath.Join(staging, filepath.FromSlash(f))); err != nil || !fi.Mode().IsRegular() {
				return fmt.Errorf("%s %s: the download has no file %s", name, p.version, f)
			}
		}
	}
	if p.ver.Verify != nil {
		if s.Runner == nil {
			return errors.New("no command runner to verify the version")
		}
		t := verify.Target{Deb: deb}
		if p.verifyRel != "" {
			t.Bin = filepath.Join(staging, filepath.FromSlash(p.verifyRel))
		}
		if p.app != "" {
			// Checked before the app is placed, so a mismatch changes nothing.
			t.App = filepath.Join(staging, p.app+".app")
		}
		if err := verify.Check(ctx, s.Runner, *p.ver.Verify, t, p.ver.Formula, p.ver.Package, p.version); err != nil {
			return fmt.Errorf("%s %s: %w", name, p.version, err)
		}
		s.log("debug", "Verified "+name+" "+p.version)
	}
	return nil
}

// unpack fills staging from the downloaded file. deb and dmg need external
// tools, so they go through the Runner.
func (s *Service) unpack(ctx context.Context, p plan, file, staging, binName string) error {
	switch p.art.Format {
	case "deb", "dmg":
		if s.Runner == nil {
			return errors.New("no command runner to unpack the download")
		}
		if p.art.Format == "deb" {
			return extract.Deb(ctx, s.Runner, file, staging)
		}
		return extract.Dmg(ctx, s.Runner, file, staging, p.app)
	}
	return extract.Unpack(p.art.Format, file, staging, binName)
}

// checkStaged makes sure every bin landed as an executable regular file that
// resolves inside staging, so no link is ever created to nothing or to a path
// an archive symlink leads out of the version folder.
func checkStaged(staging string, bins []store.BinLink) error {
	root, err := filepath.EvalSymlinks(staging)
	if err != nil {
		return err
	}
	for _, b := range bins {
		real, err := filepath.EvalSymlinks(filepath.Join(staging, filepath.FromSlash(b.Rel)))
		if err != nil {
			return fmt.Errorf("bin %s is not in the download", b.Rel)
		}
		if rel, err := filepath.Rel(root, real); err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return fmt.Errorf("bin %s points outside the download", b.Rel)
		}
		fi, err := os.Stat(real)
		if err != nil || !fi.Mode().IsRegular() {
			return fmt.Errorf("bin %s is not a regular file", b.Rel)
		}
		if fi.Mode().Perm()&0o111 == 0 {
			return fmt.Errorf("bin %s is not executable", b.Rel)
		}
	}
	return nil
}

// versionSwap is a version put in place plus what is needed to take it back.
type versionSwap struct {
	dir, aside string
	links      []linkWas
}

// linkWas is a path in Bin and what it linked to before, "" when nothing. A
// plain file that was there is kept at aside until commit.
type linkWas struct{ path, target, aside string }

// swapIn renames staging to dir and activates the links. A folder already at
// dir (reinstall, or a leftover) is moved aside and kept until commit, so
// undo can restore it; a crash leaves it as Opt/<name>/.replaced-*, which the
// next Prune removes. originals are the plain files the links replace.
func (s *Service) swapIn(name string, p plan, optName, staging, dir string, originals []string) (*versionSwap, error) {
	v := &versionSwap{dir: dir}
	for _, b := range p.bins {
		l := linkWas{path: filepath.Join(s.Layout.Bin, b.Name)}
		// An error means no link there; Activate refuses anything else.
		l.target, _ = os.Readlink(l.path)
		if slices.Contains(originals, l.path) {
			// A second name for the file: the command never goes missing.
			l.aside = filepath.Join(s.Layout.Bin, "."+b.Name+".mb-replaced")
			_ = os.Remove(l.aside) // left by a crash
			if err := os.Link(l.path, l.aside); err != nil {
				v.commit()
				return nil, err
			}
		}
		v.links = append(v.links, l)
	}
	if _, err := os.Lstat(dir); err == nil {
		tmp, err := os.MkdirTemp(optName, ".replaced-")
		if err != nil {
			return nil, err
		}
		aside := filepath.Join(tmp, "v")
		if err := os.Rename(dir, aside); err != nil {
			_ = os.Remove(tmp)
			return nil, err
		}
		v.aside = aside
	}
	if err := os.Rename(staging, dir); err != nil {
		v.undo()
		return nil, err
	}
	activate := func() error { return s.Layout.Activate(name, p.version, p.bins, originals...) }
	if p.versionsDir != "" {
		activate = func() error { return s.Layout.ActivateFile(p.bins[0].Name, dir, originals...) }
	}
	if err := activate(); err != nil {
		v.undo()
		return nil, fmt.Errorf("%s %s: %w", name, p.version, err)
	}
	return v, nil
}

// undo points every link back and restores the previous folder.
func (v *versionSwap) undo() {
	for _, l := range v.links {
		if l.aside != "" {
			_ = os.Rename(l.aside, l.path)
			_ = os.Remove(l.aside) // Rename keeps both names of the same file
			continue
		}
		now, err := os.Readlink(l.path)
		if err != nil || now == l.target || now != v.dir && !strings.HasPrefix(now, v.dir+string(filepath.Separator)) {
			continue // not a link this swap changed
		}
		_ = os.Remove(l.path)
		if l.target != "" {
			_ = os.Symlink(l.target, l.path)
		}
	}
	_ = os.RemoveAll(v.dir)
	if v.aside != "" {
		_ = os.Rename(v.aside, v.dir)
		v.commit()
	}
}

// commit deletes what was kept of the replaced version.
func (v *versionSwap) commit() {
	for _, l := range v.links {
		if l.aside != "" {
			_ = os.Remove(l.aside)
		}
	}
	if v.aside != "" {
		_ = os.RemoveAll(filepath.Dir(v.aside))
	}
}

// removeStaleLinks deletes links the previous version had and this one does
// not; once Prune drops the previous folder they would dangle. Only our own
// links in Bin are touched.
func (s *Service) removeStaleLinks(name string, old, current []string) {
	keep := map[string]bool{}
	for _, l := range current {
		keep[l] = true
	}
	for _, l := range old {
		if keep[l] || filepath.Dir(l) != filepath.Clean(s.Layout.Bin) {
			continue
		}
		if owner, _, err := s.ownerOf(l); err == nil && owner == name {
			_ = os.Remove(l)
		}
	}
}
