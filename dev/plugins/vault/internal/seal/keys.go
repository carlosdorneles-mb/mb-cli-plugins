package seal

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"vault/internal/atomicfile"
)

var (
	// ErrNoKey is a vault of the system that works and has no key.
	ErrNoKey = errors.New("the key is not in the vault of the system")
	// ErrKeyLost is ErrNoKey on a machine that had one: what it encrypted cannot be read.
	ErrKeyLost = fmt.Errorf("%w any more", ErrNoKey)
)

// Keys keeps the key in the vault of the system.
type Keys struct {
	// Dir is the folder of the plugin. It has the id of the key, which is no
	// secret: without it, a key that was lost looks like one that never existed.
	Dir string
	// Get returns ok false only when it is sure that there is no key: another one
	// would then be written over it.
	Get func(ctx context.Context) (value string, ok bool, err error)
	Set func(ctx context.Context, value string) error
}

func (k Keys) idPath() string { return filepath.Join(k.Dir, "key-id") }

// Key returns the key that exists, or ErrNoKey.
func (k Keys) Key(ctx context.Context) (Key, error) {
	text, ok, err := k.Get(ctx)
	if err != nil {
		return Key{}, err
	}
	if !ok {
		return Key{}, ErrNoKey
	}
	raw, err := base64.StdEncoding.DecodeString(text)
	if err != nil {
		raw = nil // the error of the library can say something of the text
	}
	return newKey(raw)
}

// Ensure returns the key and creates the first one. When there was one before it
// is ErrKeyLost, unless replace is true.
func (k Keys) Ensure(ctx context.Context, replace bool) (Key, error) {
	// Held while the system asks to open its vault: another command would only open
	// a second window. The vaults have other locks.
	unlock, err := atomicfile.Lock(ctx, filepath.Join(k.Dir, "key.lock"))
	if err != nil {
		return Key{}, err
	}
	defer unlock()

	before, err := os.ReadFile(k.idPath())
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return Key{}, err
	}
	key, err := k.Key(ctx)
	switch {
	case err == nil:
	case !errors.Is(err, ErrNoKey):
		return Key{}, err
	case len(before) > 0 && !replace:
		return Key{}, ErrKeyLost
	default:
		if err := k.Set(ctx, base64.StdEncoding.EncodeToString(randomKey())); err != nil {
			return Key{}, err
		}
		// Read again: a value encrypted with a key that was not kept is lost.
		if key, err = k.Key(ctx); err != nil {
			return Key{}, err
		}
	}
	if strings.TrimSpace(string(before)) != key.id {
		if err := atomicfile.Write(k.idPath(), []byte(key.id+"\n"), 0o600); err != nil {
			return Key{}, err
		}
	}
	return key, nil
}
