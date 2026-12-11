package desktop

import (
	"errors"
	"testing"

	"harness/internal/study"
)

// The real Windows Credential Manager, under a service name of its own.
func TestKeyringOnWindows(t *testing.T) {
	k := Keyring{Service: "Mentora test " + randomHex()}
	const name = "provider_keys:1:deepseek"
	if _, err := k.Get(name); !errors.Is(err, study.ErrNoSecret) {
		t.Fatalf("Get before Put: %v", err)
	}
	secret := "sk-" + randomHex() + randomHex()
	if err := k.Put(name, secret); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = k.Delete(name) })
	if got, err := k.Get(name); err != nil || got != secret {
		t.Fatalf("Get: %q %v", got, err)
	}
	if err := k.Delete(name); err != nil {
		t.Fatal(err)
	}
	if _, err := k.Get(name); !errors.Is(err, study.ErrNoSecret) {
		t.Fatalf("Get after Delete: %v", err)
	}
	if err := k.Delete(name); err != nil {
		t.Fatalf("a second Delete: %v", err)
	}
}
