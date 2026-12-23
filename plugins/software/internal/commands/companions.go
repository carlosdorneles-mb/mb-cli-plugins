package commands

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"software/internal/catalog"
	"software/internal/installer"
	"software/internal/mbkit"
	"software/internal/store"
)

// companion is a companion of a software as it is on this machine.
type companion struct {
	name string
	state
}

// absent is one that could be installed here and is not, by anyone.
func (c companion) absent() bool { return c.by == "" && c.status != "unavailable" }

func companionsOf(ctx context.Context, e Env, st store.State, sw catalog.Software) []companion {
	var found []companion
	for _, name := range sw.Companions {
		if c, ok := e.Svc.Catalog[name]; ok {
			found = append(found, companion{name, ownState(ctx, e, st, c)})
		}
	}
	return found
}

func absentNames(companions []companion) []string {
	var names []string
	for _, c := range companions {
		if c.absent() {
			names = append(names, c.name)
		}
	}
	return names
}

// companionTo lists the catalog entries that declare name as a companion.
func companionTo(e Env, name string) []string {
	var mains []string
	for _, n := range sortedNames(e.Svc.Catalog) {
		if slices.Contains(e.Svc.Catalog[n].Companions, name) {
			mains = append(mains, n)
		}
	}
	return mains
}

// companionsToInstall returns the absent companions of name the person wants.
// --with-companions takes them all; without it and without anyone to ask, or
// with --yes, none is installed and a warning names them.
func companionsToInstall(ctx context.Context, e Env, name string) ([]string, error) {
	sw := e.Svc.Catalog[name]
	if len(sw.Companions) == 0 {
		return nil, nil
	}
	st, err := e.Svc.Layout.LoadState()
	if err != nil {
		return nil, err
	}
	absent := absentNames(companionsOf(ctx, e, st, sw))
	if len(absent) == 0 || e.Getenv("MB_FLAG_WITH_COMPANIONS") == "1" {
		return absent, nil
	}
	if e.Getenv("MB_FLAG_YES") != "1" {
		err = e.Confirm(ctx, fmt.Sprintf("%s works with %s. Install it too?", name, strings.Join(absent, ", ")))
		switch {
		case err == nil:
			return absent, nil
		case errors.Is(err, mbkit.ErrDeclined):
			return nil, nil
		case !errors.Is(err, mbkit.ErrNoTerminal):
			return nil, err
		}
	}
	warnAbsent(e, name, absent)
	return nil, nil
}

func warnAbsent(e Env, name string, absent []string) {
	if e.Svc.Log == nil {
		return
	}
	for _, c := range absent {
		e.Svc.Log("warn", name+" works with "+c+", which is not installed; run: mb software install "+c)
	}
}

// installCompanions tries every one: a failure in one is no reason to go
// without the others.
func installCompanions(ctx context.Context, e Env, names []string) error {
	var errs []error
	for _, n := range names {
		res, err := e.Svc.Install(ctx, installer.Request{Name: n, Companion: true})
		if err != nil {
			errs = append(errs, fmt.Errorf("companion %s: %w", n, err))
			if ctx.Err() != nil {
				break
			}
			continue
		}
		printResult(e.Out, res)
	}
	return errors.Join(errs...)
}

// companionsToRemove returns the companions that came along with name, that no
// other software of this plugin needs, and that the person wants gone too.
// --with-companions takes them all, and --yes alone keeps them, so a script
// never removes more than it named.
func companionsToRemove(ctx context.Context, e Env, name string) ([]string, error) {
	st, err := e.Svc.Layout.LoadState()
	if err != nil {
		return nil, err
	}
	if _, installed := st.Records[name]; !installed {
		return nil, nil
	}
	var names []string
	for _, c := range e.Svc.Catalog[name].Companions {
		rec, installed := st.Records[c]
		needed := slices.ContainsFunc(companionTo(e, c), func(main string) bool {
			_, ok := st.Records[main]
			return ok && main != name
		})
		switch {
		case !installed || !rec.Companion || needed:
		case rec.Format == "pkg":
			// The plugin cannot uninstall a .pkg, so there is nothing to offer.
			if e.Svc.Log != nil {
				e.Svc.Log("info", c+" stays installed: a .pkg has to be removed by hand")
			}
		default:
			names = append(names, c)
		}
	}
	if len(names) == 0 || e.Getenv("MB_FLAG_WITH_COMPANIONS") == "1" {
		return names, nil
	}
	if e.Getenv("MB_YES") != "1" {
		err := e.Confirm(ctx, fmt.Sprintf("%s was installed along with %s. Remove it too?", strings.Join(names, ", "), name))
		switch {
		case err == nil:
			return names, nil
		case errors.Is(err, mbkit.ErrDeclined):
			return nil, nil
		case !errors.Is(err, mbkit.ErrNoTerminal):
			return nil, err
		}
	}
	if e.Svc.Log != nil {
		for _, c := range names {
			e.Svc.Log("info", c+" stays installed; to remove it, run: mb software remove "+c)
		}
	}
	return nil, nil
}
