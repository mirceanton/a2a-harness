package credentials

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"github.com/google/uuid"
	"github.com/mirceanton/a2a-harness/backend/internal/server"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	harnessv1 "github.com/mirceanton/a2a-harness/backend/gen/harness/v1"
	"github.com/mirceanton/a2a-harness/backend/gen/harness/v1/harnessv1connect"
)

type userKey struct{}

// rpcClient serves the handler over HTTP with the user taken from a test header.
func rpcClient(t *testing.T, svc *Service) (harnessv1connect.ConnectedAppServiceClient, *recorder) {
	t.Helper()
	identity := func(ctx context.Context) (uuid.UUID, error) {
		if u, ok := ctx.Value(userKey{}).(uuid.UUID); ok {
			return u, nil
		}
		return uuid.Nil, errors.New("anonymous")
	}
	h := server.ServiceHandler(nil, func(s *connect.Server) {
		harnessv1connect.RegisterConnectedAppServiceHandler(s, &handler{svc: svc, identity: identity})
	})
	mux := http.NewServeMux()
	mux.Handle("/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if id, err := uuid.Parse(r.Header.Get("X-Test-User")); err == nil {
			r = r.WithContext(context.WithValue(r.Context(), userKey{}, id))
		}
		h.ServeHTTP(w, r)
	}))
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	rec := &recorder{}
	return harnessv1connect.NewConnectedAppServiceClient(connect.NewClient(connecthttp.NewTransport(srv.Client(), srv.URL, connecthttp.WithReadMaxBytes(0)), rec.Wrap)), rec
}

// recorder keeps every response message and header so tests can scan them.
type recorder struct {
	messages []proto.Message
	headers  []*connect.Header
	errs     []error
}

func (r *recorder) Wrap(next connect.ClientFunc) connect.ClientFunc {
	return func(ctx context.Context, spec connect.Spec) (connect.ClientStream, error) {
		stream, err := next(ctx, spec)
		if err != nil {
			r.errs = append(r.errs, err)
			return nil, err
		}
		info, _ := connect.CallInfoForClientContext(ctx)
		return &recordingStream{ClientStream: stream, rec: r, info: info}, nil
	}
}

type recordingStream struct {
	connect.ClientStream
	rec  *recorder
	info *connect.CallInfo
}

func (s *recordingStream) Receive(msg any) error {
	err := s.ClientStream.Receive(msg)
	if err != nil {
		if !errors.Is(err, io.EOF) {
			s.rec.errs = append(s.rec.errs, err)
		}
		return err
	}
	s.rec.messages = append(s.rec.messages, msg.(proto.Message))
	s.rec.headers = append(s.rec.headers, s.info.ResponseHeader())
	return nil
}

func asUser[T any](ctx context.Context, u uuid.UUID, msg *T) (context.Context, *T) {
	ctx, info := connect.NewClientContext(ctx)
	info.RequestHeader().Set("X-Test-User", u.String())
	return ctx, msg
}

