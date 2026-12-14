// Package auth contains the backend authentication building blocks.
package auth

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"strings"
)

// Keyring encrypts with the active key and decrypts with any configured key.
// Key IDs are authenticated with the ciphertext and must not contain a dot.
type Keyring struct {
	active string
	keys   map[string]cipher.AEAD
}

// NewKeyring accepts base64-encoded 32-byte AES keys indexed by key ID.
func NewKeyring(active string, keys map[string]string) (*Keyring, error) {
	k := &Keyring{active: active, keys: make(map[string]cipher.AEAD, len(keys))}
	for id, encoded := range keys {
		if id == "" || strings.ContainsAny(id, ".\r\n") {
			return nil, errors.New("invalid key ID")
		}
		key, err := base64.StdEncoding.Strict().DecodeString(encoded)
		if err != nil || len(key) != 32 {
			return nil, fmt.Errorf("key %q must be base64-encoded 32 bytes", id)
		}
		block, err := aes.NewCipher(key)
		if err != nil {
			return nil, err
		}
		aead, err := cipher.NewGCM(block)
		if err != nil {
			return nil, err
		}
		k.keys[id] = aead
	}
	if _, ok := k.keys[active]; !ok {
		return nil, errors.New("active key is not configured")
	}
	return k, nil
}

// Seal returns key-id.base64url(nonce || ciphertext || tag).
func (k *Keyring) Seal(plaintext []byte) (string, error) {
	aead := k.keys[k.active]
	nonce := make([]byte, aead.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", err
	}
	sealed := aead.Seal(nonce, nonce, plaintext, []byte(k.active))
	return k.active + "." + base64.RawURLEncoding.EncodeToString(sealed), nil
}

// NeedsReseal reports whether an envelope uses a key other than the active key.
func (k *Keyring) NeedsReseal(envelope string) bool {
	id, _, ok := strings.Cut(envelope, ".")
	return !ok || id != k.active
}

// Open authenticates and decrypts an envelope made by Seal.
func (k *Keyring) Open(envelope string) ([]byte, error) {
	id, encoded, ok := strings.Cut(envelope, ".")
	if !ok {
		return nil, errors.New("invalid encrypted envelope")
	}
	aead, ok := k.keys[id]
	if id == "active" {
		aead = k.keys[k.active]
		ok = true
	}
	if !ok {
		return nil, errors.New("unknown encryption key")
	}
	data, err := base64.RawURLEncoding.Strict().DecodeString(encoded)
	if err != nil || len(data) < aead.NonceSize()+aead.Overhead() {
		return nil, errors.New("invalid encrypted envelope")
	}
	plain, err := aead.Open(nil, data[:aead.NonceSize()], data[aead.NonceSize():], []byte(id))
	if err == nil || id != "active" {
		return plain, err
	}
	for keyID, candidate := range k.keys {
		if keyID == k.active {
			continue
		}
		if plain, openErr := candidate.Open(nil, data[:candidate.NonceSize()], data[candidate.NonceSize():], []byte(id)); openErr == nil {
			return plain, nil
		}
	}
	return nil, err
}

// sessionKeyring assigns a stable fingerprint to each key, while retaining old
// operator-provided IDs for envelopes written with those IDs.
func sessionKeyring(active string, old []string) (*Keyring, error) {
	fingerprint := func(encoded string) (string, error) {
		key, err := base64.StdEncoding.Strict().DecodeString(encoded)
		if err != nil || len(key) != 32 {
			return "", errors.New("session key must be base64-encoded 32 bytes")
		}
		sum := sha256.Sum256(key)
		return "sha256-" + hex.EncodeToString(sum[:]), nil
	}
	activeID, err := fingerprint(active)
	if err != nil {
		return nil, err
	}
	keys := map[string]string{activeID: active}
	for _, entry := range old {
		id, value, ok := strings.Cut(entry, ":")
		if !ok || id == "" || id == "active" || strings.ContainsAny(id, ".\r\n") {
			return nil, errors.New("invalid SESSION_KEYS_OLD entry (expected non-reserved id:base64)")
		}
		derived, err := fingerprint(value)
		if err != nil {
			return nil, err
		}
		for _, alias := range []string{id, derived} {
			if existing, exists := keys[alias]; exists && existing != value {
				return nil, fmt.Errorf("duplicate session key ID %q", alias)
			}
			keys[alias] = value
		}
	}
	return NewKeyring(activeID, keys)
}
