package commands

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"vault/internal/store"
	"vault/internal/vault"
)

// parallel runs the same command many times at once, as a script with & does.
func (f *fixture) parallel(run handler, args func(i int) []string) []error {
	env := f.env
	env.Log = func(string, string, ...string) {}
	errs := make([]error, 12)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range errs {
		wg.Go(func() {
			<-start
			errs[i] = run(context.Background(), env, args(i))
		})
	}
	close(start)
	wg.Wait()
	return errs
}

func TestParallelWritesKeepEveryVariable(t *testing.T) {
	t.Parallel()
	for _, typ := range allTypes {
		f := setup(t)
		f.write(t, typ, "dev", "env: {}\n")
		if typ == store.Team {
			f.approve(t, "dev")
		}
		count := func(want int) {
			t.Helper()
			file, err := vault.Parse([]byte(f.read(t, typ, "dev")))
			if err != nil || len(file.Vars) != want {
				t.Errorf("%s: %d variables, %v; want %d", typ, len(file.Vars), err, want)
			}
			if typ == store.Team && !f.approved(t, "dev") {
				t.Error("what the person wrote is not approved")
			}
		}
		for i, err := range f.parallel(Set, func(i int) []string { return []string{"dev", fmt.Sprintf("V%d", i), "x"} }) {
			if err != nil {
				t.Errorf("%s: set %d: %v", typ, i, err)
			}
		}
		count(12)
		for i, err := range f.parallel(Unset, func(i int) []string { return []string{"dev", fmt.Sprintf("V%d", i)} }) {
			if err != nil {
				t.Errorf("%s: unset %d: %v", typ, i, err)
			}
		}
		count(0)

		// A lock is not a vault, and the repository has nothing but the vault.
		if names, err := f.env.Store.Names(); err != nil || len(names) != 1 {
			t.Errorf("%s: names = %v, %v", typ, names, err)
		}
		if entries, _ := os.ReadDir(filepath.Dir(f.env.Store.Path(store.Team, "dev"))); typ == store.Team && len(entries) != 1 {
			t.Errorf("the team folder has %v", entries)
		}
	}
}

func TestParallelNewCreatesOnce(t *testing.T) {
	t.Parallel()
	for _, typ := range allTypes {
		f := setup(t)
		f.vars["MB_FLAG_TYPE"] = string(typ)
		created := 0
		for _, err := range f.parallel(New, func(int) []string { return []string{"dev"} }) {
			if err == nil {
				created++
			} else if !strings.Contains(err.Error(), "already exists") {
				t.Errorf("%s: %v", typ, err)
			}
		}
		if created != 1 {
			t.Errorf("%s: created %d times", typ, created)
		}
	}
}

// Another command that writes while a question is open does not wait for the
// answer, and the answer does not undo what it wrote.
func TestQuestionsLeaveTheVaultFree(t *testing.T) {
	t.Parallel()
	meanwhile := func(f *fixture, do func(context.Context, Env) error) {
		f.env.Confirm = func(context.Context, string) error {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			env := f.env
			env.Confirm = func(context.Context, string) error { return nil }
			env.Getenv = func(name string) string { return map[string]string{"MB_FLAG_TYPE": "team"}[name] }
			return do(ctx, env)
		}
	}

	f := setup(t)
	path := filepath.Join(t.TempDir(), "x.env")
	if err := os.WriteFile(path, []byte("API_TOKEN="+typed+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	f.vars["MB_FLAG_TYPE"], f.vars["MB_FLAG_FROM_FILE"] = "team", path
	meanwhile(f, func(ctx context.Context, e Env) error { return New(ctx, e, []string{"dev"}) })
	f.refused(t, New, []string{"dev"}, "already exists")
	if got := f.read(t, store.Team, "dev"); got != "env: {}\n" {
		t.Errorf("new replaced a vault made meanwhile: %q", got)
	}

	f = setup(t)
	f.write(t, store.Team, "dev", "env: {}\n")
	f.env.Password = func(context.Context, string) (string, error) { return typed, nil }
	meanwhile(f, func(ctx context.Context, e Env) error { return Set(ctx, e, []string{"dev", "OTHER", "1"}) })
	f.ok(t, Set, "dev", "API_TOKEN")
	if f.value(t, store.Team, "dev", "OTHER") != "1" || f.value(t, store.Team, "dev", "API_TOKEN") != typed {
		t.Errorf("set lost a variable:\n%s", f.read(t, store.Team, "dev"))
	}

	meanwhile(f, func(ctx context.Context, e Env) error { return Remove(ctx, e, []string{"dev"}) })
	f.refused(t, Set, []string{"dev", "API_TOKEN"}, "removed", "again")
	if f.exists(store.Team, "dev") {
		t.Error("set created a removed vault")
	}
}

// The default of the project falls with its vault, whichever type it is.
func TestRemoveWhileUsed(t *testing.T) {
	t.Parallel()
	for range 200 {
		f := setup(t)
		f.write(t, store.Global, "dev", "env: {}\n")
		env := f.env
		env.Log = func(string, string, ...string) {}
		var wg sync.WaitGroup
		wg.Go(func() { _ = Use(context.Background(), env, []string{"dev"}) })
		wg.Go(func() {
			if err := Remove(context.Background(), env, []string{"dev"}); err != nil {
				t.Error(err)
			}
		})
		wg.Wait()
		if def, err := f.env.Store.Default(); err != nil || def != "" {
			t.Fatalf("default = %q, %v after its vault was removed", def, err)
		}
	}
}

// A writer that never ends must not make a canceled command wait.
func TestCanceledWhileTheVaultIsBusy(t *testing.T) {
	t.Parallel()
	for _, typ := range allTypes {
		f := setup(t)
		f.vars["MB_FLAG_TYPE"] = string(typ)
		f.write(t, typ, "dev", "env:\n  A: \"1\"\n")
		unlock, err := f.env.Store.Lock(context.Background(), typ)
		if err != nil {
			t.Fatal(err)
		}
		runs := map[string]func(context.Context) error{
			"set":    func(ctx context.Context) error { return Set(ctx, f.env, []string{"dev", "A", "2"}) },
			"unset":  func(ctx context.Context) error { return Unset(ctx, f.env, []string{"dev", "A"}) },
			"new":    func(ctx context.Context) error { return New(ctx, f.env, []string{"other"}) },
			"remove": func(ctx context.Context) error { return Remove(ctx, f.env, []string{"dev"}) },
		}
		if typ != store.Global {
			runs["use"] = func(ctx context.Context) error { return Use(ctx, f.env, []string{"dev"}) }
		}
		for name, run := range runs {
			ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
			if err := run(ctx); !errors.Is(err, context.DeadlineExceeded) {
				t.Errorf("%s: %s with the vault busy: %v", typ, name, err)
			}
			cancel()
		}
		if f.value(t, typ, "dev", "A") != "1" || f.exists(typ, "other") {
			t.Errorf("%s: something was written", typ)
		}
		unlock()
		f.ok(t, Set, "dev", "A", "2")

		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if err := Unset(ctx, f.env, []string{"dev", "A"}); !errors.Is(err, context.Canceled) || f.value(t, typ, "dev", "A") != "2" {
			t.Errorf("%s: canceled with the vault free: %v", typ, err)
		}
	}
}
