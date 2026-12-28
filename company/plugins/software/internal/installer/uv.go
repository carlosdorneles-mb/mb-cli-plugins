package installer

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path"
	"path/filepath"
	"strings"

	"software/internal/catalog"
	"software/internal/verify"
)

// planUV gives a PyPI package the plan of a download: uv builds a virtual
// environment in staging instead, and each bin is a script in its bin folder.
func planUV(name, version string, ver catalog.Version) (plan, error) {
	if !catalog.ValidPyPIName(ver.Package) {
		return plan{}, fmt.Errorf("%s %s: invalid PyPI package name %q", name, version, ver.Package)
	}
	// The version joins the package as "<package>==<version>", one uv
	// argument; anything that would widen the requirement is refused.
	if !catalog.ValidVersion(version) || strings.ContainsAny(version, "=<>!~,; ") {
		return plan{}, fmt.Errorf("%s: invalid version %q", name, version)
	}
	bins := make([]string, 0, len(ver.Bin))
	for _, b := range ver.Bin {
		if b == "" || b != path.Base(b) || b == "." || b == ".." {
			return plan{}, fmt.Errorf("%s %s: bin %q must be a plain command name", name, version, b)
		}
		bins = append(bins, "venv/bin/"+b)
	}
	art := catalog.Artifact{Format: "uv", Bin: bins}
	return finishPlan(name, version, ver, art)
}

// stageUV builds the environment in Opt/<name>/.staging-* with the uv on
// PATH or, when ~/.local/bin is not there yet, the one this plugin linked. It returns the staging path, which the caller removes on failure.
func (s *Service) stageUV(ctx context.Context, name string, p plan, optName string) (string, error) {
	look := s.LookPath
	if look == nil {
		look = exec.LookPath
	}
	uv, err := look("uv")
	if err != nil {
		uv, err = s.CommandPath("uv", "uv")
	}
	if err != nil {
		return "", fmt.Errorf("%s needs uv; install it first (mb software install uv)", name)
	}
	if s.Runner == nil {
		return "", errors.New("no command runner to run uv")
	}
	staging, err := newStaging(optName)
	if err != nil {
		return staging, err
	}
	venv := filepath.Join(staging, "venv")
	spec := p.ver.Package + "==" + p.version
	s.step(name, "Installing", p.version, "package", spec)
	// --no-config: a uv.toml or pyproject.toml around must not change the
	// index the package comes from. --relocatable: the environment is renamed
	// from staging into place, and its scripts find Python next to themselves.
	// --managed-python: the system Python may be too old for the package, and
	// a system upgrade could replace it under the environment.
	steps := [][]string{
		{"venv", "--no-config", "--quiet", "--managed-python", "--relocatable", venv},
		{"pip", "install", "--no-config", "--quiet", "--python", venv, spec},
	}
	for _, args := range steps {
		if _, err := s.Runner.Run(ctx, verify.Cmd{Dir: staging, Name: uv, Args: args}); err != nil {
			if ctx.Err() != nil {
				return staging, ctx.Err()
			}
			return staging, fmt.Errorf("%s %s: uv %s: %w", name, p.version, args[0], err)
		}
	}
	return staging, s.checkStaging(ctx, name, p, staging, "")
}