func TestConnectedAppRPCs(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	alice := newUser(t, f.pool, "alice")
	client, rec := rpcClient(t, f.svc)
	f.p.addToken(grafanaToken, "alice-grafana")

	list := func(size int32, tok string) *harnessv1.ListConnectedAppsResponse {
		res, err := client.ListConnectedApps(asUser(ctx, alice, &harnessv1.ListConnectedAppsRequest{PageSize: size, PageToken: tok}))
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	first := list(0, "")
	if len(first.Apps) != 2 || first.Apps[0].Id != "github" || first.Apps[0].CredentialType != harnessv1.CredentialType_CREDENTIAL_TYPE_OAUTH ||
		first.Apps[1].Status != harnessv1.ConnectedAppStatus_CONNECTED_APP_STATUS_NOT_CONNECTED || first.Apps[1].McpServerIds[0] != "grafana" {
		t.Fatalf("initial list = %v", first)
	}
	if p1 := list(1, ""); len(p1.Apps) != 1 || p1.NextPageToken == "" {
		t.Errorf("page 1 = %v", p1)
	} else if p2 := list(1, p1.NextPageToken); len(p2.Apps) != 1 || p2.Apps[0].Id != "grafana" || p2.NextPageToken != "" {
		t.Errorf("page 2 = %v", p2)
	}
	if _, err := client.ListConnectedApps(asUser(ctx, alice, &harnessv1.ListConnectedAppsRequest{PageToken: "x"})); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("bad page token: %v", err)
	}

	add, err := client.AddToken(asUser(ctx, alice, &harnessv1.AddTokenRequest{AppId: "grafana", Token: grafanaToken}))
	if err != nil {
		t.Fatal(err)
	}
	if a := add.App; a.Status != harnessv1.ConnectedAppStatus_CONNECTED_APP_STATUS_CONNECTED || a.AccountName != "alice-grafana" || a.AddedAt == nil {
		t.Errorf("added app = %v", a)
	}
	if _, err := client.AddToken(asUser(ctx, alice, &harnessv1.AddTokenRequest{AppId: "grafana", Token: grafanaToken})); connect.CodeOf(err) != connect.CodeAlreadyExists {
		t.Errorf("duplicate add: %v", err)
	}
	if _, err := client.AddToken(asUser(ctx, alice, &harnessv1.AddTokenRequest{AppId: "grafana", Token: "has a space " + grafanaToken})); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("invalid token: %v", err)
	}
	if _, err := client.AddToken(asUser(ctx, alice, &harnessv1.AddTokenRequest{AppId: "ghost", Token: "x"})); connect.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("unknown app: %v", err)
	}
	if _, err := client.ReplaceToken(asUser(ctx, alice, &harnessv1.ReplaceTokenRequest{AppId: "grafana", Token: "glsa_wrong"})); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("rejected replacement: %v", err)
	}
	f.p.addToken("glsa_replacement_SECRET", "alice-grafana")
	if _, err := client.ReplaceToken(asUser(ctx, alice, &harnessv1.ReplaceTokenRequest{AppId: "grafana", Token: "glsa_replacement_SECRET"})); err != nil {
		t.Fatal(err)
	}

	test, err := client.TestConnectedApp(asUser(ctx, alice, &harnessv1.TestConnectedAppRequest{AppId: "grafana"}))
	if err != nil || !test.Success {
		t.Fatalf("test = %v %v", test, err)
	}
	f.p.revoke("glsa_replacement_SECRET")
	test, err = client.TestConnectedApp(asUser(ctx, alice, &harnessv1.TestConnectedAppRequest{AppId: "grafana"}))
	if err != nil || test.Success || test.App.Status != harnessv1.ConnectedAppStatus_CONNECTED_APP_STATUS_EXPIRED || test.App.RejectedAt == nil {
		t.Fatalf("revoked test = %v %v", test, err)
	}
	if _, err := client.TestConnectedApp(asUser(ctx, alice, &harnessv1.TestConnectedAppRequest{AppId: "github"})); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("test of an unconnected app: %v", err)
	}

	oauthCtx, oauthInfo := connect.NewClientContext(ctx)
	oauthInfo.RequestHeader().Set("X-Test-User", alice.String())
	oauth, err := client.StartOAuth(oauthCtx, &harnessv1.StartOAuthRequest{AppId: "github"})
	if err != nil || !strings.HasPrefix(oauth.AuthorizationUrl, f.p.srv.URL+"/authorize?") {
		t.Fatalf("StartOAuth = %v %v", oauth, err)
	}
	if c := oauthInfo.ResponseHeader().Values("Set-Cookie"); len(c) != 1 || !strings.HasPrefix(c[0], stateCookie+"=") {
		t.Errorf("state cookie header = %v", c)
	}
	if _, err := client.StartOAuth(asUser(ctx, alice, &harnessv1.StartOAuthRequest{AppId: "grafana"})); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("OAuth for a token app: %v", err)
	}

	if _, err := client.RemoveConnectedApp(asUser(ctx, alice, &harnessv1.RemoveConnectedAppRequest{AppId: "grafana"})); err != nil {
		t.Fatal(err)
	}
	if after := list(0, ""); after.Apps[1].Status != harnessv1.ConnectedAppStatus_CONNECTED_APP_STATUS_NOT_CONNECTED || after.Apps[1].AddedAt != nil {
		t.Errorf("after remove: %v", after.Apps[1])
	}

	// Authentication is required, and users only ever see their own connections.
	if _, err := client.ListConnectedApps(ctx, &harnessv1.ListConnectedAppsRequest{}); connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Errorf("anonymous: %v", err)
	}
	bob := newUser(t, f.pool, "bob")
	if res, _ := client.ListConnectedApps(asUser(ctx, bob, &harnessv1.ListConnectedAppsRequest{})); res.Apps[1].AddedAt != nil {
		t.Error("Bob sees Alice's connection")
	}

	// No response, header, error or log line carries a token.
	secrets := []string{grafanaToken, "glsa_replacement_SECRET", "glsa_wrong", "SECRET"}
	for _, m := range rec.messages {
		raw, _ := proto.Marshal(m)
		js, _ := protojson.Marshal(m)
		for _, s := range secrets {
			if strings.Contains(string(raw), s) || strings.Contains(string(js), s) {
				t.Errorf("%T contains %q", m, s)
			}
		}
	}
	for _, h := range rec.headers {
		for k, v := range h.All() {
			for _, s := range secrets {
				if strings.Contains(strings.Join(v, ","), s) {
					t.Errorf("header %s contains %q", k, s)
				}
			}
		}
	}
	for _, e := range rec.errs {
		for _, s := range secrets {
			if strings.Contains(e.Error(), s) {
				t.Errorf("error %q contains a token", e)
			}
		}
	}
	for _, s := range secrets {
		if strings.Contains(f.log.String(), s) {
			t.Errorf("log contains %q", s)
		}
	}
}

