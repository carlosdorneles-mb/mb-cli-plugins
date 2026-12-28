// Package catalog loads and validates the software catalog: one YAML file
// per software, each listing the versions that may be installed.
package catalog

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net/url"
	"path"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// Platform is "<GOOS>/<GOARCH>", for example "linux/amd64".
type Platform string

// Current returns the platform this binary runs on.
func Current() Platform {
	return Platform(runtime.GOOS + "/" + runtime.GOARCH)
}

// Artifact is one downloadable file for one platform. Bin holds the relative
// paths of the executables to link; App is the .app name for dmg installs;
// Init is the script the shell loads the software from, for a tool that is a
// shell function and has no executable to link.
type Artifact struct {
	URL    string `yaml:"url"`
	SHA256 string `yaml:"sha256"`
	Format string `yaml:"format"`
	// Inner is the path of the .deb inside the .zip that URL downloads, for a
	// release that only has it zipped. SHA256 is still that of the download.
	Inner string   `yaml:"inner"`
	Bin   []string `yaml:"bin"`
	App   string   `yaml:"app"`
	Init  string   `yaml:"init"`
	// EnvLinks names, per variable of Env, the package files to link into the
	// folder it holds, for a tool that looks for its own files there.
	EnvLinks map[string][]string `yaml:"env_links"`
	// Scope overrides the software's scope, for one that installs under the
	// home on one system and needs root on another.
	Scope string `yaml:"scope"`
	// Recommended makes this version the recommended one on this platform, in
	// place of the software's. At most one version per platform sets it.
	Recommended bool `yaml:"recommended"`
	// Verify replaces the version's, for a version that is a different kind of
	// download on each system.
	Verify *Verify `yaml:"verify"`
	Extras `yaml:",inline"`
}

// Verify describes the post-install check.
type Verify struct {
	Type    string   `yaml:"type"`
	Args    []string `yaml:"args"`
	Bin     string   `yaml:"bin"`
	Formula string   `yaml:"formula"`
	Package string   `yaml:"package"`
}

// Version is one installable version of a software.
type Version struct {
	Source  string `yaml:"source"`
	Revoked bool   `yaml:"revoked"`
	SHA256  string `yaml:"sha256"`
	Package string `yaml:"package"`
	Formula string `yaml:"formula"`
	// Bin lists the executables of an apt or uv package to link. Other
	// sources declare theirs per artifact, and brew links nothing.
	Bin []string `yaml:"bin"`
	// Env holds the variables set before the init script is loaded.
	Env map[string]string `yaml:"env"`
	// OS limits the version to some releases of a system: ubuntu: ">=24.04".
	OS        map[string]string     `yaml:"os"`
	Verify    *Verify               `yaml:"verify"`
	Artifacts map[Platform]Artifact `yaml:"artifacts"`
	Extras    `yaml:",inline"`
}

// Upstream is where the vendor publishes the versions of the .deb files, for
// make catalog-outdated. Other downloads say it by themselves.
type Upstream struct {
	// Apt is the Packages index of the vendor's repository, uncompressed.
	Apt     string `yaml:"apt"`
	Package string `yaml:"package"`
}

// Software is one catalog entry.
type Software struct {
	Name        string `yaml:"name"`
	Description string `yaml:"description"`
	Homepage    string `yaml:"homepage"`
	// VersionCommand prints the version of a copy installed outside mb, for a
	// software whose verify is not a command: [code, --version].
	VersionCommand []string `yaml:"version_command"`
	// Flatpak is the application ID, only to notice a copy installed by it.
	Flatpak string `yaml:"flatpak"`
	// VersionsDir is where the official installer of the software keeps each
	// version, as one executable file named after it, with the command in Bin
	// linking to one of them. mb then uses that same folder, so the copy of
	// either is the copy of both.
	VersionsDir string `yaml:"versions_dir"`
	// Upstream is only for whoever maintains the catalog: the plugin never
	// reads it.
	Upstream *Upstream `yaml:"upstream"`
	// Hidden keeps it out of the lists until it is installed; every command
	// still takes its name.
	Hidden bool `yaml:"hidden"`
	// UpdateOnly is for a software the machines already come with: mb updates
	// the system package and never brings it to a machine without it.
	UpdateOnly  bool               `yaml:"update_only"`
	Kind        string             `yaml:"kind"`
	Scope       string             `yaml:"scope"`
	Recommended string             `yaml:"recommended"`
	Versions    map[string]Version `yaml:"versions"`
	Extras      `yaml:",inline"`
}

