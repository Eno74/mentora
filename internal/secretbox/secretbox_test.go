package secretbox

import (
	"bytes"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func key(fill byte) []byte { return bytes.Repeat([]byte{fill}, 32) }

func mustNew(t *testing.T, k []byte) *Box {
	t.Helper()
	b, err := New(k)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestSealedValueOpensOnlyWithTheSameKeyAndContext(t *testing.T) {
	const secret = "sk-live-0123456789abcdefghijklmnop"
	box := mustNew(t, key(1))
	sealed := box.Seal([]byte(secret), "provider_keys:7:deepseek")
	if bytes.Contains(sealed, []byte(secret)) || bytes.Contains(sealed, []byte(secret[:8])) {
		t.Fatal("sealed value contains the plaintext")
	}
	if plain, err := box.Open(sealed, "provider_keys:7:deepseek"); err != nil || string(plain) != secret {
		t.Fatalf("open: %q %v", plain, err)
	}
	// Another master key, another user's row, another provider, or changed bytes.
	if _, err := mustNew(t, key(2)).Open(sealed, "provider_keys:7:deepseek"); !errors.Is(err, ErrOpen) {
		t.Errorf("opened with another master key: %v", err)
	}
	for _, context := range []string{"provider_keys:8:deepseek", "provider_keys:7:openai", ""} {
		if _, err := box.Open(sealed, context); !errors.Is(err, ErrOpen) {
			t.Errorf("opened under context %q: %v", context, err)
		}
	}
	for i := range sealed {
		tampered := bytes.Clone(sealed)
		tampered[i] ^= 0x01
		if _, err := box.Open(tampered, "provider_keys:7:deepseek"); !errors.Is(err, ErrOpen) {
			t.Fatalf("opened with byte %d changed: %v", i, err)
		}
	}
	if _, err := box.Open(sealed[:10], "provider_keys:7:deepseek"); !errors.Is(err, ErrOpen) {
		t.Errorf("opened a truncated value: %v", err)
	}
}

func TestSealingTheSameValueTwiceGivesDifferentBytes(t *testing.T) {
	box := mustNew(t, key(1))
	if bytes.Equal(box.Seal([]byte("same"), "ctx"), box.Seal([]byte("same"), "ctx")) {
		t.Fatal("two seals of one value are identical: the nonce repeats")
	}
}

func TestLoadTakesTheKeyFromTheEnvironmentOrAFile(t *testing.T) {
	encoded := base64.StdEncoding.EncodeToString(key(9))
	file := filepath.Join(t.TempDir(), "master.key")
	if err := os.WriteFile(file, []byte(encoded+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	fromEnv, err := Load(encoded, "")
	if err != nil {
		t.Fatal(err)
	}
	fromFile, err := Load("", file)
	if err != nil {
		t.Fatal(err)
	}
	if plain, err := fromFile.Open(fromEnv.Seal([]byte("x"), "c"), "c"); err != nil || string(plain) != "x" {
		t.Fatalf("the two sources gave different keys: %v", err)
	}

	short := base64.StdEncoding.EncodeToString([]byte("only sixteen byt"))
	for name, args := range map[string][2]string{
		"none":         {"", ""},
		"both":         {encoded, file},
		"not base64":   {"not base64 at all!", ""},
		"wrong length": {short, ""},
		"missing file": {"", filepath.Join(t.TempDir(), "absent")},
	} {
		_, err := Load(args[0], args[1])
		if err == nil {
			t.Errorf("%s: accepted", name)
			continue
		}
		// A startup error ends up in the service log.
		if strings.Contains(err.Error(), encoded) || strings.Contains(err.Error(), short) || strings.Contains(err.Error(), "not base64 at all") {
			t.Errorf("%s: error quotes the key material: %v", name, err)
		}
	}
}
