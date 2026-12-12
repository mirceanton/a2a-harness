// Package credentials is the encrypted store of users' upstream app credentials (T24) and the connected apps
// API on top of it. Tokens are write-only: they enter through AddToken, ReplaceToken and the OAuth callback and
// leave only through TokenFor, which T25's credential injection calls.
package credentials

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

// Keyring holds the key-encryption keys (KEKs). The newest wraps new data keys; the older ones only unwrap, so
// a rotation keeps every stored credential readable until Rewrap has moved it to the new key.
//
// A key's ID is a fingerprint of the key itself. This is why the auth keyring's fixed "active" ID is not reused:
// stored rows must name the key that wrapped them, and that name must stay true after the key is demoted.
type Keyring struct {
	active string
	keys   map[string]cipher.AEAD
}

// NewKeyring takes the active key and any older keys, each base64-encoded 32 bytes.
func NewKeyring(active string, old ...string) (*Keyring, error) {
	k := &Keyring{keys: make(map[string]cipher.AEAD)}
	for i, encoded := range append([]string{active}, old...) {
		key, err := base64.StdEncoding.Strict().DecodeString(strings.TrimSpace(encoded))
		if err != nil || len(key) != 32 {
			return nil, errors.New("credential keys must be base64-encoded 32 bytes")
		}
		block, err := aes.NewCipher(key)
		if err != nil {
			return nil, err
		}
		aead, err := cipher.NewGCM(block)
		if err != nil {
			return nil, err
		}
		sum := sha256.Sum256(key)
		id := hex.EncodeToString(sum[:6])
		if i == 0 {
			k.active = id
		}
		k.keys[id] = aead
	}
	return k, nil
}

// ActiveID is the ID stored beside records wrapped by the active key.
func (k *Keyring) ActiveID() string { return k.active }

// Envelope is an encrypted record: the payload under a random data key, the data key under a KEK.
type Envelope struct {
	KeyID      string
	WrappedDEK []byte
	Ciphertext []byte
}

// Seal encrypts plaintext under a fresh data key. aad is authenticated by both layers, so an envelope only
// opens for the same aad (user and app) it was sealed with.
func (k *Keyring) Seal(plaintext, aad []byte) (Envelope, error) {
	dek := make([]byte, 32)
	if _, err := io.ReadFull(rand.Reader, dek); err != nil {
		return Envelope{}, err
	}
	data, err := gcm(dek)
	if err != nil {
		return Envelope{}, err
	}
	wrapped, err := seal(k.keys[k.active], dek, aad)
	if err != nil {
		return Envelope{}, err
	}
	ciphertext, err := seal(data, plaintext, aad)
	if err != nil {
		return Envelope{}, err
	}
	return Envelope{KeyID: k.active, WrappedDEK: wrapped, Ciphertext: ciphertext}, nil
}

// Open authenticates and decrypts an envelope.
func (k *Keyring) Open(e Envelope, aad []byte) ([]byte, error) {
	dek, err := k.unwrap(e.KeyID, e.WrappedDEK, aad)
	if err != nil {
		return nil, err
	}
	data, err := gcm(dek)
	if err != nil {
		return nil, err
	}
	return open(data, e.Ciphertext, aad)
}

// Rewrap wraps the record's data key with the active KEK. The payload ciphertext is untouched, so rotation
// never decrypts a secret.
func (k *Keyring) Rewrap(keyID string, wrappedDEK, aad []byte) (string, []byte, error) {
	dek, err := k.unwrap(keyID, wrappedDEK, aad)
	if err != nil {
		return "", nil, err
	}
	wrapped, err := seal(k.keys[k.active], dek, aad)
	if err != nil {
		return "", nil, err
	}
	return k.active, wrapped, nil
}

func (k *Keyring) unwrap(keyID string, wrapped, aad []byte) ([]byte, error) {
	kek, ok := k.keys[keyID]
	if !ok {
		return nil, fmt.Errorf("credential key %s is not configured", keyID)
	}
	return open(kek, wrapped, aad)
}

func gcm(key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

func seal(a cipher.AEAD, plaintext, aad []byte) ([]byte, error) {
	nonce := make([]byte, a.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, err
	}
	return a.Seal(nonce, nonce, plaintext, aad), nil
}

func open(a cipher.AEAD, data, aad []byte) ([]byte, error) {
	if len(data) < a.NonceSize()+a.Overhead() {
		return nil, errors.New("invalid credential envelope")
	}
	out, err := a.Open(nil, data[:a.NonceSize()], data[a.NonceSize():], aad)
	if err != nil {
		return nil, errors.New("credential envelope does not authenticate")
	}
	return out, nil
}

// recordAAD binds a stored credential to its row.
func recordAAD(owner, app string) []byte {
	return []byte("harness-credential/v1\x00" + owner + "\x00" + app)
}
