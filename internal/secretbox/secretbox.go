// Package secretbox encrypts small secrets for storage with AES-256-GCM under a
// master key that lives outside the database.
package secretbox

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"strings"
)

// version is the first byte of every sealed value, so the format can change
// without guessing how old a row is.
const version = 1

// ErrOpen is returned when a sealed value cannot be opened: wrong master key,
// wrong context, or altered bytes. It deliberately says no more than that.
var ErrOpen = errors.New("secretbox: cannot open sealed value")

type Box struct{ aead cipher.AEAD }

// New returns a box for a 32-byte key.
func New(key []byte) (*Box, error) {
	if len(key) != 32 {
		return nil, errors.New("secretbox: the master key must be 32 bytes")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &Box{aead: aead}, nil
}

// Load builds the box from the master key given either directly (value, from
// the environment) or as a file path. Exactly one must be set. The key is
// base64 of 32 random bytes (openssl rand -base64 32). Errors name the source,
// never the content.
func Load(value, file string) (*Box, error) {
	switch {
	case value != "" && file != "":
		return nil, errors.New("secretbox: set the master key or the master key file, not both")
	case value == "" && file == "":
		return nil, errors.New("secretbox: no master key")
	case file != "":
		data, err := os.ReadFile(file)
		if err != nil {
			return nil, fmt.Errorf("secretbox: read master key file: %w", err)
		}
		value = strings.TrimSpace(string(data))
	}
	key, err := base64.StdEncoding.DecodeString(value)
	if err != nil || len(key) != 32 {
		return nil, errors.New("secretbox: the master key must be base64 of 32 bytes")
	}
	return New(key)
}

// Seal encrypts plain. context is authenticated but not stored: Open succeeds
// only with the same context, which ties a sealed value to its row (a
// ciphertext copied to another user's row does not open there).
func (b *Box) Seal(plain []byte, context string) []byte {
	nonce := make([]byte, b.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		panic("secretbox: secure random source unavailable")
	}
	out := append([]byte{version}, nonce...)
	return b.aead.Seal(out, nonce, plain, []byte(context))
}

// Open decrypts a value produced by Seal with the same key and context.
func (b *Box) Open(sealed []byte, context string) ([]byte, error) {
	n := b.aead.NonceSize()
	if len(sealed) < 1+n || sealed[0] != version {
		return nil, ErrOpen
	}
	plain, err := b.aead.Open(nil, sealed[1:1+n], sealed[1+n:], []byte(context))
	if err != nil {
		return nil, ErrOpen
	}
	return plain, nil
}
