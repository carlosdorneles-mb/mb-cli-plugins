package catalog

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
)

// testSHA is a well-formed sha256 for fixtures that never download.
var testSHA = strings.Repeat("a", 64)

func goodSoftware() Software {
	return Software{
		Name: "kubectl", Description: "Kubernetes CLI", Kind: "cli", Scope: "user",
		Recommended: "1.30.0",
		Versions: map[string]Version{
			"1.30.0": {
				Source: "url",
				Artifacts: map[Platform]Artifact{
					"linux/amd64": {URL: "https://example.com/kubectl", SHA256: testSHA, Format: "binary", Bin: []string{"kubectl"}},
				},
			},
		},
	}
}

func hasErr(errs []error, sub string) bool {
	for _, e := range errs {
		if strings.Contains(e.Error(), sub) {
			return true
		}
	}
	return false
}

func TestLoad_OneFilePerSoftware(t *testing.T) {
	t.Parallel()
	good := "name: kubectl\nkind: cli\nscope: user\nrecommended: \"1.0\"\nversions:\n  \"1.0\":\n    source: apt\n    package: kubectl\n    bin: [usr/bin/kubectl]\n    sha256: " + testSHA + "\n"
	tests := []struct {
		name    string
		files   fstest.MapFS
		wantErr string
	}{
		{"ok", fstest.MapFS{"kubectl.yaml": {Data: []byte(good)}}, ""},
		{"name mismatch", fstest.MapFS{"kubectl.yaml": {Data: []byte(strings.Replace(good, "name: kubectl", "name: other", 1))}}, "kubectl.yaml"},
		{"ignores non yaml", fstest.MapFS{"kubectl.yaml": {Data: []byte(good)}, "README.md": {Data: []byte("x")}}, ""},
		{"in a folder", fstest.MapFS{"tools/kubectl.yaml": {Data: []byte(good)}}, ""},
		{"name mismatch in a folder", fstest.MapFS{"tools/other.yaml": {Data: []byte(good)}}, "tools/other.yaml: name"},
		{"same name twice", fstest.MapFS{"a/kubectl.yaml": {Data: []byte(good)}, "b/kubectl.yaml": {Data: []byte(good)}}, `b/kubectl.yaml: "kubectl" is already in a/kubectl.yaml`},
		{"too deep", fstest.MapFS{"a/b/kubectl.yaml": {Data: []byte(good)}}, "a/b/kubectl.yaml: only one level"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := Load(tc.files)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				if _, ok := got["kubectl"]; !ok {
					t.Fatalf("kubectl missing: %v", got)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("err = %v, want containing %q", err, tc.wantErr)
			}
		})
	}
}

func TestLoad_UnknownFieldIsError(t *testing.T) {
	t.Parallel()
	fsys := fstest.MapFS{"kubectl.yaml": {Data: []byte("name: kubectl\nbogus: 1\n")}}
	_, err := Load(fsys)
	if err == nil || !strings.Contains(err.Error(), "kubectl.yaml") {
		t.Fatalf("err = %v, want unknown field error citing file", err)
	}
}

func TestValidate_RequiresSHA256OrVerify(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		mutate  func(*Software)
		wantErr string
	}{
		{"valid", func(s *Software) {}, ""},
		{"artifact without sha or verify", func(s *Software) {
			v := s.Versions["1.30.0"]
			a := v.Artifacts["linux/amd64"]
			a.SHA256 = ""
			v.Artifacts["linux/amd64"] = a
			s.Versions["1.30.0"] = v
		}, "sha256"},
		// verify reads what the download says about itself, so it cannot stand
		// in for the hash of bytes the plugin is about to run.
		{"artifact without sha but with verify", func(s *Software) {
			v := s.Versions["1.30.0"]
			a := v.Artifacts["linux/amd64"]
			a.SHA256 = ""
			v.Artifacts["linux/amd64"] = a
			v.Verify = &Verify{Type: "command", Bin: "kubectl"}
			s.Versions["1.30.0"] = v
		}, "sha256 is required"},
		{"artifact with sha and verify", func(s *Software) {
			v := s.Versions["1.30.0"]
			v.Verify = &Verify{Type: "command", Bin: "kubectl"}
			s.Versions["1.30.0"] = v
		}, ""},
		{"verify command without bin", func(s *Software) {
			v := s.Versions["1.30.0"]
			v.Verify = &Verify{Type: "command"}
			s.Versions["1.30.0"] = v
		}, "bin"},
		{"apt with sha on version", func(s *Software) {
			s.Versions["1.30.0"] = Version{Source: "apt", Package: "kubectl", Bin: []string{"usr/bin/kubectl"}, SHA256: testSHA}
		}, ""},
		{"apt without sha uses implicit dpkg verify", func(s *Software) {
			s.Versions["1.30.0"] = Version{Source: "apt", Package: "kubectl", Bin: []string{"usr/bin/kubectl"}}
		}, ""},
		{"brew without sha uses implicit brew verify", func(s *Software) {
			s.Versions["1.30.0"] = Version{Source: "brew", Formula: "kubectl"}
		}, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := goodSoftware()
			tc.mutate(&s)
			errs := Validate(s)
			if tc.wantErr == "" && len(errs) > 0 {
				t.Fatalf("unexpected errors: %v", errs)
			}
			if tc.wantErr != "" && !hasErr(errs, tc.wantErr) {
				t.Fatalf("errs = %v, want containing %q", errs, tc.wantErr)
			}
		})
	}
}

