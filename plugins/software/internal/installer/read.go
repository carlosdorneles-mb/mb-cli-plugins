package installer

import "software/internal/catalog"

// CurrentHost is the machine versions are checked against.
func (s *Service) CurrentHost() catalog.Host {
	return catalog.Host{Platform: s.CurrentPlatform(), OS: s.OS, Version: s.OSVersion}
}

// CurrentPlatform returns Platform, defaulting to the running one like the
// install path does.
func (s *Service) CurrentPlatform() catalog.Platform {
	if s.Platform == "" {
		return catalog.Current()
	}
	return s.Platform
}
