package credentials

import (
	"context"
	"errors"
	"strconv"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	harnessv1 "github.com/mirceanton/a2a-harness/backend/gen/harness/v1"
	"github.com/mirceanton/a2a-harness/backend/gen/harness/v1/harnessv1connect"
)

// IdentityFunc returns the signed-in user's ID.
type IdentityFunc func(ctx context.Context) (uuid.UUID, error)

// ErrUnconfigured marks an app whose OAuth client is not set up.
var ErrUnconfigured = errors.New("not configured")

const (
	defaultPage = 50
	maxPage     = 200
)

// handler serves ConnectedAppService. No response carries a token: apps are rendered from metadata only.
type handler struct {
	harnessv1connect.UnimplementedConnectedAppServiceHandler
	svc      *Service // nil when HARNESS_CREDENTIALS_KEY is not set
	identity IdentityFunc
}

func (h *handler) begin(ctx context.Context) (*Service, uuid.UUID, error) {
	if h.svc == nil {
		return nil, uuid.Nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("the credential store is not configured"))
	}
	if h.identity == nil {
		return nil, uuid.Nil, connect.NewError(connect.CodeUnauthenticated, errors.New("authentication is not configured"))
	}
	user, err := h.identity(ctx)
	if err != nil {
		return nil, uuid.Nil, connect.NewError(connect.CodeUnauthenticated, errors.New("sign in required"))
	}
	return h.svc, user, nil
}

// fail maps domain errors; anything unexpected is hidden from the caller (the interceptors log it).
func fail(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, ErrNotFound):
		return connect.NewError(connect.CodeNotFound, err)
	case errors.Is(err, ErrInvalid), errors.Is(err, ErrRejected):
		return connect.NewError(connect.CodeInvalidArgument, err)
	case errors.Is(err, ErrExists):
		return connect.NewError(connect.CodeAlreadyExists, err)
	case errors.Is(err, ErrNotConnected), errors.Is(err, ErrUnconfigured):
		return connect.NewError(connect.CodeFailedPrecondition, err)
	}
	return connect.NewError(connect.CodeInternal, errors.New("connected app request failed"))
}

func (h *handler) ListConnectedApps(ctx context.Context, req *connect.Request[harnessv1.ListConnectedAppsRequest]) (*connect.Response[harnessv1.ListConnectedAppsResponse], error) {
	svc, user, err := h.begin(ctx)
	if err != nil {
		return nil, err
	}
	all, err := svc.List(ctx, user)
	if err != nil {
		return nil, fail(err)
	}
	size := int(req.Msg.GetPageSize())
	if size <= 0 {
		size = defaultPage
	}
	size = min(size, maxPage)
	offset := 0
	if tok := req.Msg.GetPageToken(); tok != "" {
		if offset, err = strconv.Atoi(tok); err != nil || offset < 0 || offset > len(all) {
			return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("invalid page token"))
		}
	}
	end, next := min(offset+size, len(all)), ""
	if end < len(all) {
		next = strconv.Itoa(end)
	}
	res := &harnessv1.ListConnectedAppsResponse{NextPageToken: next}
	for _, st := range all[offset:end] {
		res.Apps = append(res.Apps, appMessage(st))
	}
	return connect.NewResponse(res), nil
}

func (h *handler) AddToken(ctx context.Context, req *connect.Request[harnessv1.AddTokenRequest]) (*connect.Response[harnessv1.AddTokenResponse], error) {
	svc, user, err := h.begin(ctx)
	if err != nil {
		return nil, err
	}
	st, err := svc.SaveToken(ctx, user, req.Msg.GetAppId(), req.Msg.GetToken(), false)
	if err != nil {
		return nil, fail(err)
	}
	return connect.NewResponse(&harnessv1.AddTokenResponse{App: appMessage(st)}), nil
}

func (h *handler) ReplaceToken(ctx context.Context, req *connect.Request[harnessv1.ReplaceTokenRequest]) (*connect.Response[harnessv1.ReplaceTokenResponse], error) {
	svc, user, err := h.begin(ctx)
	if err != nil {
		return nil, err
	}
	st, err := svc.SaveToken(ctx, user, req.Msg.GetAppId(), req.Msg.GetToken(), true)
	if err != nil {
		return nil, fail(err)
	}
	return connect.NewResponse(&harnessv1.ReplaceTokenResponse{App: appMessage(st)}), nil
}

func (h *handler) StartOAuth(ctx context.Context, req *connect.Request[harnessv1.StartOAuthRequest]) (*connect.Response[harnessv1.StartOAuthResponse], error) {
	svc, user, err := h.begin(ctx)
	if err != nil {
		return nil, err
	}
	authURL, cookie, err := svc.StartOAuth(user, req.Msg.GetAppId())
	if err != nil {
		return nil, fail(err)
	}
	res := connect.NewResponse(&harnessv1.StartOAuthResponse{AuthorizationUrl: authURL})
	res.Header().Add("Set-Cookie", cookie.String())
	return res, nil
}

func (h *handler) TestConnectedApp(ctx context.Context, req *connect.Request[harnessv1.TestConnectedAppRequest]) (*connect.Response[harnessv1.TestConnectedAppResponse], error) {
	svc, user, err := h.begin(ctx)
	if err != nil {
		return nil, err
	}
	r, err := svc.Test(ctx, user, req.Msg.GetAppId())
	if err != nil {
		return nil, fail(err)
	}
	return connect.NewResponse(&harnessv1.TestConnectedAppResponse{App: appMessage(r.Status), Success: r.Success, Message: r.Message}), nil
}

func (h *handler) RemoveConnectedApp(ctx context.Context, req *connect.Request[harnessv1.RemoveConnectedAppRequest]) (*connect.Response[harnessv1.RemoveConnectedAppResponse], error) {
	svc, user, err := h.begin(ctx)
	if err != nil {
		return nil, err
	}
	if err := svc.Remove(ctx, user, req.Msg.GetAppId()); err != nil {
		return nil, fail(err)
	}
	return connect.NewResponse(&harnessv1.RemoveConnectedAppResponse{}), nil
}

func appMessage(st AppStatus) *harnessv1.ConnectedApp {
	m := &harnessv1.ConnectedApp{Id: st.App.ID, Name: st.App.Name, Description: st.App.Description, McpServerIds: st.App.MCPServers,
		Status: harnessv1.ConnectedAppStatus_CONNECTED_APP_STATUS_NOT_CONNECTED, CredentialType: harnessv1.CredentialType_CREDENTIAL_TYPE_TOKEN}
	if st.App.Type == TypeOAuth {
		m.CredentialType = harnessv1.CredentialType_CREDENTIAL_TYPE_OAUTH
	}
	switch st.State {
	case StateConnected:
		m.Status = harnessv1.ConnectedAppStatus_CONNECTED_APP_STATUS_CONNECTED
	case StateExpired:
		m.Status = harnessv1.ConnectedAppStatus_CONNECTED_APP_STATUS_EXPIRED
	}
	if r := st.Row; r != nil {
		m.Scopes = decodeStrings(r.Scopes)
		m.AccountName = r.AccountName
		m.AddedAt = timestamppb.New(r.AddedAt.Time)
		if r.LastUsedAt.Valid {
			m.LastUsedAt = timestamppb.New(r.LastUsedAt.Time)
		}
		if r.RejectedAt.Valid {
			m.RejectedAt = timestamppb.New(r.RejectedAt.Time)
		}
	}
	return m
}