var (
	nameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)
	// pypiNameRe is the PyPI project name rule; it also keeps the name from
	// reading as an option once it becomes a uv argument.
	pypiNameRe = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9._-]*[A-Za-z0-9])?$`)
	envKeyRe   = regexp.MustCompile(`^[A-Z_][A-Z0-9_]*$`)
	// envValueRe allows a plain path, optionally under the home ("~/"). The
	// value is written into a script the shell sources, so nothing that the
	// shell would expand or split may pass.
	envValueRe = regexp.MustCompile(`^(~/)?[A-Za-z0-9._/-]+$`)
	flatpakRe  = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*(\.[A-Za-z_][A-Za-z0-9_-]*){2,}$`)
	// versionsDirRe keeps the folder at least two levels under ShareDir: mb
	// deletes files in it.
	versionsDirRe = regexp.MustCompile(`^~/\.local/share(/[A-Za-z0-9][A-Za-z0-9._-]*){2,}$`)
	versionFileRe = regexp.MustCompile(`^[0-9]+(\.[0-9]+)+([+~-][A-Za-z0-9.]+)?$`)
	versionRe     = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+~-]*$`)
)

// ValidPyPIName reports whether s is a PyPI project name.
func ValidPyPIName(s string) bool { return pypiNameRe.MatchString(s) }

// ValidName reports whether s is a safe software name. Names become folder
// names, so path separators and ".." must never pass.
func ValidName(s string) bool { return nameRe.MatchString(s) }

// ValidVersion reports whether s is a safe version name (also a folder name).
func ValidVersion(s string) bool { return versionRe.MatchString(s) && !strings.Contains(s, "..") }

// ShareDir opens every versions_dir.
const ShareDir = "~/.local/share/"

// VersionFile reports whether a file of this name in a versions_dir is a
// version. It is stricter than ValidVersion, since the folder is not only mb's.
func VersionFile(name string) bool { return versionFileRe.MatchString(name) && ValidVersion(name) }

// Load reads every *.yaml in the root of fsys and in its folders, one level
// down. A folder only groups files for whoever edits them. The file name
// without the extension must equal the software name and be the only one in the
// catalog, so lookups by name are unambiguous.
func Load(fsys fs.FS) (map[string]Software, error) {
	files, err := yamlFiles(fsys)
	if err != nil {
		return nil, fmt.Errorf("read catalog: %w", err)
	}
	out := make(map[string]Software)
	from := make(map[string]string)
	for _, file := range files {
		data, err := fs.ReadFile(fsys, file)
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", file, err)
		}
		var s Software
		dec := yaml.NewDecoder(bytes.NewReader(data))
		dec.KnownFields(true)
		if err := dec.Decode(&s); err != nil && !errors.Is(err, io.EOF) {
			return nil, fmt.Errorf("%s: %w", file, err)
		}
		want := strings.TrimSuffix(path.Base(file), ".yaml")
		if s.Name != want {
			return nil, fmt.Errorf("%s: name %q must equal the file name %q", file, s.Name, want)
		}
		if other, dup := from[s.Name]; dup {
			return nil, fmt.Errorf("%s: %q is already in %s", file, s.Name, other)
		}
		out[s.Name], from[s.Name] = s, file
	}
	return out, nil
}

// yamlFiles lists the catalog files. One deeper than a folder is an error:
// ignored, its software would just be missing.
func yamlFiles(fsys fs.FS) ([]string, error) {
	var files []string
	err := fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || path.Ext(p) != ".yaml" {
			return err
		}
		if strings.Count(p, "/") > 1 {
			return fmt.Errorf("%s: only one level of folders is allowed", p)
		}
		files = append(files, p)
		return nil
	})
	return files, err
}

var (
	sha256Re = regexp.MustCompile(`^[0-9a-f]{64}$`)
	// platforms are the ones the plugin itself is built for; any other key
	// is a typo that would only show up as "unavailable" on a laptop.
	platforms            = map[Platform]bool{"linux/amd64": true, "linux/arm64": true, "darwin/amd64": true, "darwin/arm64": true}
	formats              = map[string]bool{"binary": true, "tar.gz": true, "zip": true, "deb": true, "dmg": true, "pkg": true}
	scopes               = map[string]bool{"user": true, "system": true}
	verifyTypes          = map[string]bool{"command": true, "dpkg": true, "brew": true, "plist": true}
	sourceNeedsArtifacts = map[string]bool{"github": true, "url": true}
	// shellFormats are the archives an init script can be read from.
	shellFormats = map[string]bool{"tar.gz": true, "zip": true}
)

// ValidateAll returns every problem of the catalog, each entry on its own and
// the companions between them.
func ValidateAll(cat map[string]Software) []error {
	var errs []error
	for _, n := range sortedKeys(cat) {
		errs = append(errs, Validate(cat[n])...)
		errs = append(errs, validateExtras(cat, cat[n])...)
	}
	return errs
}

// Validate returns every problem found in s alone; an empty slice means valid.
func Validate(s Software) []error {
	var errs []error
	add := func(format string, a ...any) {
		errs = append(errs, fmt.Errorf("%s: "+format, append([]any{s.Name}, a...)...))
	}

	if !ValidName(s.Name) {
		add("invalid name %q", s.Name)
	}
	if s.Kind != "cli" && s.Kind != "app" {
		add("kind must be cli or app, got %q", s.Kind)
	}
	if s.Homepage != "" && !validHomepage(s.Homepage) {
		add("homepage %q must be an https address", s.Homepage)
	}
	if s.Flatpak != "" && !flatpakRe.MatchString(s.Flatpak) {
		add("flatpak %q must be an application ID, like org.example.App", s.Flatpak)
	}
	if c := s.VersionCommand; len(c) == 1 || len(c) > 1 && (c[0] != path.Base(c[0]) || !validRelPath(c[0])) {
		add("version_command must be a plain command name and its arguments, got %q", c)
	}
	if u := s.Upstream; u != nil && (!validHomepage(u.Apt) || u.Package == "") {
		add("upstream needs apt, the https address of a Packages index, and package")
	}
	if s.VersionsDir != "" {
		if !versionsDirRe.MatchString(s.VersionsDir) {
			add("versions_dir %q must be a folder two or more levels under %s", s.VersionsDir, ShareDir)
		}
		for _, n := range sortedKeys(s.Versions) {
			if !VersionFile(n) {
				add("version %s: versions_dir needs a version made of numbers, like 1.2.3", n)
			}
			if len(s.Versions[n].Artifacts) == 0 {
				add("version %s: versions_dir needs artifacts of format binary", n)
			}
			for _, p := range sortedKeys(s.Versions[n].Artifacts) {
				if a := s.Versions[n].Artifacts[p]; a.Format != "binary" || s.artifactScope(a) != "user" {
					add("version %s: artifact %s: versions_dir needs format binary and scope user", n, p)
				}
			}
		}
	}
	scope := s.Scope
	if scope == "" {
		scope = "user"
	}
	if !scopes[scope] {
		add("scope must be user or system, got %q", s.Scope)
	}

	rec, ok := s.Versions[s.Recommended]
	switch {
	case s.Recommended == "":
		add("recommended is required")
	case !ok:
		add("recommended version %q does not exist", s.Recommended)
	case rec.Revoked:
		add("recommended version %q is revoked", s.Recommended)
	}

	names := make([]string, 0, len(s.Versions))
	for n := range s.Versions {
		names = append(names, n)
	}
	sort.Strings(names)
	recommendedBy := map[Platform]string{}
	for _, n := range names {
		for p, a := range s.Versions[n].Artifacts {
			if !a.Recommended {
				continue
			}
			if s.Versions[n].Revoked {
				add("version %s: artifact %s is recommended but the version is revoked", n, p)
			}
			if other, dup := recommendedBy[p]; dup {
				add("versions %s and %s are both recommended for %s", other, n, p)
			}
			recommendedBy[p] = n
		}
		if !ValidVersion(n) {
			add("invalid version name %q", n)
			continue
		}
		if s.UpdateOnly {
			// Only the system package is the same copy the machine came with.
			ver := s.Versions[n]
			if len(ver.Artifacts) == 0 {
				add("version %s: update_only needs a deb of scope system", n)
			}
			for _, p := range sortedKeys(ver.Artifacts) {
				if a := ver.Artifacts[p]; a.Format != "deb" || s.artifactScope(a) != "system" {
					add("version %s: artifact %s: update_only needs a deb of scope system", n, p)
				}
			}
		}
		for _, e := range validateVersion(s, scope, s.Versions[n]) {
			errs = append(errs, fmt.Errorf("%s: version %s: %w", s.Name, n, e))
		}
	}
	return errs
}

func validateVersion(s Software, scope string, v Version) []error {
	var errs []error
	add := func(format string, a ...any) { errs = append(errs, fmt.Errorf(format, a...)) }

	switch v.Source {
	case "github", "url":
	case "apt":
		if v.Package == "" {
			add("source apt requires package")
		}
		if len(v.Bin) == 0 && s.Kind == "cli" {
			add("source apt requires bin for kind cli")
		}
		for _, e := range checkBins(v.Bin) {
			add("%s", e)
		}
		checkSHA256(add, "sha256", v.SHA256)
	case "brew":
		if v.Formula == "" {
			add("source brew requires formula")
		}
	case "uv":
		if !pypiNameRe.MatchString(v.Package) {
			add("source uv requires package, a PyPI project name; got %q", v.Package)
		}
		if len(v.Bin) == 0 {
			add("source uv requires bin")
		}
		// Each entry is a script uv writes into the environment's bin folder.
		for _, b := range v.Bin {
			if b != path.Base(b) || !validRelPath(b) {
				add("source uv: bin entry %q must be a plain command name", b)
			}
		}
		for _, e := range checkBins(v.Bin) {
			add("%s", e)
		}
		// uv resolves the package from PyPI; there is no download to hash.
		if v.SHA256 != "" {
			add("source uv takes no sha256")
		}
		if s.Kind != "cli" || scope != "user" {
			add("source uv requires kind cli and scope user")
		}
	default:
		add("unknown source %q", v.Source)
	}
	if v.Source != "apt" && v.Source != "uv" && len(v.Bin) != 0 {
		add("bin is only valid for source apt or uv; use artifacts[<platform>].bin")
	}
	checkOS(add, v.OS)
	if len(v.Env) != 0 && !s.Shell() {
		add("env is only valid with init")
	}
	for _, k := range sortedKeys(v.Env) {
		if !envKeyRe.MatchString(k) {
			add("env %q: name must be uppercase letters, digits and _", k)
		}
		if val := v.Env[k]; !envValueRe.MatchString(val) || strings.Contains(val, "..") {
			add("env %s: value %q must be a plain path, optionally starting with ~/", k, val)
		}
	}
	if s.Shell() && (s.Kind != "cli" || !sourceNeedsArtifacts[v.Source] || scope != "user") {
		add("init requires kind cli, source github or url, and scope user")
	}

	checkVerify(add, v.Verify)

	if sourceNeedsArtifacts[v.Source] {
		if len(v.Artifacts) == 0 {
			add("source %s requires artifacts", v.Source)
		}
		plats := make([]string, 0, len(v.Artifacts))
		for p := range v.Artifacts {
			plats = append(plats, string(p))
		}
		sort.Strings(plats)
		for _, p := range plats {
			a := v.Artifacts[Platform(p)]
			if !platforms[Platform(p)] {
				add("artifact %s: unknown platform; use linux or darwin with amd64 or arm64", p)
			}
			if !strings.HasPrefix(a.URL, "https://") {
				add("artifact %s: url must use https", p)
			}
			if !formats[a.Format] {
				add("artifact %s: format must be one of binary, tar.gz, zip, deb, dmg, pkg; got %q", p, a.Format)
			}
			// apt and brew have their own signed integrity; a download has only
			// this hash. verify reads what the file says about itself, and a
			// command verify even runs it, so it is an extra check, never a
			// replacement.
			if a.SHA256 == "" {
				add("artifact %s: sha256 is required (verify is only an extra check)", p)
			}
			checkSHA256(add, "artifact "+p+": sha256", a.SHA256)
			for _, e := range checkBins(a.Bin) {
				add("artifact %s: %s", p, e)
			}
			checkVerify(func(format string, x ...any) { add("artifact "+p+": "+format, x...) }, a.Verify)
			if why := s.verifyMisfit(v.VerifyFor(a), a); why != "" {
				add("artifact %s: %s", p, why)
			}
			if a.Inner != "" && (a.Format != "deb" || !validRelPath(a.Inner)) {
				add("artifact %s: inner is only valid for deb, and is the path of the .deb inside the zip", p)
			}
			switch {
			case a.Format == "binary" && len(a.Bin) != 1:
				add("artifact %s: format binary needs exactly one bin, got %d", p, len(a.Bin))
			case a.Format == "dmg" && len(a.Bin) != 0:
				add("artifact %s: format dmg takes no bin", p)
			case a.Format == "zip" && a.App != "" && len(a.Bin) != 0:
				// The app moves out of the version folder, so a link into it
				// would point at nothing.
				add("artifact %s: zip with app takes no bin", p)
			}
			if a.App != "" && a.Format != "dmg" && a.Format != "zip" {
				add("artifact %s: app is only valid for dmg or zip", p)
			}
			if a.App != "" && a.Format == "zip" && !strings.HasPrefix(p, "darwin/") {
				add("artifact %s: zip with app is only valid on darwin", p)
			}
			if s.Shell() {
				if a.Init == "" || !validRelPath(a.Init) {
					add("artifact %s: init is required, a path inside the package, once any artifact has it", p)
				}
				if !shellFormats[a.Format] {
					add("artifact %s: init requires format tar.gz or zip", p)
				}
				for k, files := range a.EnvLinks {
					if _, ok := v.Env[k]; !ok {
						add("artifact %s: env_links %q is not a variable of env", p, k)
					}
					for _, e := range checkBins(files) {
						add("artifact %s: env_links %s: %s", p, k, e)
					}
				}
			} else if len(a.EnvLinks) != 0 {
				add("artifact %s: env_links is only valid with init", p)
			}
			if a.Scope != "" && !scopes[a.Scope] {
				add("artifact %s: scope must be user or system, got %q", p, a.Scope)
			}
			switch system := s.artifactScope(a) == "system"; {
			case a.Format == "pkg" && !system:
				add("artifact %s: format pkg requires scope system", p)
			case system && a.Format != "deb" && a.Format != "pkg":
				add("artifact %s: scope system requires format deb or pkg", p)
			}
			if s.Kind == "app" && a.Format == "dmg" && a.App == "" {
				add("artifact %s: kind app with dmg requires app", p)
			}
		}
	}
	return errs
}

func sortedKeys[K cmp.Ordered, V any](m map[K]V) []K { return slices.Sorted(maps.Keys(m)) }

func checkVerify(add func(string, ...any), v *Verify) {
	if v == nil {
		return
	}
	if !verifyTypes[v.Type] {
		add("unknown verify type %q", v.Type)
	}
	if v.Type == "command" && v.Bin == "" {
		add("verify type command requires bin")
	}
	// The installer runs this path from the version folder, so it must stay
	// inside it, as an artifact bin must.
	if v.Bin != "" && !validRelPath(v.Bin) {
		add("verify bin %q is not a valid relative path", v.Bin)
	}
}

// verifyMisfit says why v cannot check a, which the install would only find
// out on the person's machine.
func (s Software) verifyMisfit(v *Verify, a Artifact) string {
	if v == nil {
		return ""
	}
	fits := true
	switch v.Type {
	case "dpkg":
		fits = a.Format == "deb"
	case "plist":
		fits = a.App != ""
	case "command":
		fits = s.artifactScope(a) == "user" && slices.ContainsFunc(a.Bin, func(b string) bool { return v.Bin == b || v.Bin == path.Base(b) })
	case "brew":
		fits = false
	}
	if fits {
		return ""
	}
	return fmt.Sprintf("verify %s does not fit this download; give the artifact its own verify", v.Type)
}

// checkSHA256 accepts an empty value (the caller decides whether one is
// required) or exactly the lowercase hex that sha256sum prints.
func checkSHA256(add func(string, ...any), what, v string) {
	if v != "" && !sha256Re.MatchString(v) {
		add("%s %q must be 64 lowercase hex characters", what, v)
	}
}

// checkBins applies the rules the installer enforces when it links: each
// entry stays inside the package, and each base name, which becomes the link
// in ~/.local/bin, is used once.
func checkBins(bins []string) []string {
	var errs []string
	seen := map[string]bool{}
	for _, b := range bins {
		if !validRelPath(b) {
			errs = append(errs, fmt.Sprintf("bin entry %q is not a valid path", b))
			continue
		}
		name := path.Base(b)
		if seen[name] {
			errs = append(errs, fmt.Sprintf("duplicate bin name %q", name))
		}
		seen[name] = true
	}
	return errs
}

// validHomepage also keeps the address safe to print inside a terminal link:
// url.Parse refuses control characters.
func validHomepage(s string) bool {
	u, err := url.Parse(s)
	return err == nil && u.Scheme == "https" && u.Host != "" && !strings.Contains(s, " ")
}

// validRelPath is a slash-separated path inside a folder: not empty, not ".",
// not absolute, no ".." element, no backslash or NUL.
func validRelPath(p string) bool {
	return p != "" && p != "." && fs.ValidPath(p) && !strings.ContainsAny(p, "\\\x00")
}

// Resolve returns the named version; an empty name means the recommended one.
// It also returns the resolved name. Names are checked before the lookup so a
// path-like request is rejected even if a map key happened to match.
func (s Software) Resolve(version string) (Version, string, error) {
	if version == "" {
		version = s.Recommended
	}
	if !ValidVersion(version) {
		return Version{}, "", fmt.Errorf("%s: invalid version %q", s.Name, version)
	}
	v, ok := s.Versions[version]
	if !ok {
		return Version{}, "", fmt.Errorf("%s: unknown version %q", s.Name, version)
	}
	return v, version, nil
}

// ScopeFor returns the scope version installs with on p: "user" or "system".
func (s Software) ScopeFor(version string, p Platform) string {
	// A source without artifacts yields the zero one, which overrides nothing.
	a, _ := s.Versions[version].ArtifactFor(p)
	return s.artifactScope(a)
}

// Shell reports whether the shell loads the software from an init script. It
// holds for every version, so moving between them never leaves a script behind.
func (s Software) Shell() bool {
	for _, v := range s.Versions {
		for _, a := range v.Artifacts {
			if a.Init != "" {
				return true
			}
		}
	}
	return false
}

func (s Software) artifactScope(a Artifact) string {
	switch {
	case a.Scope != "":
		return a.Scope
	case s.Scope != "":
		return s.Scope
	}
	return "user"
}

// VerifyFor returns the check of a: its own or, without one, the version's.
func (v Version) VerifyFor(a Artifact) *Verify {
	if a.Verify != nil {
		return a.Verify
	}
	return v.Verify
}

// ArtifactFor returns the artifact for platform p, if the version has one.
func (v Version) ArtifactFor(p Platform) (Artifact, bool) {
	a, ok := v.Artifacts[p]
	return a, ok
}
