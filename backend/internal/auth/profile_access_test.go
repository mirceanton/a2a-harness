package auth

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	harnessv1 "github.com/mirceanton/a2a-harness/backend/gen/harness/v1"
	"github.com/mirceanton/a2a-harness/backend/gen/harness/v1/harnessv1connect"
	"github.com/mirceanton/a2a-harness/backend/internal/access"
	"github.com/mirceanton/a2a-harness/backend/internal/server"
	"gopkg.in/yaml.v3"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

// A model as deployed on llm-gw: callable with the client role model.<name>.
const accessTestModel = `
apiVersion: agentgateway.dev/v1alpha1
kind: AgentgatewayModel
metadata: {name: example-model, namespace: ai-system}
spec:
  provider: Custom
  baseURL: https://api.example.com/v1
  parentRefs:
  - {group: gateway.networking.k8s.io, kind: Gateway, name: agentgateway, sectionName: llm}
  policies:
    authorization:
      action: Allow
      policy:
        matchExpressions:
        - request.path == "/v1/models"
        - '("model." + llmRequest.model) in jwt.resource_access["agentgateway"].roles'
`

type staticPolicies struct{ objects *access.Objects }

func (s staticPolicies) Read(context.Context) (*access.Objects, error) { return s.objects, nil }

func accessTestService(t *testing.T) *access.Service {
	t.Helper()
	var doc map[string]any
	if err := yaml.Unmarshal([]byte(accessTestModel), &doc); err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(doc)
	var obj map[string]any
	if err := json.Unmarshal(b, &obj); err != nil {
		t.Fatal(err)
	}
	identity := func(ctx context.Context) ([]string, bool) {
		user, ok := FromContext(ctx)
		return user.Roles, ok
	}
	clients := func(ctx context.Context) map[string][]string {
		user, _ := FromContext(ctx)
		return user.ClientRoles
	}
	svc, err := access.NewService(staticPolicies{&access.Objects{Models: []unstructured.Unstructured{{Object: obj}}}}, identity, access.WithClientRoles(clients))
	if err != nil {
		t.Fatal(err)
	}
	return svc
}

// profileServer serves the real Connect ProfileService handler (with the production auth interceptor) over HTTP.
// A middleware stands in for the session: the X-Test-Roles header becomes the signed-in user's roles.
func profileServer(t *testing.T, h profileHandler) harnessv1connect.ProfileServiceClient {
	t.Helper()
	handler := server.ServiceHandler([]connect.ServerInterceptor{Interceptor()}, func(s *connect.Server) {
		harnessv1connect.RegisterProfileServiceHandler(s, h)
	})
	mux := http.NewServeMux()
	mux.Handle("/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if roles := r.Header.Get("X-Test-Roles"); roles != "" {
			user := User{ID: "u", Subject: "alice", Roles: strings.Split(roles, ",")}
			if client := r.Header.Get("X-Test-Client-Roles"); client != "" {
				user.ClientRoles = map[string][]string{"agentgateway": strings.Split(client, ",")}
			}
			r = r.WithContext(context.WithValue(r.Context(), identityKey{}, identity{user: user}))
		}
		handler.ServeHTTP(w, r)
	}))
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return harnessv1connect.NewProfileServiceClient(connect.NewClient(connecthttp.NewTransport(srv.Client(), srv.URL, connecthttp.WithReadMaxBytes(0))))
}

func listAccessAs(t *testing.T, c harnessv1connect.ProfileServiceClient, realm, client string) (*harnessv1.ListAccessResponse, error) {
	t.Helper()
	ctx, info := connect.NewClientContext(t.Context())
	info.RequestHeader().Set("X-Test-Roles", realm)
	info.RequestHeader().Set("X-Test-Client-Roles", client)
	res, err := c.ListAccess(ctx, &harnessv1.ListAccessRequest{})
	if err != nil {
		return nil, err
	}
	return res, nil
}

func listAccess(t *testing.T, c harnessv1connect.ProfileServiceClient, roles string) (*harnessv1.ListAccessResponse, error) {
	t.Helper()
	ctx, info := connect.NewClientContext(t.Context())
	if roles != "" {
		info.RequestHeader().Set("X-Test-Roles", roles)
	}
	res, err := c.ListAccess(ctx, &harnessv1.ListAccessRequest{})
	if err != nil {
		return nil, err
	}
	return res, nil
}

