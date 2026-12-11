package auth

import (
	"encoding/base64"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestKeyRotation(t *testing.T) {
	key := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(strings.Repeat(s, 32))) }
	old, err := NewKeyring("old", map[string]string{"old": key("a")})
	if err != nil {
		t.Fatal(err)
	}
	ciphertext, err := old.Seal([]byte("secret"))
	if err != nil {
		t.Fatal(err)
	}
	rotated, err := NewKeyring("new", map[string]string{"old": key("a"), "new": key("b")})
	if err != nil {
		t.Fatal(err)
	}
	plaintext, err := rotated.Open(ciphertext)
	if err != nil || string(plaintext) != "secret" {
		t.Fatalf("decrypt: %q, %v", plaintext, err)
	}
	next, err := rotated.Seal([]byte("secret"))
	if err != nil || !strings.HasPrefix(next, "new.") {
		t.Fatalf("new encryption: %v", err)
	}
	if _, err := rotated.Open("new." + strings.TrimPrefix(ciphertext, "old.")); err == nil {
		t.Fatal("accepted altered key ID")
	}
	if _, err := NewKeyring("new", map[string]string{"new": "short"}); err == nil {
		t.Fatal("accepted invalid key")
	}
}

func TestSessionIDAndCookie(t *testing.T) {
	id, hash, err := NewSessionID()
	if err != nil {
		t.Fatal(err)
	}
	got, err := HashSessionID(id)
	if err != nil || got != hash {
		t.Fatalf("session hash mismatch: %v", err)
	}
	if _, err := HashSessionID("invalid"); err == nil {
		t.Fatal("accepted invalid ID")
	}
	cookie := SessionCookie(id, time.Hour)
	if cookie.Name != SessionCookieName || cookie.Path != "/" || cookie.Domain != "" ||
		!cookie.Secure || !cookie.HttpOnly || cookie.SameSite != http.SameSiteStrictMode ||
		cookie.MaxAge != 3600 {
		t.Fatalf("unexpected cookie attributes: %+v", cookie)
	}
}

func TestValidReturnTo(t *testing.T) {
	for _, s := range []string{"/", "/chat/a?q=1#fragment", "/%20"} {
		if !ValidReturnTo(s) {
			t.Errorf("rejected %q", s)
		}
	}
	for _, s := range []string{"", "https://evil.test/", "//evil.test/", "/\\evil.test", "/%2f%2fevil.test", "/%5cevil.test", "/%0aevil", "/\nevil"} {
		if ValidReturnTo(s) {
			t.Errorf("accepted %q", s)
		}
	}
}
