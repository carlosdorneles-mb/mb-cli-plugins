package catalog

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Host is the system a version is checked against. OS is the key the catalog
// uses ("ubuntu", "macos") or another distribution's ID; Version is "" when it
// could not be read.
type Host struct {
	Platform    Platform
	OS, Version string
}

// osGOOS maps each key allowed under os to its GOOS.
var osGOOS = map[string]string{"ubuntu": "linux", "macos": "darwin"}

var osTermRe = regexp.MustCompile(`^(>=|<)?\s*([0-9]+(\.[0-9]+)*)$`)

// Unsupported says why v does not run on h, or "" when it does. The text
// follows a version name in messages, as in "2.0 requires ubuntu >=24.04".
func (v Version) Unsupported(h Host) string {
	// apt, brew and uv declare no artifacts, so only download sources can lack
	// one for the platform.
	if (v.Source == "github" || v.Source == "url") && len(v.Artifacts) > 0 {
		if _, ok := v.ArtifactFor(h.Platform); !ok {
			return fmt.Sprintf("has no download for %s", h.Platform)
		}
	}
	return v.osProblem(h)
}

// osProblem checks only the keys of the host's own GOOS: a macos limit says
// nothing about Linux, but an ubuntu limit rules out the other distributions.
func (v Version) osProblem(h Host) string {
	goos, _, _ := strings.Cut(string(h.Platform), "/")
	var limits []string
	for _, name := range sortedKeys(v.OS) {
		if osGOOS[name] != goos {
			continue
		}
		if name == h.OS && matchesOS(v.OS[name], h.Version) {
			return ""
		}
		limits = append(limits, name+" "+v.OS[name])
	}
	if len(limits) == 0 {
		return ""
	}
	return "requires " + strings.Join(limits, " or ")
}

// matchesOS reports whether version meets every comma-separated term. A bare
// number matches by component, so "24" covers 24.04 and 24.10. An unreadable
// version matches nothing: a limit must not be passed by default.
func matchesOS(constraint, version string) bool {
	got, ok := parseNumbers(version)
	if !ok {
		return false
	}
	for _, term := range strings.Split(constraint, ",") {
		m := osTermRe.FindStringSubmatch(strings.TrimSpace(term))
		if m == nil {
			return false
		}
		want, ok := parseNumbers(m[2])
		if !ok {
			return false
		}
		switch m[1] {
		case ">=":
			ok = compareNumbers(got, want) >= 0
		case "<":
			ok = compareNumbers(got, want) < 0
		default:
			ok = compareNumbers(got[:min(len(got), len(want))], want) == 0
		}
		if !ok {
			return false
		}
	}
	return true
}

func parseNumbers(s string) ([]int, bool) {
	var out []int
	for _, p := range strings.Split(s, ".") {
		n, err := strconv.Atoi(p)
		if err != nil {
			return nil, false
		}
		out = append(out, n)
	}
	return out, true
}

// compareNumbers treats a missing component as 0, so 14 equals 14.0.
func compareNumbers(a, b []int) int {
	for i := range max(len(a), len(b)) {
		var x, y int
		if i < len(a) {
			x = a[i]
		}
		if i < len(b) {
			y = b[i]
		}
		if x != y {
			return x - y
		}
	}
	return 0
}

func checkOS(add func(string, ...any), limits map[string]string) {
	for _, name := range sortedKeys(limits) {
		if osGOOS[name] == "" {
			add("os %q: unknown system; use ubuntu or macos", name)
		}
		for _, term := range strings.Split(limits[name], ",") {
			if !osTermRe.MatchString(strings.TrimSpace(term)) {
				add(`os %s: %q must be a version, >=version or <version, separated by commas`, name, limits[name])
				break
			}
		}
	}
}

// recommendedOn is the version the catalog recommends on p: the one whose
// artifact says so, else the software's.
func (s Software) recommendedOn(p Platform) string {
	for n, v := range s.Versions {
		if a, ok := v.ArtifactFor(p); ok && a.Recommended {
			return n
		}
	}
	return s.Recommended
}

// RecommendedFor returns the version install and update use on h: the one
// recommended for its platform or, when it does not run there, the newest older one that
// does. Versions newer than the recommended are never picked, since nobody
// recommended them yet. ok is false when nothing runs on h.
func (s Software) RecommendedFor(h Host) (version string, ok bool) {
	recommended := s.recommendedOn(h.Platform)
	names := make([]string, 0, len(s.Versions))
	for n := range s.Versions {
		if n == recommended || VersionLess(n, recommended) {
			names = append(names, n)
		}
	}
	sort.Slice(names, func(i, j int) bool { return VersionLess(names[j], names[i]) })
	for _, n := range names {
		if v := s.Versions[n]; !v.Revoked && v.Unsupported(h) == "" {
			return n, true
		}
	}
	return recommended, false
}
