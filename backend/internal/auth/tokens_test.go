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

// A model call carries the user's token for as long as the turn runs, so a token that would not outlive a capped
// turn is replaced before it is handed out, and one that still has room is left alone.
func TestTokenForUserRefreshesWhenLessThanTheMinimumRemains(t *testing.T) {
	for _, tt := range []struct {
		name      string
		remaining time.Duration
		fail      bool
		wantCalls int32
		wantStale bool // the stored token is still returned
		wantErr   bool
	}{
		{"plenty left", 20 * time.Minute, false, 0, true, false},
		{"under the minimum", 9 * time.Minute, false, 1, false, false},
		{"refresh fails but the token still has room", 5 * time.Minute, true, 1, true, false},
		{"refresh fails and the token is nearly gone", 30 * time.Second, true, 1, false, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, store := testStore(t)
			fake, provider := newFakeOIDC(t)
			defer fake.server.Close()
			fake.failRefresh.Store(tt.fail)
			provider2 := NewUserTokenProvider()
			provider2.setState(testState(provider, store))
			userID, err := store.UpsertUser(context.Background(), "min-remaining-"+uuid.NewString(), "u", "U", "u@example.test")
			if err != nil {
				t.Fatal(err)
			}
			_, hash, err := NewSessionID()
			if err != nil {
				t.Fatal(err)
			}
			if err = store.Create(context.Background(), hash, userID, TokenSet{AccessToken: "stored", RefreshToken: "r", Expiry: time.Now().Add(tt.remaining)}, time.Now().Add(time.Hour)); err != nil {
				t.Fatal(err)
			}
			token, err := provider2.TokenForUser(context.Background(), uuid.UUID(userID.Bytes))
			if (err != nil) != tt.wantErr {
				t.Fatalf("err=%v, wantErr=%v", err, tt.wantErr)
			}
			if fake.refreshCalls.Load() != tt.wantCalls {
				t.Fatalf("refresh calls=%d, want %d", fake.refreshCalls.Load(), tt.wantCalls)
			}
			if !tt.wantErr && (token == "stored") != tt.wantStale {
				t.Fatalf("token=%q, stored token returned=%v want %v", token, token == "stored", tt.wantStale)
			}
		})
	}
}