func TestValidate_RecommendedMustExistAndNotBeRevoked(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		mutate  func(*Software)
		wantErr string
	}{
		{"missing", func(s *Software) { s.Recommended = "9.9" }, "recommended"},
		{"empty", func(s *Software) { s.Recommended = "" }, "recommended"},
		{"revoked", func(s *Software) {
			v := s.Versions["1.30.0"]
			v.Revoked = true
			s.Versions["1.30.0"] = v
		}, "revoked"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := goodSoftware()
			tc.mutate(&s)
			if errs := Validate(s); !hasErr(errs, tc.wantErr) {
				t.Fatalf("errs = %v, want containing %q", errs, tc.wantErr)
			}
		})
	}
}

func TestValidate_SourceSpecificFields(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		version Version
		wantErr string
	}{
		{"apt without package", Version{Source: "apt", Bin: []string{"usr/bin/x"}, SHA256: testSHA}, "package"},
		{"brew without formula", Version{Source: "brew"}, "formula"},
		{"http url", Version{Source: "url", Artifacts: map[Platform]Artifact{
			"linux/amd64": {URL: "http://example.com/x", SHA256: testSHA, Format: "binary"},
		}}, "https"},
		{"github without artifacts", Version{Source: "github"}, "artifacts"},
		{"artifact without format", Version{Source: "url", Artifacts: map[Platform]Artifact{
			"linux/amd64": {URL: "https://example.com/x", SHA256: testSHA},
		}}, "format"},
		{"unknown source", Version{Source: "ftp"}, "source"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := goodSoftware()
			s.Versions["1.30.0"] = tc.version
			if errs := Validate(s); !hasErr(errs, tc.wantErr) {
				t.Fatalf("errs = %v, want containing %q", errs, tc.wantErr)
			}
		})
	}
}

func TestValidate_PkgRequiresSystemScope(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		scope   string
		kind    string
		format  string
		app     string
		wantErr string
	}{
		{"pkg user scope", "user", "cli", "pkg", "", "system"},
		{"pkg system scope", "system", "cli", "pkg", "", ""},
		{"dmg app without app name", "user", "app", "dmg", "", "app"},
		{"dmg app with app name", "user", "app", "dmg", "Foo.app", ""},
		{"zip app with app name", "user", "app", "zip", "Foo", ""},
		{"app on tar.gz", "user", "app", "tar.gz", "Foo", "only valid for dmg or zip"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := goodSoftware()
			s.Scope, s.Kind = tc.scope, tc.kind
			s.Versions["1.30.0"] = Version{Source: "url", Artifacts: map[Platform]Artifact{
				"darwin/arm64": {URL: "https://example.com/x", SHA256: testSHA, Format: tc.format, App: tc.app},
			}}
			errs := Validate(s)
			if tc.wantErr == "" && len(errs) > 0 {
				t.Fatalf("unexpected errors: %v", errs)
			}
			if tc.wantErr != "" && !hasErr(errs, tc.wantErr) {
				t.Fatalf("errs = %v, want containing %q", errs, tc.wantErr)
			}
		})
	}
}

