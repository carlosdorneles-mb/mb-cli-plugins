package commands

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"software/internal/installer"
	"software/internal/mbkit"
	"software/internal/store"
)

const reasonNoSudo = "needs sudo"

// change is one software that is about to move, with what a person needs to
// decide about it. from is empty for an install and to for a removal.
type change struct {
	name, from, to string
	sudo           bool
}

// printChanges lines up the names and versions of list on stderr.
func printChanges(e Env, title string, list []change) {
	nameWidth, fromWidth := 0, 0
	for _, c := range list {
		nameWidth, fromWidth = max(nameWidth, len(c.name)), max(fromWidth, len(c.from))
	}
	fmt.Fprintln(e.Err, paint(e.ErrColor, ansiBold+ansiYellow, title))
	for _, c := range list {
		// Padded outside the paint: the escapes would count as width.
		line := "  " + paint(e.ErrColor, ansiBold, c.name) + strings.Repeat(" ", nameWidth-len(c.name)+2)
		if c.from != "" {
			line += paint(e.ErrColor, ansiDim, c.from)
		}
		if c.from != "" && c.to != "" {
			line += strings.Repeat(" ", fromWidth-len(c.from)) + " -> "
		}
		if c.to != "" {
			line += paint(e.ErrColor, ansiGreen, c.to)
		}
		fmt.Fprintln(e.Err, line)
	}
	fmt.Fprintln(e.Err)
}

// split separates the changes that need sudo from the others.
func split(changes []change) (sudo, others []change) {
	for _, c := range changes {
		if c.sudo {
			sudo = append(sudo, c)
		} else {
			others = append(others, c)
		}
	}
	return sudo, others
}

// agreeSudo names what needs sudo and asks whether to go on with it. Yes is
// the default, and so is having no one to ask; a no leaves only those out.
// too says that something else goes on either way.
func agreeSudo(ctx context.Context, e Env, verb string, sudo []change, too bool) (bool, error) {
	printChanges(e, "These need sudo:", sudo)
	question := verb + " them"
	if len(sudo) == 1 {
		question = verb + " it"
	}
	if too {
		question += " too"
	}
	switch err := e.ConfirmYes(ctx, question+"?"); {
	case err == nil, errors.Is(err, mbkit.ErrNoTerminal):
		return true, nil
	case errors.Is(err, mbkit.ErrDeclined):
		return false, nil
	default:
		return false, err
	}
}

// openSudo asks for the password now, so that it does not come up in the
// middle of the work. It reports whether sudo can be used.
func openSudo(ctx context.Context, e Env) (bool, error) {
	ok := e.Svc.CanSudo != nil && e.Svc.CanSudo(ctx)
	return ok, ctx.Err()
}

// sudoForUpdate settles sudo for an update of everything: which of changes the
// person leaves out, and the password for the rest and for the packages from
// outside, already agreed on. leave is the update hook that keeps the answer.
func sudoForUpdate(ctx context.Context, e Env, changes []change, outside []string) (leave func(string) (string, error), err error) {
	sudo, others := split(changes)
	agreed, granted := len(sudo) > 0, true
	if agreed {
		if agreed, err = agreeSudo(ctx, e, "Update", sudo, len(outside)+len(others) > 0); err != nil {
			return nil, err
		}
	}
	if agreed || len(outside) > 0 {
		if granted, err = openSudo(ctx, e); err != nil {
			return nil, err
		}
	}
	return func(name string) (string, error) {
		needs := slices.ContainsFunc(sudo, func(c change) bool { return c.name == name })
		switch {
		case needs && !agreed:
			return reasonNoSudo, nil
		case !granted && (needs || slices.Contains(outside, name)):
			return "", installer.NeedsAdmin(name)
		}
		return "", nil
	}, nil
}

// sudoForInstall marks the jobs that need sudo and, when ask is set and others
// do not need it, lets the person skip them. What works with a skipped
// companion goes in without it. It reports whether the rest needs sudo.
func sudoForInstall(ctx context.Context, e Env, jobs []job, ask bool) (bool, error) {
	var changes []change
	for i, j := range jobs {
		if j.err == nil {
			jobs[i].sudo = e.Svc.NeedsSudo(ctx, j.req)
			changes = append(changes, change{name: j.req.Name, to: targetOf(e, j.req), sudo: jobs[i].sudo})
		}
	}
	sudo, others := split(changes)
	if !ask || len(sudo) == 0 || len(others) == 0 {
		return len(sudo) > 0, nil
	}
	if agreed, err := agreeSudo(ctx, e, "Install", sudo, true); err != nil || agreed {
		return agreed, err
	}
	skipped := func(name string) bool {
		return slices.ContainsFunc(sudo, func(c change) bool { return c.name == name })
	}
	for i, j := range jobs {
		if jobs[i].skip = j.sudo; j.sudo {
			continue
		}
		var absent, needs []string
		for _, c := range j.needs {
			if skipped(c) {
				absent = append(absent, c)
			} else {
				needs = append(needs, c)
			}
		}
		jobs[i].needs = needs
		warnAbsent(e, j.req.Name, absent)
	}
	return false, nil
}

// removalNeedsSudo reports whether removing rec runs dpkg: a package that was
// already there is only forgotten, and a .pkg is refused.
func removalNeedsSudo(rec store.Record) bool {
	return rec.Scope == "system" && !rec.Preexisting && rec.Format == "deb"
}
