package credentials

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

const grafanaToken = "glsa_SECRET_grafana_token_123"

func TestTokenLifecycleAndEncryptionAtRest(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	alice := newUser(t, f.pool, "alice")
	f.p.addToken(grafanaToken, "alice-grafana")

	if _, st, err := f.svc.TokenFor(ctx, alice, "grafana"); err != nil || st != StateNotConnected {
		t.Fatalf("before connecting: %v %v", st, err)
	}
	if _, _, err := f.svc.TokenFor(ctx, alice, "no-such-server"); !errors.Is(err, ErrUnknownServer) {
		t.Fatalf("unknown server: %v", err)
	}
	st, err := f.svc.SaveToken(ctx, alice, "grafana", grafanaToken, false)
	if err != nil {
		t.Fatal(err)
	}
	if st.State != StateConnected || st.Row.AccountName != "alice-grafana" {
		t.Fatalf("status = %+v", st.Row)
	}
	if _, err := f.svc.SaveToken(ctx, alice, "grafana", grafanaToken, false); !errors.Is(err, ErrExists) {
		t.Errorf("second add: %v", err)
	}
	tok, state, err := f.svc.TokenFor(ctx, alice, "grafana")
	if err != nil || state != StateConnected || tok != grafanaToken {
		t.Fatalf("TokenFor = %q %v %v", tok, state, err)
	}

	// Encryption at rest: no table holds the token, and the stored blobs are not it.
	for _, table := range []string{"credentials", "connected_apps", "audit_log"} {
		var dump string
		if err := f.pool.QueryRow(ctx, `SELECT coalesce(string_agg(t::text, E'\n'), '') FROM `+table+` t`).Scan(&dump); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(dump, grafanaToken) || strings.Contains(dump, "SECRET") {
			t.Errorf("table %s contains the plaintext token", table)
		}
	}
	var wrapped, ciphertext []byte
	var kek string
	if err := f.pool.QueryRow(ctx, `SELECT kek_id, wrapped_dek, ciphertext FROM credentials`).Scan(&kek, &wrapped, &ciphertext); err != nil {
		t.Fatal(err)
	}
	if kek != f.svc.keys.ActiveID() || len(wrapped) == 0 || len(ciphertext) <= len(grafanaToken) {
		t.Errorf("unexpected envelope: kek=%s wrapped=%d ciphertext=%d", kek, len(wrapped), len(ciphertext))
	}

	// Replace needs an existing connection and takes effect for the next lookup.
	if _, err := f.svc.SaveToken(ctx, newUser(t, f.pool, "carol"), "grafana", grafanaToken, true); !errors.Is(err, ErrNotConnected) {
		t.Errorf("replace without a connection: %v", err)
	}
	f.p.addToken("glsa_second", "alice-grafana")
	if _, err := f.svc.SaveToken(ctx, alice, "grafana", "glsa_second", true); err != nil {
		t.Fatal(err)
	}
	if tok, _, _ := f.svc.TokenFor(ctx, alice, "grafana"); tok != "glsa_second" {
		t.Errorf("after replace TokenFor = %q", tok)
	}

	if err := f.svc.Remove(ctx, alice, "grafana"); err != nil {
		t.Fatal(err)
	}
	if _, st, _ := f.svc.TokenFor(ctx, alice, "grafana"); st != StateNotConnected {
		t.Errorf("after remove state = %v", st)
	}
	var left int
	_ = f.pool.QueryRow(ctx, `SELECT count(*) FROM credentials`).Scan(&left)
	if left != 0 {
		t.Errorf("%d credential rows survive a remove", left)
	}
	if err := f.svc.Remove(ctx, alice, "grafana"); err != nil {
		t.Errorf("removing twice: %v", err)
	}

	// Audit trail: one entry per change, none containing a token.
	var actions []string
	rows, err := f.pool.Query(ctx, `SELECT action FROM audit_log WHERE subject_type='connected_app' ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var a string
		_ = rows.Scan(&a)
		actions = append(actions, a)
	}
	rows.Close()
	if got, want := strings.Join(actions, ","), "connected_app.add,connected_app.replace,connected_app.remove"; got != want {
		t.Errorf("audit = %s, want %s", got, want)
	}
	if strings.Contains(f.log.String(), grafanaToken) || strings.Contains(f.log.String(), "glsa_second") {
		t.Error("a token reached the log")
	}
}

func TestSaveTokenValidation(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	u := newUser(t, f.pool, "u")
	for _, bad := range []string{"", "has space", "line\nbreak", "tab\t", "ünicode", strings.Repeat("a", maxToken+1)} {
		if _, err := f.svc.SaveToken(ctx, u, "grafana", bad, false); !errors.Is(err, ErrInvalid) {
			t.Errorf("token %q: %v", bad, err)
		}
	}
	if _, err := f.svc.SaveToken(ctx, u, "github", "tok", false); !errors.Is(err, ErrInvalid) {
		t.Errorf("token for an OAuth app: %v", err)
	}
	if _, err := f.svc.SaveToken(ctx, u, "nope", "tok", false); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown app: %v", err)
	}
	// A token the provider rejects is not stored; an unreachable provider does not block saving.
	if _, err := f.svc.SaveToken(ctx, u, "grafana", "glsa_wrong", false); !errors.Is(err, ErrRejected) {
		t.Errorf("rejected token: %v", err)
	}
	if _, st, _ := f.svc.TokenFor(ctx, u, "grafana"); st != StateNotConnected {
		t.Error("a rejected token was stored")
	}
	f.p.setUserStatus(503)
	if _, err := f.svc.SaveToken(ctx, u, "grafana", "glsa_while_down", false); err != nil {
		t.Errorf("provider outage blocked saving: %v", err)
	}
}

func TestCiphertextCannotBeSwappedBetweenRows(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	alice, bob := newUser(t, f.pool, "alice"), newUser(t, f.pool, "bob")
	f.p.addToken("glsa_alice", "a")
	f.p.addToken("glsa_bob", "b")
	for u, tok := range map[uuid.UUID]string{alice: "glsa_alice", bob: "glsa_bob"} {
		if _, err := f.svc.SaveToken(ctx, u, "grafana", tok, false); err != nil {
			t.Fatal(err)
		}
	}
	// Copy Alice's whole envelope onto Bob's row (a database-level attack or bug).
	if _, err := f.pool.Exec(ctx, `UPDATE credentials b SET kek_id=a.kek_id, wrapped_dek=a.wrapped_dek, ciphertext=a.ciphertext
		FROM credentials a WHERE a.owner_id=$1 AND b.owner_id=$2`, alice, bob); err != nil {
		t.Fatal(err)
	}
	tok, _, err := f.svc.TokenFor(ctx, bob, "grafana")
	if err == nil || tok != "" {
		t.Fatalf("Bob received %q (err %v) from a swapped row", tok, err)
	}
	if tok, _, err := f.svc.TokenFor(ctx, alice, "grafana"); err != nil || tok != "glsa_alice" {
		t.Errorf("Alice's own row broke: %q %v", tok, err)
	}
	// Moving a row to another app is refused the same way.
	if _, err := f.pool.Exec(ctx, `UPDATE connected_apps SET app_id='github' WHERE owner_id=$1`, alice); err == nil {
		// the FK blocks the rename; either outcome must not yield a token
		if tok, _, _ := f.svc.TokenFor(ctx, alice, "github"); tok != "" {
			t.Error("a credential was readable under another app")
		}
	}
}

func TestKEKRotation(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	alice := newUser(t, f.pool, "alice")
	f.p.addToken(grafanaToken, "a")
	if _, err := f.svc.SaveToken(ctx, alice, "grafana", grafanaToken, false); err != nil {
		t.Fatal(err)
	}
	var before []byte
	_ = f.pool.QueryRow(ctx, `SELECT ciphertext FROM credentials`).Scan(&before)

	newKey := key(t)
	rotated, _ := NewKeyring(newKey, f.keys)
	svc2 := New(Config{Pool: f.pool, Keys: rotated, Catalog: f.svc.catalog, Logger: f.svc.log, Now: f.clock})
	if tok, _, err := svc2.TokenFor(ctx, alice, "grafana"); err != nil || tok != grafanaToken {
		t.Fatalf("old record unreadable right after rotation: %v", err)
	}
	// Dropping the old key before re-wrapping would lose the record: that is what the re-wrap job prevents.
	onlyNew, _ := NewKeyring(newKey)
	if _, _, err := New(Config{Pool: f.pool, Keys: onlyNew, Catalog: f.svc.catalog, Logger: f.svc.log}).TokenFor(ctx, alice, "grafana"); err == nil {
		t.Fatal("the new key alone read an old record")
	}
	n, err := svc2.Rewrap(ctx)
	if err != nil || n != 1 {
		t.Fatalf("Rewrap = %d, %v", n, err)
	}
	if n, err := svc2.Rewrap(ctx); err != nil || n != 0 {
		t.Fatalf("second Rewrap = %d, %v", n, err)
	}
	var kek string
	var after []byte
	_ = f.pool.QueryRow(ctx, `SELECT kek_id, ciphertext FROM credentials`).Scan(&kek, &after)
	if kek != rotated.ActiveID() || string(before) != string(after) {
		t.Errorf("kek=%s, payload changed=%v", kek, string(before) != string(after))
	}
	if tok, _, err := New(Config{Pool: f.pool, Keys: onlyNew, Catalog: f.svc.catalog, Logger: f.svc.log}).TokenFor(ctx, alice, "grafana"); err != nil || tok != grafanaToken {
		t.Fatalf("after re-wrap the new key alone should read it: %q %v", tok, err)
	}
	// A key that cannot unwrap leaves the row alone and says so.
	stranger, _ := NewKeyring(key(t))
	if _, err := New(Config{Pool: f.pool, Keys: stranger, Catalog: f.svc.catalog, Logger: f.svc.log}).Rewrap(ctx); err == nil {
		t.Error("Rewrap with an unrelated key reported success")
	}
}

func TestTestMarksExpiredOn401(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	alice := newUser(t, f.pool, "alice")
	f.p.addToken(grafanaToken, "a")
	if _, err := f.svc.SaveToken(ctx, alice, "grafana", grafanaToken, false); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Test(ctx, newUser(t, f.pool, "x"), "grafana"); !errors.Is(err, ErrNotConnected) {
		t.Errorf("test without a connection: %v", err)
	}
	r, err := f.svc.Test(ctx, alice, "grafana")
	if err != nil || !r.Success || r.Status.State != StateConnected {
		t.Fatalf("healthy test = %+v %v", r, err)
	}

	f.p.setUserStatus(503) // an outage is not a verdict on the token
	if r, err = f.svc.Test(ctx, alice, "grafana"); err != nil || r.Success || r.Status.State != StateConnected {
		t.Fatalf("outage test = %+v %v", r, err)
	}
	f.p.setUserStatus(0)

	f.p.revoke(grafanaToken)
	r, err = f.svc.Test(ctx, alice, "grafana")
	if err != nil || r.Success || r.Status.State != StateExpired || !r.Status.Row.RejectedAt.Valid {
		t.Fatalf("revoked test = %+v %v", r, err)
	}
	if tok, st, err := f.svc.TokenFor(ctx, alice, "grafana"); err != nil || st != StateExpired || tok != "" {
		t.Errorf("TokenFor after expiry = %q %v %v", tok, st, err)
	}
	// The token comes back (or is replaced): Test or Replace restores Connected.
	f.p.addToken(grafanaToken, "a")
	if r, _ = f.svc.Test(ctx, alice, "grafana"); !r.Success || r.Status.State != StateConnected || r.Status.Row.RejectedAt.Valid {
		t.Errorf("recovered test = %+v", r)
	}

	// T25's path: an upstream 401 reported by the agent marks it Expired, once, with one audit entry.
	for range 2 {
		if err := f.svc.MarkExpired(ctx, alice, "grafana"); err != nil {
			t.Fatal(err)
		}
	}
	var n int
	_ = f.pool.QueryRow(ctx, `SELECT count(*) FROM audit_log WHERE action='connected_app.expire'`).Scan(&n)
	if n != 2 { // the 401 test above and this one
		t.Errorf("expire audit entries = %d, want 2", n)
	}
	f.p.addToken("glsa_fresh", "a")
	if _, err := f.svc.SaveToken(ctx, alice, "grafana", "glsa_fresh", true); err != nil {
		t.Fatal(err)
	}
	if tok, st, _ := f.svc.TokenFor(ctx, alice, "grafana"); st != StateConnected || tok != "glsa_fresh" {
		t.Errorf("after replace: %q %v", tok, st)
	}
	if err := f.svc.MarkExpired(ctx, alice, "nope"); !errors.Is(err, ErrNotFound) {
		t.Errorf("MarkExpired unknown app: %v", err)
	}
}

func TestLastUsedIsThrottled(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	alice := newUser(t, f.pool, "alice")
	f.p.addToken(grafanaToken, "a")
	if _, err := f.svc.SaveToken(ctx, alice, "grafana", grafanaToken, false); err != nil {
		t.Fatal(err)
	}
	lastUsed := func() (t time.Time) {
		_ = f.pool.QueryRow(ctx, `SELECT coalesce(last_used_at,'epoch') FROM connected_apps`).Scan(&t)
		return
	}
	if _, _, err := f.svc.TokenFor(ctx, alice, "grafana"); err != nil {
		t.Fatal(err)
	}
	first := lastUsed()
	if first.Year() < 2000 {
		t.Fatal("last_used_at not recorded")
	}
	_, _, _ = f.svc.TokenFor(ctx, alice, "grafana")
	if got := lastUsed(); !got.Equal(first) {
		t.Error("a second lookup within the minute wrote again")
	}
	f.advance(2 * time.Minute)
	_, _, _ = f.svc.TokenFor(ctx, alice, "grafana")
	if got := lastUsed(); got.Equal(first) {
		t.Error("a lookup after the interval did not write")
	}
}

func TestOAuthTokenRefresh(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	alice := newUser(t, f.pool, "alice")
	f.p.expiresIn = 3600
	f.p.mintCode("c1", "", "alice-gh")
	app, _ := f.svc.catalog.App("github")
	g, err := f.svc.tokenRequest(ctx, app, map[string][]string{"grant_type": {"authorization_code"}, "code": {"c1"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.store(ctx, alice, app, secret{AccessToken: g.AccessToken, RefreshToken: g.RefreshToken, ExpiresAt: g.ExpiresAt}, "alice-gh", nil, "connected_app.oauth_connect", nil); err != nil {
		t.Fatal(err)
	}
	if tok, _, _ := f.svc.TokenFor(ctx, alice, "github"); tok != g.AccessToken {
		t.Fatalf("fresh token = %q", tok)
	}
	f.advance(2 * time.Hour) // the access token is due
	tok, st, err := f.svc.TokenFor(ctx, alice, "github")
	if err != nil || st != StateConnected || tok == g.AccessToken || !strings.HasPrefix(tok, "gho_access_") {
		t.Fatalf("after refresh: %q %v %v", tok, st, err)
	}
	if tok2, _, _ := f.svc.TokenFor(ctx, alice, "github"); tok2 != tok {
		t.Error("the refreshed token was not stored")
	}
	// The provider revokes the refresh token: Expired, with an audit entry, no error.
	f.p.mu.Lock()
	f.p.refresh = map[string]string{}
	f.p.mu.Unlock()
	f.advance(2 * time.Hour)
	if tok, st, err := f.svc.TokenFor(ctx, alice, "github"); err != nil || st != StateExpired || tok != "" {
		t.Fatalf("dead refresh token: %q %v %v", tok, st, err)
	}
	if strings.Contains(f.log.String(), "ghr_refresh") || strings.Contains(f.log.String(), "gho_access") {
		t.Error("a token reached the log")
	}
}

func TestSecretNeverPrints(t *testing.T) {
	s := secret{AccessToken: "SENTINEL", RefreshToken: "SENTINEL"}
	for _, out := range []string{s.String(), s.GoString(), s.LogValue().String()} {
		if strings.Contains(out, "SENTINEL") {
			t.Error("secret prints its token")
		}
	}
}