func TestValidate_Inner(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		format, inner string
		ok            bool
	}{{"deb", "dist/x.deb", true}, {"deb", "../x.deb", false}, {"zip", "x.deb", false}} {
		s := goodSoftware()
		s.Versions["1.30.0"] = Version{Source: "url", Artifacts: map[Platform]Artifact{
			"linux/amd64": {URL: "https://example.com/x.zip", SHA256: testSHA, Format: c.format, Inner: c.inner},
		}}
		if got := !hasErr(Validate(s), "inner is only valid"); got != c.ok {
			t.Errorf("%s with inner %q: valid = %v", c.format, c.inner, got)
		}
	}
}

func TestValidate_RejectsPathLikeNames(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"../x", "a/b", "A", "", "-x", "a b"} {
		t.Run("name "+name, func(t *testing.T) {
			t.Parallel()
			if ValidName(name) {
				t.Fatalf("ValidName(%q) = true", name)
			}
			s := goodSoftware()
			s.Name = name
			if errs := Validate(s); !hasErr(errs, "name") {
				t.Fatalf("errs = %v, want name error", errs)
			}
		})
	}
	for _, ver := range []string{"1/2", "..", "../1", "", ".1", "-1", "1 2"} {
		t.Run("version "+ver, func(t *testing.T) {
			t.Parallel()
			if ValidVersion(ver) {
				t.Fatalf("ValidVersion(%q) = true", ver)
			}
			s := goodSoftware()
			v := s.Versions["1.30.0"]
			s.Versions = map[string]Version{ver: v}
			s.Recommended = ver
			if errs := Validate(s); !hasErr(errs, "version") {
				t.Fatalf("errs = %v, want version error", errs)
			}
		})
	}
	if !ValidVersion("1.0.0+build~1") || !ValidName("kubectl-x2") || !ValidName("1password") {
		t.Fatal("valid values rejected")
	}
}

func TestResolve_DefaultsToRecommended(t *testing.T) {
	t.Parallel()
	s := goodSoftware()
	s.Versions["1.29.0"] = Version{Source: "apt", Package: "kubectl", Bin: []string{"usr/bin/kubectl"}, SHA256: testSHA}
	tests := []struct {
		name, ask, want string
	}{
		{"empty is recommended", "", "1.30.0"},
		{"explicit", "1.29.0", "1.29.0"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, got, err := s.Resolve(tc.ask)
			if err != nil || got != tc.want {
				t.Fatalf("Resolve(%q) = %q, %v; want %q", tc.ask, got, err, tc.want)
			}
		})
	}
}

func TestResolve_UnknownVersionIsError(t *testing.T) {
	t.Parallel()
	s := goodSoftware()
	for _, ask := range []string{"9.9", "../x", "a/b"} {
		if _, _, err := s.Resolve(ask); err == nil {
			t.Fatalf("Resolve(%q) succeeded", ask)
		}
	}
}

func TestArtifactFor_MissingPlatform(t *testing.T) {
	t.Parallel()
	v := goodSoftware().Versions["1.30.0"]
	tests := []struct {
		p  Platform
		ok bool
	}{
		{"linux/amd64", true},
		{"darwin/arm64", false},
	}
	for _, tc := range tests {
		t.Run(string(tc.p), func(t *testing.T) {
			t.Parallel()
			if _, ok := v.ArtifactFor(tc.p); ok != tc.ok {
				t.Fatalf("ok = %v, want %v", ok, tc.ok)
			}
		})
	}
	if Current() == "" {
		t.Fatal("Current empty")
	}
}

func TestValidate_AptBin(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		kind    string
		version Version
		wantErr string
	}{
		{"cli requires bin", "cli", Version{Source: "apt", Package: "p"}, "source apt requires bin for kind cli"},
		{"cli with empty entry", "cli", Version{Source: "apt", Package: "p", Bin: []string{""}}, `bin entry "" is not a valid path`},
		{"cli with dotdot", "cli", Version{Source: "apt", Package: "p", Bin: []string{"../x"}}, `bin entry "../x" is not a valid path`},
		{"cli with absolute", "cli", Version{Source: "apt", Package: "p", Bin: []string{"/usr/bin/x"}}, `bin entry "/usr/bin/x" is not a valid path`},
		{"cli with bin ok", "cli", Version{Source: "apt", Package: "p", Bin: []string{"usr/bin/x"}}, ""},
		{"app without bin ok", "app", Version{Source: "apt", Package: "p"}, ""},
		{"app with bad entry", "app", Version{Source: "apt", Package: "p", Bin: []string{"a/../../x"}}, "is not a valid path"},
		{"brew with bin", "cli", Version{Source: "brew", Formula: "f", Bin: []string{"bin/f"}}, "bin is only valid for source apt"},
		{"url with bin", "cli", Version{Source: "url", Bin: []string{"bin/f"}, Artifacts: map[Platform]Artifact{
			"linux/amd64": {URL: "https://example.com/x", SHA256: testSHA, Format: "binary", Bin: []string{"x"}},
		}}, "bin is only valid for source apt"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := goodSoftware()
			s.Kind = tc.kind
			s.Versions["1.30.0"] = tc.version
			errs := Validate(s)
			if tc.wantErr == "" {
				if len(errs) != 0 {
					t.Fatalf("errs = %v, want none", errs)
				}
				return
			}
			if !hasErr(errs, tc.wantErr) {
				t.Fatalf("errs = %v, want containing %q", errs, tc.wantErr)
			}
		})
	}
}

