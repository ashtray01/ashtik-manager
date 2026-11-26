package crypto

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestEncryptDecrypt(t *testing.T) {
	key, err := NewKey()
	if err != nil {
		t.Fatal(err)
	}
	k, err := FromKey(key)
	if err != nil {
		t.Fatal(err)
	}

	cases := []string{"", "hunter2", "пароль с юникодом 🔐", string(bytes.Repeat([]byte("a"), 4096))}
	for _, plain := range cases {
		ct, err := k.EncryptString(plain)
		if err != nil {
			t.Fatalf("encrypt: %v", err)
		}
		got, err := k.DecryptString(ct)
		if err != nil {
			t.Fatalf("decrypt: %v", err)
		}
		if got != plain {
			t.Fatalf("roundtrip mismatch: got %q want %q", got, plain)
		}
	}
}

func TestUniqueNonce(t *testing.T) {
	key, _ := NewKey()
	k, _ := FromKey(key)
	a, _ := k.EncryptString("same")
	b, _ := k.EncryptString("same")
	if bytes.Equal(a, b) {
		t.Fatal("ciphertexts must differ because nonces must be unique")
	}
}

func TestWrongKeyFails(t *testing.T) {
	k1, _ := FromKey(mustKey(t))
	k2, _ := FromKey(mustKey(t))
	ct, err := k1.EncryptString("secret")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := k2.DecryptString(ct); !errors.Is(err, ErrDecrypt) {
		t.Fatalf("expected ErrDecrypt, got %v", err)
	}
}

func TestTamperDetected(t *testing.T) {
	k, _ := FromKey(mustKey(t))
	ct, _ := k.EncryptString("secret")
	ct[len(ct)-1] ^= 0xff
	if _, err := k.DecryptString(ct); !errors.Is(err, ErrDecrypt) {
		t.Fatalf("expected ErrDecrypt after tampering, got %v", err)
	}
}

func TestLoadOrCreateStable(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "secrets", "master.key")

	k1, err := LoadOrCreate(path)
	if err != nil {
		t.Fatal(err)
	}
	ct, _ := k1.EncryptString("value")

	k2, err := LoadOrCreate(path)
	if err != nil {
		t.Fatal(err)
	}
	got, err := k2.DecryptString(ct)
	if err != nil || got != "value" {
		t.Fatalf("key not stable: %v %q", err, got)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("key file must be 0600, got %v", info.Mode().Perm())
	}
}

func TestParseKeyFormats(t *testing.T) {
	key, _ := NewKey()
	raw := string(key)
	if _, err := ParseKey(raw); err != nil {
		t.Fatalf("raw: %v", err)
	}
	hexKey := ""
	for _, b := range key {
		hexKey += "0123456789abcdef"[b>>4:][:1] + "0123456789abcdef"[b&0xf:][:1]
	}
	if _, err := ParseKey(hexKey); err != nil {
		t.Fatalf("hex: %v", err)
	}
	if _, err := ParseKey("too-short"); err == nil {
		t.Fatal("expected error for short key")
	}
}

func mustKey(t *testing.T) []byte {
	t.Helper()
	k, err := NewKey()
	if err != nil {
		t.Fatal(err)
	}
	return k
}
