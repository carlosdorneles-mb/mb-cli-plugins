// Package seal encrypts the secrets of a vault file. One key, kept in the vault of
// the system, opens all of them. No error here carries a value.
package seal

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"strings"

	"vault/internal/vault"
)

const keySize = 32 // AES-256

var (
	// ErrOtherKey is a value encrypted with a key that is not the one of now.
	ErrOtherKey = errors.New("encrypted with another key")
	// ErrDamaged is a value that was changed, or that was encrypted for another variable or vault.
	ErrDamaged = errors.New("the encrypted value was changed, or copied from another variable or vault")
)

// Key encrypts and decrypts values.
type Key struct {
	id   string
	aead cipher.AEAD
}

func newKey(raw []byte) (Key, error) {
	if len(raw) != keySize {
		return Key{}, errors.New("the key in the vault of the system is not one of this plugin")
	}
	block, err := aes.NewCipher(raw)
	if err != nil {
		return Key{}, err
	}
	aead, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return Key{}, err
	}
	sum := sha256.Sum256(append([]byte("mb vault key id\x00"), raw...))
	return Key{hex.EncodeToString(sum[:4]), aead}, nil
}

// place is authenticated with the value, so that it opens nowhere else. The
// project stays out of it: its folder may change.
func place(kind, name, variable string) []byte {
	return []byte(strings.Join([]string{kind, name, variable}, "\x00"))
}

// Seal encrypts the value of a variable; kind is the type of the vault.
func (k Key) Seal(kind, name, variable, value string) string {
	sealed := k.aead.Seal(nil, nil, []byte(value), place(kind, name, variable))
	return vault.SealedPrefix + k.id + ":" + base64.RawURLEncoding.EncodeToString(sealed)
}

// Open returns the value that Seal got.
func (k Key) Open(kind, name, variable, sealed string) (string, error) {
	id, text, _ := strings.Cut(strings.TrimPrefix(sealed, vault.SealedPrefix), ":")
	data, err := base64.RawURLEncoding.Strict().DecodeString(text)
	if err != nil {
		return "", ErrDamaged
	}
	if id != k.id {
		return "", ErrOtherKey
	}
	value, err := k.aead.Open(nil, nil, data, place(kind, name, variable))
	if err != nil {
		return "", ErrDamaged
	}
	return string(value), nil
}

func randomKey() []byte {
	raw := make([]byte, keySize)
	_, _ = rand.Read(raw) // never fails
	return raw
}