// TestShippedCatalogIsValid guards the catalog that ships with the plugin: a
// bad edit must fail here, not on a user's machine. The plugin's release
// target runs it, so a broken catalog is never tagged.
func TestShippedCatalogIsValid(t *testing.T) {
	t.Parallel()
	const dir = "../../catalog"
	cat, err := Load(os.DirFS(dir))
	if err != nil {
		t.Fatal(err)
	}
	files, err := filepath.Glob(filepath.Join(dir, "*", "*.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if len(cat) == 0 || len(cat) != len(files) {
		t.Fatalf("catalog has %d software from %d files, want one per file and at least one", len(cat), len(files))
	}
	for _, f := range files {
		name := strings.TrimSuffix(filepath.Base(f), ".yaml")
		s, ok := cat[name]
		if !ok || s.Name != name {
			t.Errorf("%s: name %q must equal the file name", f, s.Name)
		}
	}
	for _, e := range ValidateAll(cat) {
		t.Error(e)
	}
}

func TestValidate_SHA256Format(t *testing.T) {
	t.Parallel()
	bad := map[string]string{
		"short":      "abc",
		"uppercase":  strings.Repeat("A", 64),
		"63 hex":     strings.Repeat("a", 63),
		"non hex":    strings.Repeat("a", 63) + "g",
		"padded":     " " + strings.Repeat("a", 64),
		"two hashes": strings.Repeat("a", 32) + " " + strings.Repeat("a", 31),
	}
	for name, sha := range bad {
		t.Run("artifact "+name, func(t *testing.T) {
			t.Parallel()
			s := goodSoftware()
			v := s.Versions["1.30.0"]
			a := v.Artifacts["linux/amd64"]
			a.SHA256 = sha
			v.Artifacts["linux/amd64"] = a
			if errs := Validate(s); !hasErr(errs, "64 lowercase hex") {
				t.Fatalf("errs = %v, want a sha256 format error", errs)
			}
		})
		t.Run("apt "+name, func(t *testing.T) {
			t.Parallel()
			s := goodSoftware()
			s.Versions["1.30.0"] = Version{Source: "apt", Package: "p", Bin: []string{"usr/bin/p"}, SHA256: sha}
			if errs := Validate(s); !hasErr(errs, "64 lowercase hex") {
				t.Fatalf("errs = %v, want a sha256 format error", errs)
			}
		})
	}
}

func TestValidate_PlatformKeys(t *testing.T) {
	t.Parallel()
	for _, p := range []Platform{"linux/amd64", "linux/arm64", "darwin/amd64", "darwin/arm64"} {
		s := goodSoftware()
		v := s.Versions["1.30.0"]
		v.Artifacts = map[Platform]Artifact{p: v.Artifacts["linux/amd64"]}
		s.Versions["1.30.0"] = v
		if errs := Validate(s); len(errs) != 0 {
			t.Fatalf("%s: errs = %v", p, errs)
		}
	}
	for _, p := range []Platform{"linux", "macos/arm64", "linux/x86_64", "windows/amd64", "Linux/amd64", "linux/amd64/v2", ""} {
		t.Run(string(p), func(t *testing.T) {
			t.Parallel()
			s := goodSoftware()
			v := s.Versions["1.30.0"]
			v.Artifacts = map[Platform]Artifact{p: v.Artifacts["linux/amd64"]}
			s.Versions["1.30.0"] = v
			if errs := Validate(s); !hasErr(errs, "unknown platform") {
				t.Fatalf("errs = %v, want an unknown platform error", errs)
			}
		})
	}
}

func TestValidate_ArtifactBin(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		format  string
		bin     []string
		verify  *Verify
		wantErr string
	}{
		{"nested ok", "tar.gz", []string{"bin/tool", "bin/other"}, nil, ""},
		{"empty entry", "tar.gz", []string{""}, nil, "not a valid path"},
		{"dot", "tar.gz", []string{"."}, nil, "not a valid path"},
		{"dotdot", "tar.gz", []string{"../tool"}, nil, "not a valid path"},
		{"inner dotdot", "tar.gz", []string{"bin/../../tool"}, nil, "not a valid path"},
		{"absolute", "tar.gz", []string{"/usr/bin/tool"}, nil, "not a valid path"},
		{"backslash", "tar.gz", []string{`bin\tool`}, nil, "not a valid path"},
		{"nul", "tar.gz", []string{"bin/to\x00ol"}, nil, "not a valid path"},
		{"duplicate base name", "tar.gz", []string{"a/tool", "b/tool"}, nil, "duplicate bin name"},
		{"binary needs one", "binary", []string{"a", "b"}, nil, "exactly one bin"},
		{"binary needs any", "binary", nil, nil, "exactly one bin"},
		{"verify bin ok", "tar.gz", []string{"bin/tool"}, &Verify{Type: "command", Bin: "bin/tool"}, ""},
		{"verify bin absolute", "tar.gz", []string{"bin/tool"}, &Verify{Type: "command", Bin: "/bin/sh"}, "verify bin"},
		{"verify bin dotdot", "tar.gz", []string{"bin/tool"}, &Verify{Type: "command", Bin: "../sh"}, "verify bin"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := goodSoftware()
			v := s.Versions["1.30.0"]
			a := v.Artifacts["linux/amd64"]
			a.Format, a.Bin = tc.format, tc.bin
			v.Artifacts["linux/amd64"] = a
			v.Verify = tc.verify
			s.Versions["1.30.0"] = v
			errs := Validate(s)
			if tc.wantErr == "" && len(errs) != 0 {
				t.Fatalf("errs = %v, want none", errs)
			}
			if tc.wantErr != "" && !hasErr(errs, tc.wantErr) {
				t.Fatalf("errs = %v, want containing %q", errs, tc.wantErr)
			}
		})
	}
}

