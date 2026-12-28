package catalog

import (
	"strings"
	"testing"
)

func TestUnsupported_OSLimits(t *testing.T) {
	t.Parallel()
	ubuntu := func(v string) Host { return Host{Platform: "linux/amd64", OS: "ubuntu", Version: v} }
	mac := func(v string) Host { return Host{Platform: "darwin/arm64", OS: "macos", Version: v} }
	tests := []struct {
		name string
		os   map[string]string
		host Host
		ok   bool
	}{
		{"no limit", nil, ubuntu("22.04"), true},
		{"minimum met", map[string]string{"ubuntu": ">=24.04"}, ubuntu("24.04"), true},
		{"minimum not met", map[string]string{"ubuntu": ">=24.04"}, ubuntu("22.04"), false},
		{"numeric, not text", map[string]string{"macos": ">=9"}, mac("14.5"), true},
		{"bare covers the series", map[string]string{"ubuntu": "24"}, ubuntu("24.10"), true},
		{"bare excludes the next", map[string]string{"ubuntu": "24"}, ubuntu("25.04"), false},
		{"bare excludes a longer number", map[string]string{"ubuntu": "2"}, ubuntu("24.04"), false},
		{"range inside", map[string]string{"macos": ">=13, <15"}, mac("14.7.1"), true},
		{"range above", map[string]string{"macos": ">=13, <15"}, mac("15.0"), false},
		{"other system is not limited", map[string]string{"macos": ">=14"}, ubuntu("22.04"), true},
		{"other distribution", map[string]string{"ubuntu": ">=22"}, Host{Platform: "linux/amd64", OS: "debian", Version: "24"}, false},
		{"unknown version", map[string]string{"macos": ">=14"}, mac(""), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := Version{Source: "apt", OS: tt.os}.Unsupported(tt.host)
			if (got == "") != tt.ok {
				t.Fatalf("Unsupported = %q, want ok %v", got, tt.ok)
			}
		})
	}
}

func TestRecommendedFor(t *testing.T) {
	t.Parallel()
	limit := func(c string) Version { return Version{Source: "apt", OS: map[string]string{"ubuntu": c}} }
	revoked := Version{Source: "apt", Revoked: true}
	s := Software{Name: "tool", Recommended: "10.0", Versions: map[string]Version{
		"11.0": {Source: "apt"}, "10.0": limit(">=24.04"), "9.5": revoked, "9.0": limit(">=22.04"), "8.0": limit(">=22.04"),
	}}
	for _, tt := range []struct {
		host, want string
		ok         bool
	}{
		{"24.04", "10.0", true},
		{"22.04", "9.0", true}, // not 11.0 (newer), 9.5 (revoked) or 8.0 (older)
		{"20.04", "10.0", false},
	} {
		got, ok := s.RecommendedFor(Host{Platform: "linux/amd64", OS: "ubuntu", Version: tt.host})
		if got != tt.want || ok != tt.ok {
			t.Errorf("on %s = %q, %v; want %q, %v", tt.host, got, ok, tt.want, tt.ok)
		}
	}
}

func TestValidate_OSLimits(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct{ key, limit, want string }{
		{"ubuntu", ">=24.04, <26", ""},
		{"windows", ">=10", "unknown system"},
		{"ubuntu", "noble", "must be a version"},
		{"ubuntu", ">24.04", "must be a version"},
		{"ubuntu", "", "must be a version"},
	} {
		s := Software{Name: "tool", Kind: "cli", Recommended: "1", Versions: map[string]Version{
			"1": {Source: "brew", Formula: "tool", OS: map[string]string{tt.key: tt.limit}},
		}}
		errs := Validate(s)
		if tt.want == "" && len(errs) != 0 {
			t.Errorf("%s %q: %v", tt.key, tt.limit, errs)
		}
		if tt.want != "" && (len(errs) != 1 || !strings.Contains(errs[0].Error(), tt.want)) {
			t.Errorf("%s %q: %v, want one with %q", tt.key, tt.limit, errs, tt.want)
		}
	}
}

func TestRecommendedFor_ArtifactOverride(t *testing.T) {
	t.Parallel()
	const pinned, other = Platform("darwin/arm64"), Platform("linux/amd64")
	version := func(recommended bool) Version {
		return Version{Source: "url", Artifacts: map[Platform]Artifact{pinned: {Recommended: recommended}, other: {}}}
	}
	for _, override := range []string{"1.0", "3.0"} {
		s := Software{Recommended: "2.0", Versions: map[string]Version{}}
		for _, n := range []string{"1.0", "2.0", "3.0"} {
			s.Versions[n] = version(n == override)
		}
		if got, ok := s.RecommendedFor(Host{Platform: pinned}); got != override || !ok {
			t.Errorf("override %s: got %q, %v", override, got, ok)
		}
		if got, ok := s.RecommendedFor(Host{Platform: other}); got != "2.0" || !ok {
			t.Errorf("override %s, other platform: got %q, %v", override, got, ok)
		}
	}
}

func TestValidate_ArtifactRecommended(t *testing.T) {
	t.Parallel()
	const p = Platform("linux/amd64")
	version := func(recommended, revoked bool) Version {
		return Version{Source: "url", Revoked: revoked, Artifacts: map[Platform]Artifact{
			p: {URL: "https://example.com/x", SHA256: testSHA, Format: "deb", Recommended: recommended},
		}}
	}
	for _, tc := range []struct {
		name     string
		old, cur Version
		wantErr  string
	}{
		{"one", version(true, false), version(false, false), ""},
		{"two for a platform", version(true, false), version(true, false), "both recommended for linux/amd64"},
		{"revoked", version(true, true), version(false, false), "is revoked"},
	} {
		s := goodSoftware()
		s.Recommended = "2.0"
		s.Versions = map[string]Version{"1.0": tc.old, "2.0": tc.cur}
		errs := Validate(s)
		if tc.wantErr == "" && len(errs) > 0 || tc.wantErr != "" && !hasErr(errs, tc.wantErr) {
			t.Errorf("%s: errs = %v, want %q", tc.name, errs, tc.wantErr)
		}
	}
}
