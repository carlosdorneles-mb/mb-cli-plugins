package installer

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"software/internal/catalog"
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

// Update moves installed software to the version recommended for this machine; name "" means
// every installed one. The companions of name that this plugin installed go
// along, but force is only for name: a pinned companion stays pinned. One failure does not stop the others: the results so
// far come back with the joined errors.
func (s *Service) Update(ctx context.Context, name string, force bool) ([]Result, error) {
	if name != "" && !catalog.ValidName(name) {
		return nil, fmt.Errorf("invalid software name %q", name)
	}
	st, err := s.Layout.LoadState()
	if err != nil {
		return nil, err
	}
	names := slices.Sorted(maps.Keys(st.Records))
	if name != "" {
		if _, ok := st.Records[name]; !ok {
			return nil, fmt.Errorf("%s is not installed", name)
		}
		if _, ok := s.Catalog[name]; !ok {
			return nil, fmt.Errorf("%s is not in the catalog", name)
		}
		names = []string{name}
		for _, c := range s.Catalog[name].Companions {
			if _, ok := st.Records[c]; ok {
				names = append(names, c)
			}
		}
	}
	var results []Result
	var errs []error
	for _, n := range names {
		res, err := s.updateOne(ctx, n, st.Records[n], force && (name == "" || n == name))
		if err != nil {
			errs = append(errs, withName(n, err))
			// Every later install would fail the same way.
			if ctx.Err() != nil || errors.Is(err, store.ErrLocked) {
				break
			}
			continue
		}
		results = append(results, res)
	}
	return results, errors.Join(errs...)
}

func (s *Service) updateOne(ctx context.Context, name string, rec store.Record, force bool) (Result, error) {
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
	if _, ok := sw.RecommendedFor(s.CurrentHost()); !ok && !revoked {
		return Result{Name: name, Version: rec.Version, Skipped: true, Reason: "no version for this machine"}, nil
	}
	res, err := s.Install(ctx, Request{Name: name, Force: force})
	if err != nil {
		return res, err
	}
	res.From = rec.Version
	if revoked {
		res.Reason = joinNotes(rec.Version+" was revoked", res.Reason)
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
