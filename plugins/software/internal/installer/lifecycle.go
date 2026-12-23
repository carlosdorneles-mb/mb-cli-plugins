package installer

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"software/internal/catalog"
	"software/internal/mbkit"
	"software/internal/store"
)

// keepVersion finishes a repeat install of the installed version. An explicit
// --version pins it; a plain install leaves the pin as it was, so running
// install again never drops a pin without saying so.
func (s *Service) keepVersion(st store.State, prev store.Record, req Request, res Result) (Result, error) {
	if !req.Pin || prev.Pinned {
		return res, nil
	}
	prev.Pinned = true
	st.Records[req.Name] = prev
	if err := s.Layout.SaveState(st); err != nil {
		return res, fmt.Errorf("save state: %w", err)
	}
	res.Reason = "now pinned"
	return res, nil
}

// pinNote names the one pin change a person may not expect: an install
// without --version over a pinned record records it unpinned.
func pinNote(prev store.Record, had bool, req Request) string {
	if had && prev.Pinned && !req.Pin {
		return "unpinned"
	}
	return ""
}

// isCompanion keeps how the software first came in: an update of it is not the
// person asking for it.
func isCompanion(prev store.Record, had bool, req Request) bool {
	if had {
		return prev.Companion
	}
	return req.Companion
}

// systemRecordError refuses a user-scope install over a system one: the new
// record would drop the package name, and the system package could then no
// longer be removed through the plugin.
func systemRecordError(name string) error {
	return fmt.Errorf("%s is installed system-wide; remove it first (mb software remove %s)", name, name)
}

// UpdateHooks run around each software that moves to another version. An error
// of Before leaves that software as it was. TakeOver is the system package,
// installed outside this plugin, that the update of one name starts from.
type UpdateHooks struct {
	Before, After func(name, version string) error
	// Leave keeps a software as it is, before anything runs for it: skipped
	// when it gives a reason, failed when it gives an error. Nil leaves none.
	Leave func(name string) (reason string, err error)
	// Done gets each result as soon as it is final. With an error, res.Changed
	// says the software did move and only its setup failed.
	Done     func(name string, res Result, err error)
	TakeOver SystemPackage
}

// SystemPackage is an installed Debian package.
type SystemPackage struct{ Name, Version string }