func TestValidate_ShellAndUV(t *testing.T) {
	t.Parallel()
	shell := func(mut func(*Software)) Software {
		s := goodSoftware()
		s.Versions["1.30.0"] = Version{Source: "github", Env: map[string]string{"NVM_DIR": "~/.nvm"}, Artifacts: map[Platform]Artifact{
			"linux/amd64": {URL: "https://example.com/x.tar.gz", SHA256: testSHA, Format: "tar.gz", Init: "x/nvm.sh"},
		}}
		mut(&s)
		return s
	}
	uv := func(mut func(*Version)) Software {
		s := goodSoftware()
		v := Version{Source: "uv", Package: "poetry", Bin: []string{"poetry"}}
		mut(&v)
		s.Versions["1.30.0"] = v
		return s
	}
	tests := []struct {
		name    string
		sw      Software
		wantErr string
	}{
		{"shell ok", shell(func(*Software) {}), ""},
		{"shell without init", shell(func(s *Software) {
			a := s.Versions["1.30.0"].Artifacts["linux/amd64"]
			a.Init = ""
			s.Versions["1.30.0"].Artifacts["linux/arm64"] = a
		}), "linux/arm64: init is required"},
		{"env value the shell would expand", shell(func(s *Software) { s.Versions["1.30.0"].Env["NVM_DIR"] = "$(id)" }), "plain path"},
		{"shell on kind app", shell(func(s *Software) { s.Kind = "app" }), "init requires kind cli"},
		{"env without init", shell(func(s *Software) {
			a := s.Versions["1.30.0"].Artifacts["linux/amd64"]
			a.Init = ""
			s.Versions["1.30.0"].Artifacts["linux/amd64"] = a
		}), "env is only valid with init"},
		{"uv ok", uv(func(*Version) {}), ""},
		{"uv with sha256", uv(func(v *Version) { v.SHA256 = testSHA }), "takes no sha256"},
		{"uv bin with a path", uv(func(v *Version) { v.Bin = []string{"bin/poetry"} }), "plain command name"},
		{"uv package like an option", uv(func(v *Version) { v.Package = "-e" }), "PyPI project name"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			errs := Validate(tc.sw)
			if tc.wantErr == "" && len(errs) > 0 {
				t.Fatalf("unexpected errors: %v", errs)
			}
			if tc.wantErr != "" && !hasErr(errs, tc.wantErr) {
				t.Fatalf("errs = %v, want containing %q", errs, tc.wantErr)
			}
		})
	}
}

