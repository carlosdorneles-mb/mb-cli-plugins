package installer

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
)

// Check reports why req could not be installed, as far as the catalog tells,
// before anything else is installed because of it.
func (s *Service) Check(req Request) error {
	_, err := s.plan(req)
	return err
}

// CommandPath finds a command of name or of its companions. The link this
// plugin made comes first: the PATH may lead to another copy, or not have
// ~/.local/bin at all.
func (s *Service) CommandPath(name, command string) (string, error) {
	st, err := s.Layout.LoadState()
	if err != nil {
		return "", err
	}
	for _, n := range append([]string{name}, s.Catalog[name].AllCompanions()...) {
		for _, l := range st.Records[n].Links {
			if filepath.Base(l) == command {
				return l, nil
			}
		}
	}
	if filepath.IsAbs(command) {
		if _, err := os.Stat(command); err != nil {
			return "", err
		}
		return command, nil
	}
	look := s.LookPath
	if look == nil {
		look = exec.LookPath
	}
	path, err := look(command)
	if err != nil {
		return "", fmt.Errorf("command %s not found", command)
	}
	return path, nil
}