// Adopt records pkg, installed outside this plugin, as name. It touches only
// the state file, so it needs no sudo, and a remove leaves the package in
// place. The record of one that is not behind the catalog takes the catalog
// version, as when apt moves a package past it, but a revoked version is kept
// as it is, or nothing would replace it.
func (s *Service) Adopt(name string, pkg SystemPackage, behind bool) (Result, error) {
	res := Result{Name: name, Version: pkg.Version}
	target, ok := s.Catalog[name].RecommendedFor(s.CurrentHost())
	version := target
	if behind {
		version = pkg.Version
		if _, v, ok := strings.Cut(version, ":"); ok {
			version = v // the Debian epoch
		}
	}
	if v := s.RevokedVersion(name, pkg.Version); v != "" {
		version = v
	}
	if !ok || !catalog.ValidVersion(version) || !aptPackageRe.MatchString(pkg.Name) {
		return res, fmt.Errorf("%s: cannot manage the package %s", name, oneLine(pkg.Name))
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
	if _, recorded := st.Records[name]; recorded {
		return res, nil
	}
	st.Records[name] = store.Record{
		Name: name, Version: version, Scope: "system", Source: s.Catalog[name].Versions[target].Source,
		Package: pkg.Name, Format: "deb", Preexisting: true,
	}
	delete(st.Released, name)
	if err := s.Layout.SaveState(st); err != nil {
		return res, fmt.Errorf("save state: %w", err)
	}
	res.Adopted, res.Reason = true, "now managed by mb"
	return res, nil
}

// Update moves installed software to the version recommended for this machine; name "" means
// every installed one. The companions of name that this plugin installed go
// along, before it, but force is only for name: a pinned companion stays
// pinned. In an update of everything, one failure does not stop the others: the results so
// far come back with the joined errors.
func (s *Service) Update(ctx context.Context, name string, force bool, hooks UpdateHooks) ([]Result, error) {
	if name != "" && !catalog.ValidName(name) {
		return nil, fmt.Errorf("invalid software name %q", name)
	}
	st, err := s.Layout.LoadState()
	if err != nil {
		return nil, err
	}
	names := slices.Sorted(maps.Keys(st.Records))
	if name != "" {
		if _, ok := st.Records[name]; !ok && hooks.TakeOver.Name != "" {
			// In memory only: the install records it once it is done.
			st.Records[name] = store.Record{Name: name, Version: hooks.TakeOver.Version}
		} else if !ok {
			return nil, fmt.Errorf("%s is not installed", name)
		}
		if _, ok := s.Catalog[name]; !ok {
			return nil, fmt.Errorf("%s is not in the catalog", name)
		}
		names = nil
		for _, c := range s.Catalog[name].CompanionsFor(s.UpdateTarget(name, st.Records[name], force), s.CurrentPlatform()) {
			if _, ok := st.Records[c]; ok {
				names = append(names, c)
			}
		}
		names = append(names, name)
	}
	var results []Result
	var errs []error
	for _, n := range names {
		req := Request{Name: n, Force: force && (name == "" || n == name)}
		if n == name {
			req.TakeOver = hooks.TakeOver.Name
		}
		rec, _ := s.Live(ctx, st.Records[n])
		res, err := s.updateOne(ctx, req, rec, hooks)
		// A failed setup comes after the update, which is still reported.
		if err == nil || res.Changed {
			results = append(results, res)
		}
		if err != nil {
			err = withName(n, err)
			errs = append(errs, err)
		}
		if hooks.Done != nil {
			hooks.Done(n, res, err)
		}
		if err != nil {
			// Every later install would fail the same way, and name counts on
			// its companions.
			if name != "" || errors.Is(err, mbkit.ErrCanceled) || ctx.Err() != nil || errors.Is(err, store.ErrLocked) {
				break
			}
		}
	}
	return results, errors.Join(errs...)
}

// UpdateTarget is the version name ends at: the recommended one, unless the pin
// or this machine keeps the installed one.
func (s *Service) UpdateTarget(name string, rec store.Record, force bool) string {
	sw := s.Catalog[name]
	target, ok := sw.RecommendedFor(s.CurrentHost())
	if !ok || rec.Pinned && !force && !sw.Versions[rec.Version].Revoked {
		return rec.Version
	}
	return target
}

func (s *Service) updateOne(ctx context.Context, req Request, rec store.Record, hooks UpdateHooks) (Result, error) {
	name, force := req.Name, req.Force
	sw, ok := s.Catalog[name]
	if !ok {
		return Result{Name: name, Version: rec.Version, Skipped: true, Reason: "not in catalog"}, nil
	}
	// A revoked version was pulled for safety, which outweighs the pin.
	revoked := sw.Versions[rec.Version].Revoked
	if rec.Pinned && !force && !revoked {
		return Result{Name: name, Version: rec.Version, Skipped: true, Reason: "pinned to " + rec.Version}, nil
	}
	// Nothing newer runs here, which is no failure of the update; a revoked
	// version still goes on to the error, since it must not go unnoticed.
	target, ok := sw.RecommendedFor(s.CurrentHost())
	if !ok && !revoked {
		return Result{Name: name, Version: rec.Version, Skipped: true, Reason: "no version for this machine"}, nil
	}
	if hooks.Leave != nil {
		if reason, err := hooks.Leave(name); err != nil {
			return Result{}, err
		} else if reason != "" {
			return Result{Name: name, Version: rec.Version, Skipped: true, Reason: reason}, nil
		}
	}
	moves := ok && target != rec.Version
	if moves && hooks.Before != nil {
		if err := hooks.Before(name, target); err != nil {
			return Result{}, err
		}
	}
	res, err := s.Install(ctx, req)
	if err != nil {
		return res, err
	}
	res.From = rec.Version
	if revoked {
		res.Reason = joinNotes(rec.Version+" was revoked", res.Reason)
	}
	if moves && res.Changed && hooks.After != nil {
		return res, hooks.After(name, target)
	}
	return res, nil
}

func joinNotes(notes ...string) string {
	return strings.Join(slices.DeleteFunc(notes, func(n string) bool { return n == "" }), ", ")
}

// withName makes each failure of an update of everything say which software
// it is about; most install errors already start with the name.
func withName(name string, err error) error {
	if msg := err.Error(); strings.HasPrefix(msg, name+" ") || strings.HasPrefix(msg, name+":") {
		return err
	}
	return fmt.Errorf("%s: %w", name, err)
}