// ListAccess used to fall through to the generated Unimplemented stub because nothing delegated to the access
// service; the unit tests called the service directly and missed it. These go through the real handler.
func TestProfileListAccessThroughConnectHandler(t *testing.T) {
	svc := accessTestService(t)
	client := profileServer(t, profileHandler{access: func() AccessService { return svc }})

	res, err := listAccessAs(t, client, "other,realm-role", "model.example-model")
	if err != nil {
		t.Fatalf("ListAccess: %v", err)
	}
	var found *harnessv1.AccessEntry
	for _, e := range res.GetEntries() {
		if e.GetKind() == harnessv1.AccessKind_ACCESS_KIND_MODEL && e.GetModel().GetId() == "example-model" {
			found = e
		}
	}
	if found == nil {
		t.Fatalf("the user's model role granted no model entry: %v", res.GetEntries())
	}
	if roles := found.GetGrantingRoles(); len(roles) != 1 || roles[0] != "model.example-model" {
		t.Fatalf("granting roles = %v", roles)
	}
	if len(res.GetRoles()) != 2 {
		t.Fatalf("roles echoed = %v", res.GetRoles())
	}

	// A user without the role sees no such entry (denied items are omitted).
	res, err = listAccessAs(t, client, "unrelated", "model.something-else")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range res.GetEntries() {
		if e.GetModel().GetId() == "example-model" {
			t.Fatalf("a user without model.example-model was granted it: %v", e)
		}
	}

	if _, err = listAccess(t, client, ""); connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Fatalf("anonymous ListAccess = %v", err)
	}
}

// The gateway gates models on a CLIENT role (jwt.resource_access["agentgateway"].roles). A holder sees the model
// with that role as the granting role; a realm role of the same name does not count, as at the gateway.
func TestProfileListAccessEvaluatesClientRolesLikeTheGateway(t *testing.T) {
	svc := accessTestService(t)
	client := profileServer(t, profileHandler{access: func() AccessService { return svc }})
	has := func(res *harnessv1.ListAccessResponse) *harnessv1.AccessEntry {
		for _, e := range res.GetEntries() {
			if e.GetModel().GetId() == "example-model" {
				return e
			}
		}
		return nil
	}
	res, err := listAccessAs(t, client, "agent.ai-agents.x", "model.example-model")
	if err != nil {
		t.Fatal(err)
	}
	e := has(res)
	if e == nil || len(e.GetGrantingRoles()) != 1 || e.GetGrantingRoles()[0] != "model.example-model" {
		t.Fatalf("client-role holder: %v", res.GetEntries())
	}
	if res, err = listAccessAs(t, client, "agent.ai-agents.x", "model.other"); err != nil || has(res) != nil {
		t.Fatalf("a different client role granted the model: %v %v", res.GetEntries(), err)
	}
	if res, err = listAccessAs(t, client, "model.example-model", "other"); err != nil || has(res) != nil {
		t.Fatalf("a realm role of the same name must not satisfy a client-role policy: %v %v", res.GetEntries(), err)
	}
}

func TestClientRolesComeFromTheGatewayClientOnly(t *testing.T) {
	payload := base64.RawURLEncoding.EncodeToString([]byte(`{"realm_access":{"roles":["a"]},"resource_access":{"agentgateway":{"roles":["model.x","model.y"]},"harness":{"roles":["h"]},"account":{"roles":["manage"]}}}`))
	token := "h." + payload + ".s"
	got := clientRoles(token, "agentgateway")
	if len(got) != 1 || !slices.Equal(got["agentgateway"], []string{"model.x", "model.y"}) {
		t.Fatalf("%v", got)
	}
	if len(clientRoles(token, "missing")) != 0 || len(clientRoles("garbage", "agentgateway")) != 0 {
		t.Fatal("unexpected roles")
	}
	// The user's own flat roles are unchanged: realm plus this app's client, not the gateway client.
	if r := tokenRoles(token, "harness"); !slices.Equal(r, []string{"a", "h"}) {
		t.Fatalf("%v", r)
	}
}

func TestProfileListAccessUnavailableIsNotUnimplemented(t *testing.T) {
	for name, h := range map[string]profileHandler{
		"not wired":      {},
		"cluster not up": {access: func() AccessService { return nil }},
	} {
		_, err := listAccess(t, profileServer(t, h), "model.example-model")
		if connect.CodeOf(err) != connect.CodeUnavailable {
			t.Errorf("%s: code = %v (%v), want unavailable", name, connect.CodeOf(err), err)
		}
	}
}
