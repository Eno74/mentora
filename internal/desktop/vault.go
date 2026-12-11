// Package desktop is what the Mentora desktop app (cmd/mentora) adds to the
// study service: secrets in the operating system's credential store and an
// optional copy of the app's data in the user's Google Drive.
package desktop

import (
	"errors"

	"github.com/zalando/go-keyring"

	"harness/internal/study"
)

// Keyring keeps secrets in the operating system's credential store under one
// service name: on Windows the Credential Manager, where each secret shows up
// as a generic credential "<Service>:<name>".
type Keyring struct{ Service string }

var _ study.KeyVault = Keyring{}

func (k Keyring) Put(name, secret string) error { return keyring.Set(k.Service, name, secret) }

func (k Keyring) Get(name string) (string, error) {
	secret, err := keyring.Get(k.Service, name)
	if errors.Is(err, keyring.ErrNotFound) {
		return "", study.ErrNoSecret
	}
	return secret, err
}

func (k Keyring) Delete(name string) error {
	if err := keyring.Delete(k.Service, name); err != nil && !errors.Is(err, keyring.ErrNotFound) {
		return err
	}
	return nil
}
