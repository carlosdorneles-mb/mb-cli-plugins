package catalog

import (
	"fmt"
	"slices"
)

// Extras is what a software brings besides itself. A version and an artifact
// may have their own: the most specific one replaces the whole field, and an
// empty one turns it off.
type Extras struct {
	// Companions names other catalog entries that this one works with, offered
	// on install and followed by update and remove. They have none of their own.
	Companions []string `yaml:"companions"`
	// Setup is the commands offered around install, update and remove.
	Setup *Setup `yaml:"setup"`
}

// place is one spot of an entry that may hold extras.
type place struct {
	where string
	Extras
}

// places lists the spots that apply to version on p, the most specific first.
// A version that left the catalog has only the one of the software.
func (s Software) places(version string, p Platform) []place {
	var out []place
	if v, ok := s.Versions[version]; ok {
		if a, ok := v.ArtifactFor(p); ok {
			out = append(out, place{fmt.Sprintf(": version %s: artifact %s", version, p), a.Extras})
		}
		out = append(out, place{": version " + version, v.Extras})
	}
	return append(out, place{"", s.Extras})
}

func (s Software) companionsAt(version string, p Platform) ([]string, string) {
	for _, pl := range s.places(version, p) {
		if pl.Companions != nil {
			return pl.Companions, pl.where
		}
	}
	return nil, ""
}

func (s Software) setupAt(version string, p Platform) (Setup, string) {
	for _, pl := range s.places(version, p) {
		if pl.Setup != nil {
			return *pl.Setup, pl.where
		}
	}
	return Setup{}, ""
}

// CompanionsFor returns the companions of version on p.
func (s Software) CompanionsFor(version string, p Platform) []string {
	names, _ := s.companionsAt(version, p)
	return names
}

// SetupFor returns the setup of version on p.
func (s Software) SetupFor(version string, p Platform) Setup {
	setup, _ := s.setupAt(version, p)
	return setup
}

// everyPlace lists all the spots, applied or not.
func (s Software) everyPlace() []place {
	out := []place{{"", s.Extras}}
	for _, n := range sortedKeys(s.Versions) {
		v := s.Versions[n]
		out = append(out, place{": version " + n, v.Extras})
		for _, p := range sortedKeys(v.Artifacts) {
			out = append(out, place{fmt.Sprintf(": version %s: artifact %s", n, p), v.Artifacts[p].Extras})
		}
	}
	return out
}

// AllCompanions joins the companions of every version and platform.
func (s Software) AllCompanions() []string {
	var names []string
	for _, pl := range s.everyPlace() {
		for _, c := range pl.Companions {
			if !slices.Contains(names, c) {
				names = append(names, c)
			}
		}
	}
	return names
}

func validateExtras(cat map[string]Software, s Software) []error {
	var errs []error
	for _, pl := range s.everyPlace() {
		add := func(format string, a ...any) {
			errs = append(errs, fmt.Errorf("%s%s: "+format, append([]any{s.Name, pl.where}, a...)...))
		}
		seen := map[string]bool{}
		for _, c := range pl.Companions {
			other, ok := cat[c]
			switch {
			case c == s.Name:
				add("a software cannot be its own companion")
			case seen[c]:
				add("companion %q is repeated", c)
			case !ok:
				add("companion %q is not in the catalog", c)
			case other.UpdateOnly:
				add("companion %q is update_only, so it cannot be installed", c)
			case len(other.AllCompanions()) != 0:
				// One level only, so install and remove never walk a chain.
				add("companion %q has companions of its own", c)
			}
			seen[c] = true
		}
		if pl.Setup != nil {
			for _, e := range pl.Setup.shapeErrors() {
				add("%w", e)
			}
		}
	}
	// What a step may run depends on the companions, which may come from
	// another place, so each combination that installs is checked. One setup
	// serves many of them; its problem is told once.
	told := map[string]bool{}
	check := func(version string, plats ...Platform) {
		for _, p := range plats {
			setup, where := s.setupAt(version, p)
			for _, e := range setup.commandErrors(cat, s, s.CompanionsFor(version, p), p) {
				if e = fmt.Errorf("%s%s: %w", s.Name, where, e); !told[e.Error()] {
					told[e.Error()] = true
					errs = append(errs, e)
				}
			}
		}
	}
	for _, n := range sortedKeys(s.Versions) {
		plats := sortedKeys(s.Versions[n].Artifacts)
		if len(plats) == 0 {
			// apt, brew and uv have no artifacts and serve any architecture.
			plats = []Platform{"darwin/arm64", "linux/amd64"}
		}
		check(n, plats...)
	}
	return errs
}
