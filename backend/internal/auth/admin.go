package auth

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mirceanton/a2a-harness/backend/internal/usage"
)

type adminUser struct {
	ID           string      `json:"id"`
	Name         string      `json:"name"`
	Username     string      `json:"username"`
	Chats        int64       `json:"chats"`
	Automations  int64       `json:"automations"`
	LastActivity *time.Time  `json:"lastActivity"`
	Usage        *adminUsage `json:"usage"`
}

type adminUsage struct {
	Input    int64   `json:"input"`
	Output   int64   `json:"output"`
	Requests int64   `json:"requests"`
	Cost     float64 `json:"cost"`
}

// adminUsersHandler only exposes aggregate activity, never chat content or credentials.
func adminUsersHandler(pool *pgxpool.Pool, report *usage.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		user, ok := FromContext(r.Context())
		if !ok {
			http.Error(w, "authentication required", http.StatusUnauthorized)
			return
		}
		if !user.IsAdmin {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		offset := 0
		if value := r.URL.Query().Get("offset"); value != "" {
			var err error
			offset, err = strconv.Atoi(value)
			if err != nil || offset < 0 || offset > 100000 {
				http.Error(w, "invalid offset", http.StatusBadRequest)
				return
			}
		}
		rows, err := pool.Query(r.Context(), `
SELECT u.id, u.display_name, u.username,
       (SELECT count(*) FROM threads t WHERE t.owner_id=u.id AND t.origin='CHAT'),
       (SELECT count(*) FROM automations a WHERE a.owner_id=u.id),
       (SELECT max(t.last_activity) FROM threads t WHERE t.owner_id=u.id)
FROM users u ORDER BY u.username, u.id LIMIT 51 OFFSET $1`, offset)
		if err != nil {
			http.Error(w, "user statistics unavailable", http.StatusServiceUnavailable)
			return
		}
		users, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (adminUser, error) {
			var u adminUser
			err := row.Scan(&u.ID, &u.Name, &u.Username, &u.Chats, &u.Automations, &u.LastActivity)
			return u, err
		})
		if err != nil {
			http.Error(w, "user statistics unavailable", http.StatusServiceUnavailable)
			return
		}
		truncated := len(users) > 50
		if truncated {
			users = users[:50]
		}
		usageCtx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		for i := range users {
			id, err := uuid.Parse(users[i].ID)
			if err != nil || report == nil || usageCtx.Err() != nil {
				continue
			}
			t, err := report.TotalsForAdmin(usageCtx, id)
			if err == nil {
				users[i].Usage = &adminUsage{Input: t.InputTokens, Output: t.OutputTokens, Requests: t.Requests, Cost: t.Cost}
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(struct {
			Users     []adminUser `json:"users"`
			Truncated bool        `json:"truncated"`
		}{users, truncated})
	}
}
