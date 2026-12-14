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

func TestConfiguredSessionKeyRotation(t *testing.T) {
	key := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(strings.Repeat(s, 32))) }
	a, b, c := key("a"), key("b"), key("c")
	legacy, _ := NewKeyring("active", map[string]string{"active": a})
	legacyEnvelope, _ := legacy.Seal([]byte("legacy"))
	first, err := sessionKeyring(a, nil)
	if err != nil {
		t.Fatal(err)
	}
	stableEnvelope, _ := first.Seal([]byte("stable"))
	rotated, err := sessionKeyring(c, []string{"older:" + b, "arbitrary:" + a})
	if err != nil {
		t.Fatal(err)
	}
	for envelope, want := range map[string]string{legacyEnvelope: "legacy", stableEnvelope: "stable"} {
		got, err := rotated.Open(envelope)
		if err != nil || string(got) != want || !rotated.NeedsReseal(envelope) {
			t.Fatalf("open %s: %q, %v", want, got, err)
		}
	}
	newEnvelope, _ := rotated.Seal([]byte("new"))
	if rotated.NeedsReseal(newEnvelope) || strings.HasPrefix(newEnvelope, "active.") {
		t.Fatal("new envelope lacks stable active ID")
	}
	withoutOld, _ := sessionKeyring(c, nil)
	for _, envelope := range []string{legacyEnvelope, stableEnvelope} {
		if _, err := withoutOld.Open(envelope); err == nil {
			t.Fatal("opened without retired key")
		}
	}
	if _, err := rotated.Open("active." + strings.SplitN(stableEnvelope, ".", 2)[1]); err == nil {
		t.Fatal("accepted altered authenticated ID")
	}
	for _, old := range [][]string{{"active:" + a}, {"duplicate:" + a, "duplicate:" + b}, {"invalid"}, {"bad.id:" + a}} {
		if _, err := sessionKeyring(c, old); err == nil {
			t.Fatalf("accepted invalid old keys %v", old)
		}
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