func TestArtifactScope(t *testing.T) {
	t.Parallel()
	const p = Platform("linux/amd64")
	tests := []struct {
		name, software, artifact, format string
		want, wantErr                    string
	}{
		{"defaults to user", "", "", "deb", "user", ""},
		{"inherits the software", "system", "", "deb", "system", ""},
		{"artifact raises", "", "system", "deb", "system", ""},
		{"artifact lowers", "system", "user", "tar.gz", "user", ""},
		{"artifact allows pkg", "", "system", "pkg", "system", ""},
		{"artifact forbids pkg", "system", "user", "pkg", "user", "requires scope system"},
		{"system needs a package", "", "system", "tar.gz", "system", "requires format deb or pkg"},
		{"unknown", "", "root", "deb", "root", "scope must be user or system"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := goodSoftware()
			s.Scope = tc.software
			s.Versions = map[string]Version{s.Recommended: {Source: "url", Artifacts: map[Platform]Artifact{
				p: {URL: "https://example.com/x", SHA256: testSHA, Format: tc.format, Scope: tc.artifact},
			}}}
			if got := s.ScopeFor(s.Recommended, p); got != tc.want {
				t.Errorf("ScopeFor = %q, want %q", got, tc.want)
			}
			errs := Validate(s)
			if tc.wantErr == "" && len(errs) > 0 || tc.wantErr != "" && !hasErr(errs, tc.wantErr) {
				t.Errorf("errs = %v, want %q", errs, tc.wantErr)
			}
		})
	}
}

func TestValidate_Homepage(t *testing.T) {
	t.Parallel()
	for homepage, ok := range map[string]bool{
		"": true, "https://example.com/a": true,
		"http://example.com": false, "example.com": false, "https://": false,
		"https://example.com/a b": false, "https://example.com/\x1b]8;;": false,
	} {
		s := goodSoftware()
		s.Homepage = homepage
		if got := !hasErr(Validate(s), "homepage"); got != ok {
			t.Errorf("homepage %q valid = %v, want %v", homepage, got, ok)
		}
	}
}

func TestValidate_VersionCommand(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		command []string
		ok      bool
	}{
		{nil, true},
		{[]string{"code", "--version"}, true},
		{[]string{"code"}, false}, // alone, it would open the app
		{[]string{"/usr/bin/code", "--version"}, false},
		{[]string{"", "--version"}, false},
	} {
		s := goodSoftware()
		s.VersionCommand = tc.command
		if got := !hasErr(Validate(s), "version_command"); got != tc.ok {
			t.Errorf("%q valid = %v, want %v", tc.command, got, tc.ok)
		}
	}
}

func TestValidate_Upstream(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		up Upstream
		ok bool
	}{
		{Upstream{"https://apt.example.com/Packages", "tool"}, true},
		{Upstream{"http://apt.example.com/Packages", "tool"}, false},
		{Upstream{"https://apt.example.com/Packages", ""}, false},
	} {
		s := goodSoftware()
		s.Upstream = &tc.up
		if errs := Validate(s); (len(errs) == 0) != tc.ok {
			t.Errorf("%+v: %v", tc.up, errs)
		}
	}
}

func TestValidate_Flatpak(t *testing.T) {
	t.Parallel()
	for id, ok := range map[string]bool{
		"": true, "io.dbeaver.DBeaverCommunity": true, "com.visualstudio.code": true,
		"Postman": false, "--all": false, "a.b": false, "a.b.c d": false,
	} {
		s := goodSoftware()
		s.Flatpak = id
		if got := !hasErr(Validate(s), "flatpak"); got != ok {
			t.Errorf("flatpak %q valid = %v, want %v", id, got, ok)
		}
	}
}

