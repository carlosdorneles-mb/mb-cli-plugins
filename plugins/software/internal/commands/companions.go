package commands

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"software/internal/catalog"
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

// companionsOf looks at the companions of version.
func companionsOf(ctx context.Context, e Env, st store.State, sw catalog.Software, version string) []companion {
	var found []companion
	for _, name := range sw.CompanionsFor(version, e.Svc.CurrentPlatform()) {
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

// versionHere is the version of sw that counts on this machine: the installed
// one or, without it, the one an install would bring.
func versionHere(e Env, st store.State, sw catalog.Software) string {
	if rec, ok := st.Records[sw.Name]; ok {
		return rec.Version
	}
	version, _ := sw.RecommendedFor(e.Svc.CurrentHost())
	return version
}

// companionTo lists the catalog entries that have name as a companion here.
func companionTo(e Env, st store.State, name string) []string {
	var mains []string
	for _, n := range sortedNames(e.Svc.Catalog) {
		sw := e.Svc.Catalog[n]
		if slices.Contains(sw.CompanionsFor(versionHere(e, st, sw), e.Svc.CurrentPlatform()), name) {
			mains = append(mains, n)
		}
	}
	return mains
}

// companionsToInstall returns the absent companions of version the person wants.
// --with-companions takes them all; without it and without anyone to ask, or
// with --yes, none is installed and a warning names them. It leaves out those
// in settled, and adds to it the ones it dealt with.
func companionsToInstall(ctx context.Context, e Env, name, version string, settled map[string]bool) ([]string, error) {
	sw := e.Svc.Catalog[name]
	st, err := e.Svc.Layout.LoadState()
	if err != nil {
		return nil, err
	}
	absent := slices.DeleteFunc(absentNames(companionsOf(ctx, e, st, sw, version)), func(c string) bool { return settled[c] })
	for _, c := range absent {
		settled[c] = true
	}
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

// companionsToRemove returns the companions that came along with name, that no
// other software of this plugin needs, and that the person wants gone too.
// --with-companions takes them all, and --yes alone keeps them, so a script
// never removes more than it named. leaving is all that goes in this removal,
// name included, and settled works as in companionsToInstall.
func companionsToRemove(ctx context.Context, e Env, name string, leaving []string, settled map[string]bool) ([]string, error) {
	st, err := e.Svc.Layout.LoadState()
	if err != nil {
		return nil, err
	}
	if _, installed := st.Records[name]; !installed {
		return nil, nil
	}
	var names []string
	for _, c := range e.Svc.Catalog[name].CompanionsFor(st.Records[name].Version, e.Svc.CurrentPlatform()) {
		rec, installed := st.Records[c]
		needed := slices.ContainsFunc(companionTo(e, st, c), func(main string) bool {
			_, ok := st.Records[main]
			return ok && !slices.Contains(leaving, main)
		})
		switch {
		case !installed || !rec.Companion || needed || settled[c]:
		case rec.Format == "pkg":
			// The plugin cannot uninstall a .pkg, so there is nothing to offer.
			if e.Svc.Log != nil {
				e.Svc.Log("info", c+" stays installed: a .pkg has to be removed by hand")
			}
		default:
			names = append(names, c)
		}
		settled[c] = true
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
