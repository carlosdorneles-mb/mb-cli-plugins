package seal

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"vault/internal/vault"
)

func TestSealOpensOnlyInItsPlace(t *testing.T) {
	t.Parallel()
	key, err := newKey(randomKey())
	if err != nil {
		t.Fatal(err)
	}
	other, _ := newKey(randomKey())
	for _, value := range []string{"zzvalue", "two\nlines\n", "ação", strings.Repeat("x", 5000)} {
		sealed := key.Seal("personal", "dev", "API_TOKEN", value)
		if !vault.IsSealed(sealed) || strings.Contains(sealed, value) {
			t.Fatalf("sealed = %q", sealed)
		}
		if sealed == key.Seal("personal", "dev", "API_TOKEN", value) {
			t.Error("the same value gives the same text")
		}
		if got, err := key.Open("personal", "dev", "API_TOKEN", sealed); err != nil || got != value {
			t.Errorf("open = %q, %v", got, err)
		}
		for _, at := range [][3]string{{"global", "dev", "API_TOKEN"}, {"personal", "prod", "API_TOKEN"}, {"personal", "dev", "OTHER"}} {
			if _, err := key.Open(at[0], at[1], at[2], sealed); !errors.Is(err, ErrDamaged) {
				t.Errorf("open in %q: %v", at, err)
			}
		}
		if _, err := other.Open("personal", "dev", "API_TOKEN", sealed); !errors.Is(err, ErrOtherKey) {
			t.Errorf("open with another key: %v", err)
		}
		flipped := []byte(sealed)
		if i := len(flipped) / 2; flipped[i] == 'A' {
			flipped[i] = 'B'
		} else {
			flipped[i] = 'A'
		}
		for _, bad := range []string{string(flipped), sealed[:len(sealed)-4], vault.SealedPrefix, vault.SealedPrefix + key.id + ":", sealed + "!"} {
			if got, err := key.Open("personal", "dev", "API_TOKEN", bad); err == nil || got != "" {
				t.Errorf("open of a changed value = %q, %v", got, err)
			}
		}
	}
}

type memory struct {
	mu           sync.Mutex
	value        string
	sets         int
	getErr, sErr error
}

func (m *memory) keys(dir string) Keys {
	return Keys{Dir: dir,
		Get: func(context.Context) (string, bool, error) {
			m.mu.Lock()
			defer m.mu.Unlock()
			return m.value, m.value != "" && m.getErr == nil, m.getErr
		},
		Set: func(_ context.Context, v string) error {
			m.mu.Lock()
			defer m.mu.Unlock()
			if m.sErr != nil {
				return m.sErr
			}
			m.value = v
			m.sets++
			return nil
		}}
}

func TestEnsure(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	m := &memory{}
	k := m.keys(filepath.Join(t.TempDir(), "data"))
	if _, err := k.Key(ctx); !errors.Is(err, ErrNoKey) {
		t.Errorf("no key: %v", err)
	}

	// Two commands at once must not create two keys.
	ids := make([]string, 8)
	var wg sync.WaitGroup
	for i := range ids {
		wg.Go(func() {
			key, err := k.Ensure(ctx, false)
			if err != nil {
				t.Error(err)
			}
			ids[i] = key.id
		})
	}
	wg.Wait()
	for _, id := range ids {
		if id != ids[0] || m.sets != 1 {
			t.Fatalf("ids %q, %d keys written", ids, m.sets)
		}
	}
	if data, err := os.ReadFile(k.idPath()); err != nil || strings.TrimSpace(string(data)) != ids[0] || strings.Contains(string(data), m.value) {
		t.Errorf("id file = %q, %v", data, err)
	}

	// Locked is not lost, even when the person already said yes to a new key.
	kept := m.value
	locked := errors.New("locked")
	m.getErr = locked
	for _, replace := range []bool{false, true} {
		if _, err := k.Ensure(ctx, replace); !errors.Is(err, locked) {
			t.Errorf("locked: %v", err)
		}
	}
	m.getErr = nil
	if key, err := k.Ensure(ctx, true); err != nil || key.id != ids[0] || m.value != kept {
		t.Errorf("a key that exists was replaced: %v", err)
	}

	m.value = ""
	if _, err := k.Ensure(ctx, false); !errors.Is(err, ErrKeyLost) {
		t.Errorf("lost: %v", err)
	}
	key, err := k.Ensure(ctx, true)
	if err != nil || key.id == ids[0] {
		t.Errorf("replaced: %v", err)
	}

	// A new installation finds the key that a purge left.
	again, err := m.keys(filepath.Join(t.TempDir(), "data")).Ensure(ctx, false)
	if err != nil || again.id != key.id {
		t.Errorf("after a purge: %v", err)
	}

	m.value = "not a key"
	if _, err := k.Ensure(ctx, true); err == nil || strings.Contains(err.Error(), m.value) || m.value != "not a key" {
		t.Errorf("something else in its place: %v", err)
	}
	m.value, m.sErr = "", locked
	if _, err := m.keys(filepath.Join(t.TempDir(), "data")).Ensure(ctx, false); !errors.Is(err, locked) {
		t.Errorf("cannot be kept: %v", err)
	}
}