func TestStoreNotConfigured(t *testing.T) {
	client, _ := rpcClient(t, nil)
	_, err := client.ListConnectedApps(asUser(context.Background(), uuid.New(), &harnessv1.ListConnectedAppsRequest{}))
	if connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("err = %v", err)
	}
}

// TestNoRPCResponseCanCarryAToken walks every response message of ConnectedAppService, recursively. A field
// that could hold a credential fails the test, so adding one later is a conscious decision.
func TestNoRPCResponseCanCarryAToken(t *testing.T) {
	// Fields that look token-like but are not credentials.
	// credential_type is an enum (TOKEN or OAUTH); authorization_url is the provider's authorize URL (client id,
	// state and PKCE challenge, never a token).
	allowed := map[protoreflect.FullName]bool{
		"harness.v1.ListConnectedAppsResponse.next_page_token": true,
		"harness.v1.ConnectedApp.credential_type":              true,
		"harness.v1.StartOAuthResponse.authorization_url":      true,
	}
	suspicious := []string{"token", "secret", "credential", "password", "authorization", "bearer", "key"}
	svc := harnessv1.File_harness_v1_connected_app_proto.Services().ByName("ConnectedAppService")
	seen := map[protoreflect.FullName]bool{}
	var walk func(protoreflect.MessageDescriptor)
	walk = func(m protoreflect.MessageDescriptor) {
		if seen[m.FullName()] {
			return
		}
		seen[m.FullName()] = true
		for i := 0; i < m.Fields().Len(); i++ {
			fd := m.Fields().Get(i)
			name := strings.ToLower(string(fd.Name()))
			for _, bad := range suspicious {
				if strings.Contains(name, bad) && !allowed[fd.FullName()] {
					t.Errorf("response field %s may carry a credential", fd.FullName())
				}
			}
			if fd.Kind() == protoreflect.BytesKind {
				t.Errorf("response field %s is bytes", fd.FullName())
			}
			if fd.Message() != nil {
				walk(fd.Message())
			}
		}
	}
	for i := 0; i < svc.Methods().Len(); i++ {
		walk(svc.Methods().Get(i).Output())
	}
	if len(seen) < 6 {
		t.Fatalf("walked only %d messages", len(seen))
	}
}
