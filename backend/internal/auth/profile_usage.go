package auth

import (
	"context"
	"errors"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	harnessv1 "github.com/mirceanton/a2a-harness/backend/gen/harness/v1"
)

func (h profileHandler) GetUsage(ctx context.Context, req *connect.Request[harnessv1.GetUsageRequest]) (*connect.Response[harnessv1.GetUsageResponse], error) {
	user, ok := FromContext(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("authentication required"))
	}
	owner, err := uuid.Parse(user.ID)
	if err != nil || owner == uuid.Nil {
		return nil, connect.NewError(connect.CodeInternal, errors.New("invalid user identity"))
	}
	report, err := h.usageReport.Get(ctx, owner, req.Msg)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(report), nil
}