func TestValidateAll_Companions(t *testing.T) {
	t.Parallel()
	for want, companions := range map[string][]string{
		"its own companion":         {"a"},
		"is repeated":               {"b", "b"},
		"is not in the catalog":     {"gone"},
		"has companions of its own": {"c"},
	} {
		cat := map[string]Software{
			"a": {Name: "a", Extras: Extras{Companions: companions}},
			"b": {Name: "b"},
			"c": {Name: "c", Extras: Extras{Companions: []string{"b"}}},
		}
		if err := errors.Join(ValidateAll(cat)...); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%v: err = %v, want %q", companions, err, want)
		}
	}
}

func TestValidateAll_Setup(t *testing.T) {
	t.Parallel()
	bin := func(name, scope string) Software {
		return Software{Name: name, Scope: scope, Versions: map[string]Version{"1": {Artifacts: map[Platform]Artifact{"linux/amd64": {}, "darwin/arm64": {}}}}}
	}
	run := func(os string, args ...string) []Step { return []Step{{Run: args, Description: "x", OS: os}} }
	for _, c := range []struct {
		name  string
		setup Setup
		want  string
	}{
		{"own command", Setup{AfterInstall: run("", "a", "init")}, ""},
		{"companion before install", Setup{BeforeInstall: run("", "b", "init")}, ""},
		{"full path of a system package", Setup{AfterInstall: run("macos", "/opt/b/bin/b", "init")}, ""},
		{"full path without os", Setup{AfterInstall: run("", "/opt/b/bin/b")}, "needs os"},
		{"program of the system", Setup{BeforeInstall: run("", "sh", "-c", "x"), AfterRemove: run("linux", "/usr/bin/rm", "x")}, ""},
		{"relative path", Setup{AfterInstall: run("", "./a")}, "must be a command name or a full path"},
		{"software that is no companion", Setup{AfterInstall: run("", "c")}, "comes from c, which is not a companion"},
		{"own command before it exists", Setup{BeforeInstall: run("", "a")}, "\"a\" is not installed at this point"},
		{"own command after it is gone", Setup{AfterRemove: run("", "a")}, "\"a\" is not installed at this point"},
		{"unknown os", Setup{AfterInstall: run("ubuntu", "a")}, "os must be linux or macos"},
		{"no description", Setup{AfterInstall: []Step{{Run: []string{"a"}}}}, "needs a description"},
		{"no run", Setup{AfterInstall: []Step{{Description: "x"}}}, "needs run"},
	} {
		a, b := bin("a", "user"), bin("b", "system")
		a.Companions, a.Setup = []string{"b"}, &c.setup
		got := ""
		if err := errors.Join(validateExtras(map[string]Software{"a": a, "b": b, "c": bin("c", "user")}, a)...); err != nil {
			got = err.Error()
		}
		if c.want == "" && got != "" || !strings.Contains(got, c.want) {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

func TestExtras_TheMostSpecificReplaces(t *testing.T) {
	t.Parallel()
	const entry = `name: a
kind: cli
recommended: "2"
companions: [b]
setup:
  after_install:
    - run: [a, all]
      description: x
versions:
  "1":
    companions: [c]
  "2":
    artifacts:
      linux/amd64: {bin: [a]}
      darwin/arm64:
        bin: [a]
        companions: []
        setup:
          before_install:
            - run: [b, mac]
              description: x
`
	cat, err := Load(fstest.MapFS{"a.yaml": {Data: []byte(entry)}})
	if err != nil {
		t.Fatal(err)
	}
	a := cat["a"]
	for _, c := range []struct {
		version string
		plat    Platform
		want    []string
	}{
		{"2", "linux/amd64", []string{"b"}},
		{"2", "darwin/arm64", []string{}},
		{"1", "linux/amd64", []string{"c"}},
		{"gone", "linux/amd64", []string{"b"}},
	} {
		if got := a.CompanionsFor(c.version, c.plat); !slices.Equal(got, c.want) {
			t.Errorf("%s %s: companions = %v, want %v", c.version, c.plat, got, c.want)
		}
	}
	if s := a.SetupFor("2", "darwin/arm64"); len(s.AfterInstall) != 0 || len(s.BeforeInstall) != 1 {
		t.Errorf("setup = %+v", s)
	}
	// The setup of the artifact counts on a companion that it turned off.
	cat["b"], cat["c"] = Software{Name: "b"}, Software{Name: "c"}
	got := errors.Join(validateExtras(cat, a)...)
	if want := "a: version 2: artifact darwin/arm64: setup before_install: \"b\" comes from b, which is not a companion"; got == nil || !strings.HasPrefix(got.Error(), want) {
		t.Errorf("err = %v, want %q", got, want)
	}
}

func TestValidate_VerifyFitsTheDownload(t *testing.T) {
	t.Parallel()
	dpkg, plist := &Verify{Type: "dpkg"}, &Verify{Type: "plist"}
	for _, c := range []struct {
		name           string
		version, linux *Verify
		mac            *Verify
		want           string
	}{
		{name: "one per artifact", linux: dpkg, mac: plist},
		{name: "artifact replaces the version's", version: dpkg, mac: plist},
		{name: "version's does not fit one of them", version: dpkg, want: "artifact darwin/arm64: verify dpkg does not fit"},
		{name: "command that is not a bin", linux: &Verify{Type: "command", Bin: "other"}, want: "artifact linux/amd64: verify command does not fit"},
		{name: "unknown type", linux: &Verify{Type: "x"}, want: `artifact linux/amd64: unknown verify type "x"`},
	} {
		sum := strings.Repeat("a", 64)
		s := Software{Name: "a", Kind: "app", Recommended: "1", Versions: map[string]Version{"1": {
			Source: "github", Verify: c.version, Artifacts: map[Platform]Artifact{
				"linux/amd64":  {URL: "https://x/a", SHA256: sum, Format: "deb", Bin: []string{"opt/a"}, Verify: c.linux},
				"darwin/arm64": {URL: "https://x/a", SHA256: sum, Format: "dmg", App: "A", Verify: c.mac},
			},
		}}}
		got := ""
		if err := errors.Join(Validate(s)...); err != nil {
			got = err.Error()
		}
		if c.want == "" && got != "" || !strings.Contains(got, c.want) {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

func TestValidate_UpdateOnlyNeedsASystemDeb(t *testing.T) {
	t.Parallel()
	const want = "update_only needs a deb of scope system"
	for _, c := range []struct {
		ver   Version
		scope string
		ok    bool
	}{
		{Version{Source: "url", Artifacts: map[Platform]Artifact{"linux/amd64": {Format: "deb"}}}, "system", true},
		{Version{Source: "url", Artifacts: map[Platform]Artifact{"linux/amd64": {Format: "deb"}}}, "user", false},
		{Version{Source: "url", Artifacts: map[Platform]Artifact{"darwin/arm64": {Format: "pkg"}}}, "system", false},
		{Version{Source: "brew", Formula: "a"}, "user", false},
	} {
		s := Software{Name: "a", Kind: "app", Scope: c.scope, Recommended: "1", UpdateOnly: true, Versions: map[string]Version{"1": c.ver}}
		if got := !hasErr(Validate(s), want); got != c.ok {
			t.Errorf("%+v, scope %s: valid = %v", c.ver, c.scope, got)
		}
	}
	cat := map[string]Software{"a": {Name: "a", Extras: Extras{Companions: []string{"b"}}}, "b": {Name: "b", UpdateOnly: true}}
	if err := errors.Join(ValidateAll(cat)...); err == nil || !strings.Contains(err.Error(), "is update_only, so it cannot be installed") {
		t.Errorf("companion: err = %v", err)
	}
}

func TestValidate_VersionsDir(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, dir, format, version, wantErr string }{
		{"valid", "~/.local/share/tool/versions", "binary", "1.2.3", ""},
		{"too high", "~/.local/share/tool", "binary", "1.2.3", "two or more levels"},
		{"outside", "~/.config/tool/versions", "binary", "1.2.3", "two or more levels"},
		{"dots", "~/.local/share/tool/../x", "binary", "1.2.3", "two or more levels"},
		{"archive", "~/.local/share/tool/versions", "tar.gz", "1.2.3", "format binary"},
		{"word as version", "~/.local/share/tool/versions", "binary", "latest", "made of numbers"},
	} {
		s := Software{Name: "tool", Kind: "cli", Recommended: tc.version, VersionsDir: tc.dir, Versions: map[string]Version{
			tc.version: {Source: "url", Artifacts: map[Platform]Artifact{
				"linux/amd64": {URL: "https://example.com/x", SHA256: testSHA, Format: tc.format, Bin: []string{"tool"}},
			}},
		}}
		errs := Validate(s)
		if tc.wantErr == "" && len(errs) > 0 || tc.wantErr != "" && !hasErr(errs, tc.wantErr) {
			t.Errorf("%s: errs = %v, want %q", tc.name, errs, tc.wantErr)
		}
	}
}
