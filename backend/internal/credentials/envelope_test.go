package credentials

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"testing"
)

func key(t *testing.T) string {
	t.Helper()
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(b)
}

func TestEnvelopeRoundTripAndAAD(t *testing.T) {
	k, err := NewKeyring(key(t))
	if err != nil {
		t.Fatal(err)
	}
	aad := recordAAD("alice", "github")
	e, err := k.Seal([]byte("ghp_secret"), aad)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(e.Ciphertext, []byte("ghp_secret")) || bytes.Contains(e.WrappedDEK, []byte("ghp_secret")) {
		t.Fatal("plaintext leaked into the envelope")
	}
	got, err := k.Open(e, aad)
	if err != nil || string(got) != "ghp_secret" {
		t.Fatalf("open = %q, %v", got, err)
	}
	for name, other := range map[string][]byte{"other user": recordAAD("bob", "github"), "other app": recordAAD("alice", "grafana")} {
		if _, err := k.Open(e, other); err == nil {
			t.Errorf("envelope opened for %s", name)
		}
	}
	// Each record has its own data key and nonce.
	e2, _ := k.Seal([]byte("ghp_secret"), aad)
	if bytes.Equal(e.Ciphertext, e2.Ciphertext) || bytes.Equal(e.WrappedDEK, e2.WrappedDEK) {
		t.Error("two seals of the same plaintext are identical")
	}
	e.Ciphertext[len(e.Ciphertext)-1] ^= 1
	if _, err := k.Open(e, aad); err == nil {
		t.Error("tampered ciphertext opened")
	}
}

func TestKeyRotationAndRewrap(t *testing.T) {
	oldKey, newKey := key(t), key(t)
	oldRing, _ := NewKeyring(oldKey)
	aad := recordAAD("alice", "github")
	e, _ := oldRing.Seal([]byte("tok"), aad)

	newRing, err := NewKeyring(newKey, oldKey)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := newRing.Open(e, aad); err != nil || string(got) != "tok" {
		t.Fatalf("old record unreadable after rotation: %v", err)
	}
	onlyNew, _ := NewKeyring(newKey)
	if _, err := onlyNew.Open(e, aad); err == nil {
		t.Fatal("the new key alone must not read a record still wrapped by the old one")
	}
	id, wrapped, err := newRing.Rewrap(e.KeyID, e.WrappedDEK, aad)
	if err != nil || id != newRing.ActiveID() || id == e.KeyID {
		t.Fatalf("rewrap = %q, %v", id, err)
	}
	e.KeyID, e.WrappedDEK = id, wrapped
	if got, err := onlyNew.Open(e, aad); err != nil || string(got) != "tok" {
		t.Fatalf("record unreadable by the new key alone after rewrap: %v", err)
	}
	if _, err := oldRing.Open(e, aad); err == nil {
		t.Fatal("the old key still opens a rewrapped record")
	}
	if _, _, err := newRing.Rewrap(e.KeyID, e.WrappedDEK, recordAAD("bob", "github")); err == nil {
		t.Fatal("rewrap ignored the AAD")
	}
}

func TestKeyringRejectsBadKeys(t *testing.T) {
	for _, bad := range []string{"", "not base64!", base64.StdEncoding.EncodeToString([]byte("short"))} {
		if _, err := NewKeyring(bad); err == nil {
			t.Errorf("accepted key %q", bad)
		}
	}
	if _, err := NewKeyring(key(t), "garbage"); err == nil {
		t.Error("accepted a bad old key")
	}
}
