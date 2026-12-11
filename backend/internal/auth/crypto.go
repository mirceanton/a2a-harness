// Package auth contains the backend authentication building blocks.
package auth

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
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

// Open authenticates and decrypts an envelope made by Seal.
func (k *Keyring) Open(envelope string) ([]byte, error) {
	id, encoded, ok := strings.Cut(envelope, ".")
	if !ok {
		return nil, errors.New("invalid encrypted envelope")
	}
	aead, ok := k.keys[id]
	if !ok {
		return nil, errors.New("unknown encryption key")
	}
	data, err := base64.RawURLEncoding.Strict().DecodeString(encoded)
	if err != nil || len(data) < aead.NonceSize()+aead.Overhead() {
		return nil, errors.New("invalid encrypted envelope")
	}
	return aead.Open(nil, data[:aead.NonceSize()], data[aead.NonceSize():], []byte(id))
}
