package auth

import (
	"context"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	harnessv1 "github.com/mirceanton/a2a-harness/backend/gen/harness/v1"
	"github.com/mirceanton/a2a-harness/backend/internal/usage"
)

type usageOwnerCheck struct {
	t     *testing.T
	owner uuid.UUID
}

func (u usageOwnerCheck) Range(_ context.Context, owner uuid.UUID, _, _ time.Time) ([]usage.Group, error) {
	u.t.Helper()
	if owner != u.owner {
		u.t.Fatalf("range queried for %v, want %v", owner, u.owner)
	}
	return nil, nil
}

func (u usageOwnerCheck) Activity(_ context.Context, owner uuid.UUID, _ int) ([]usage.Day, error) {
	u.t.Helper()
	if owner != u.owner {
		u.t.Fatalf("activity queried for %v, want %v", owner, u.owner)
	}
	return nil, nil
}

func TestProfileUsageUsesSessionOwner(t *testing.T) {
	owner := uuid.New()
	h := profileHandler{usageReport: usage.New(usageOwnerCheck{t: t, owner: owner})}
	req := connect.NewRequest(&harnessv1.GetUsageRequest{})
	req.Header().Set("X-Harness-User", uuid.NewString())
	if _, err := h.GetUsage(t.Context(), req); connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Fatalf("anonymous request got %v", err)
	}
	ctx := context.WithValue(t.Context(), identityKey{}, identity{user: User{ID: owner.String(), Subject: "keycloak-subject"}})
	res, err := h.GetUsage(ctx, req)
	if err != nil || res.Msg.Totals.Requests != 0 {
		t.Fatalf("authenticated empty report: %v, %v", res, err)
	}
}
