package auth

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestTokenForUserUsesLatestSessionAndRefreshes(t *testing.T) {
	_, store := testStore(t)
	fake, provider := newFakeOIDC(t)
	defer fake.server.Close()
	state := testState(provider, store)
	tokenSource := NewUserTokenProvider()
	tokenSource.setState(state)

	userID, err := store.UpsertUser(context.Background(), "test-background-token-user", "background-user", "Background User", "bg@example.test")
	if err != nil {
		t.Fatal(err)
	}
	userUUID := uuid.UUID(userID.Bytes)
	if _, err = tokenSource.TokenForUser(context.Background(), userUUID); !errors.Is(err, ErrNoSession) {
		t.Fatalf("no session error=%v", err)
	}

	_, firstHash, err := NewSessionID()
	if err != nil {
		t.Fatal(err)
	}
	if err = store.Create(context.Background(), firstHash, userID, TokenSet{
		AccessToken: "first-session-token", Expiry: time.Now().Add(time.Hour),
	}, time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	_, latestHash, err := NewSessionID()
	if err != nil {
		t.Fatal(err)
	}
	latest := TokenSet{AccessToken: "old-access-token", RefreshToken: "refresh-for-user", Expiry: time.Now().Add(10 * time.Second)}
	if err = store.Create(context.Background(), latestHash, userID, latest, time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	token, err := tokenSource.TokenForUser(context.Background(), userUUID)
	if err != nil {
		t.Fatal(err)
	}
	if token == "first-session-token" || token == "old-access-token" {
		t.Fatalf("returned stale/non-latest token %q", token)
	}
	if fake.refreshCalls.Load() != 1 {
		t.Fatalf("refresh endpoint calls=%d, want 1", fake.refreshCalls.Load())
	}
	session, err := store.Load(context.Background(), latestHash)
	if err != nil {
		t.Fatal(err)
	}
	if session.Tokens.AccessToken != token || session.Tokens.RefreshToken != "rotated-refresh" {
		t.Fatal("refreshed token pair was not persisted to latest session")
	}
}
