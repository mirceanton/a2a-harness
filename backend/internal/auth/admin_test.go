package auth

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestAdminUsersRequiresAdmin(t *testing.T) {
	handler := adminUsersHandler(nil, nil)
	for _, tt := range []struct {
		name   string
		user   *User
		status int
	}{
		{"anonymous", nil, http.StatusUnauthorized},
		{"member", &User{ID: "member"}, http.StatusForbidden},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodGet, "/api/admin/users", nil)
			if tt.user != nil {
				r = r.WithContext(context.WithValue(r.Context(), identityKey{}, identity{user: *tt.user}))
			}
			w := httptest.NewRecorder()
			handler(w, r)
			if w.Code != tt.status {
				t.Fatalf("got %d, want %d", w.Code, tt.status)
			}
			if w.Header().Get("Cache-Control") != "no-store" {
				t.Fatal("administrative response must not be cached")
			}
		})
	}
}

func TestAdminUsersStatistics(t *testing.T) {
	d, _ := testStore(t)
	ctx := context.Background()
	var id string
	if err := d.Pool.QueryRow(ctx, `INSERT INTO users (keycloak_subject, username, display_name) VALUES ('admin-test', 'alice', 'Alice') RETURNING id`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Pool.Exec(ctx, `INSERT INTO threads (owner_id, target_kind, target, origin) VALUES ($1, 'MODEL', '{}', 'CHAT'), ($1, 'MODEL', '{}', 'AUTOMATION_RUN')`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Pool.Exec(ctx, `INSERT INTO automations (owner_id, name, trigger_kind, target, prompt_template, policy) VALUES ($1, 'test', 'WEBHOOK', '{}', 'hi', 'READ_ONLY')`, id); err != nil {
		t.Fatal(err)
	}
	handler := adminUsersHandler(d.Pool, nil)
	r := httptest.NewRequest(http.MethodGet, "/api/admin/users", nil)
	r = r.WithContext(context.WithValue(r.Context(), identityKey{}, identity{user: User{IsAdmin: true}}))
	w := httptest.NewRecorder()
	handler(w, r)
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	var response struct {
		Users []adminUser `json:"users"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if len(response.Users) != 1 || response.Users[0].Chats != 1 || response.Users[0].Automations != 1 || response.Users[0].LastActivity == nil || response.Users[0].Usage != nil {
		t.Fatalf("unexpected statistics: %+v", response.Users)
	}
}
