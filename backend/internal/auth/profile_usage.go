package auth

import (
	"context"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	harnessv1 "github.com/mirceanton/a2a-harness/backend/gen/harness/v1"
)

func (h profileHandler) GetUsage(ctx context.Context, req *harnessv1.GetUsageRequest) (*harnessv1.GetUsageResponse, error) {
	user, ok := FromContext(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "authentication required")
	}
	owner, err := uuid.Parse(user.ID)
	if err != nil || owner == uuid.Nil {
		return nil, connect.NewError(connect.CodeInternal, "invalid user identity")
	}
	report, err := h.usageReport.Get(ctx, owner, user.Subject, req)
	if err != nil {
		return nil, err
	}
	return report, nil
}
