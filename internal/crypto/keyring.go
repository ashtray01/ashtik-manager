// Package crypto implements authenticated encryption for secrets at rest.
//
// A single 256-bit master key is loaded from an environment variable or from a
// key file (Docker secret). Every secret is encrypted with AES-256-GCM using a
// fresh random 96-bit nonce, so ciphertexts are self-describing:
//
//	version(1) || nonce(12) || ciphertext+tag
//
// The master key is never stored in the SQLite database and is never logged.
package crypto

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	keySize     = 32
	versionByte = 1
)

// ErrNotInitialized is returned when no key material is available.
var ErrNotInitialized = errors.New("master key is not initialized")

// ErrDecrypt is returned when a ciphertext cannot be authenticated or parsed.
var ErrDecrypt = errors.New("cannot decrypt secret: wrong master key or corrupted data")

// Keyring holds the master key and the AEAD instance derived from it.
type Keyring struct {
	key    []byte
	aead   cipher.AEAD
	source string
}

// NewKey generates a cryptographically secure 256-bit key.
func NewKey() ([]byte, error) {
	key := make([]byte, keySize)
	if _, err := rand.Read(key); err != nil {
		return nil, fmt.Errorf("generate master key: %w", err)
	}
	return key, nil
}

// ParseKey accepts a raw 32-byte string, hex (64 chars) or base64/base64url
// encoded key. Docker secret files usually contain the raw or base64 value.
func ParseKey(raw string) ([]byte, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil, ErrNotInitialized
	}
	if len(s) == keySize {
		return []byte(s), nil
	}
	if len(s) == keySize*2 {
		if b, err := hex.DecodeString(s); err == nil {
			return b, nil
		}
	}
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		if b, err := enc.DecodeString(s); err == nil && len(b) == keySize {
			return b, nil
		}
	}
	return nil, fmt.Errorf("master key must be 32 raw bytes, 64 hex chars or base64-encoded 32 bytes")
}

// FromKey builds a keyring from raw key material.
func FromKey(key []byte) (*Keyring, error) {
	if len(key) != keySize {
		return nil, fmt.Errorf("invalid master key size: %d", len(key))
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("init aes: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("init gcm: %w", err)
	}
	kcopy := make([]byte, len(key))
	copy(kcopy, key)
	return &Keyring{key: kcopy, aead: aead, source: "provided"}, nil
}

// Load reads an existing master key file. Unlike LoadOrCreate it never
// generates a new key, so a missing key is reported instead of silently
// breaking access to stored secrets.
func Load(path string) (*Keyring, error) {
	if path == "" {
		return nil, ErrNotInitialized
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read master key %s: %w", path, err)
	}
	key, err := ParseKey(string(data))
	if err != nil {
		return nil, fmt.Errorf("read master key %s: %w", path, err)
	}
	k, err := FromKey(key)
	if err != nil {
		return nil, err
	}
	k.source = path
	return k, nil
}

// LoadOrCreate loads the master key from the given file. If the file does not
// exist it is created with 0600 permissions. It never silently replaces an
// existing key: unreadable or invalid key files are reported as errors.
func LoadOrCreate(path string) (*Keyring, error) {
	if path == "" {
		return nil, ErrNotInitialized
	}
	data, err := os.ReadFile(path)
	if err == nil {
		key, perr := ParseKey(string(data))
		if perr != nil {
			return nil, fmt.Errorf("read master key %s: %w", path, perr)
		}
		k, kerr := FromKey(key)
		if kerr != nil {
			return nil, kerr
		}
		k.source = path
		return k, nil
	}
	if !os.IsNotExist(err) {
		return nil, fmt.Errorf("read master key %s: %w", path, err)
	}

	key, genErr := NewKey()
	if genErr != nil {
		return nil, genErr
	}
	if err := WriteKeyFile(path, key); err != nil {
		return nil, err
	}
	k, kerr := FromKey(key)
	if kerr != nil {
		return nil, kerr
	}
	k.source = path
	return k, nil
}

// WriteKeyFile writes key material atomically with 0600 permissions.
func WriteKeyFile(path string, key []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return fmt.Errorf("create key directory: %w", err)
	}
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".master-key-*")
	if err != nil {
		return fmt.Errorf("create temporary key file: %w", err)
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()

	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return fmt.Errorf("chmod key file: %w", err)
	}
	if _, err := tmp.WriteString(base64.StdEncoding.EncodeToString(key) + "\n"); err != nil {
		tmp.Close()
		return fmt.Errorf("write key file: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return fmt.Errorf("sync key file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close key file: %w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("replace key file: %w", err)
	}
	return nil
}

// Source returns a non-sensitive description of where the key was loaded from.
func (k *Keyring) Source() string {
	if k == nil {
		return ""
	}
	return k.source
}

// Encrypt seals plaintext and returns version||nonce||ciphertext.
func (k *Keyring) Encrypt(plaintext []byte) ([]byte, error) {
	if k == nil || k.aead == nil {
		return nil, ErrNotInitialized
	}
	nonce := make([]byte, k.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, fmt.Errorf("generate nonce: %w", err)
	}
	out := make([]byte, 1, 1+len(nonce)+len(plaintext)+k.aead.Overhead())
	out[0] = versionByte
	out = append(out, nonce...)
	out = k.aead.Seal(out, nonce, plaintext, nil)
	return out, nil
}

// EncryptString seals a string.
func (k *Keyring) EncryptString(plaintext string) ([]byte, error) {
	return k.Encrypt([]byte(plaintext))
}

// Decrypt opens data produced by Encrypt.
func (k *Keyring) Decrypt(data []byte) ([]byte, error) {
	if k == nil || k.aead == nil {
		return nil, ErrNotInitialized
	}
	nonceSize := k.aead.NonceSize()
	if len(data) < 1+nonceSize+k.aead.Overhead() {
		return nil, ErrDecrypt
	}
	version := data[0]
	if version != versionByte {
		return nil, fmt.Errorf("%w: unsupported secret format version %d", ErrDecrypt, version)
	}
	nonce := data[1 : 1+nonceSize]
	plain, err := k.aead.Open(nil, nonce, data[1+nonceSize:], nil)
	if err != nil {
		return nil, ErrDecrypt
	}
	return plain, nil
}

// DecryptString opens data and returns it as a string.
func (k *Keyring) DecryptString(data []byte) (string, error) {
	b, err := k.Decrypt(data)
	if err != nil {
		return "", err
	}
	return string(b), nil
}
