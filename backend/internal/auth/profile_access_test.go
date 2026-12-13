package auth

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"connectrpc.com/connect"
	harnessv1 "github.com/mirceanton/a2a-harness/backend/gen/harness/v1"
	"github.com/mirceanton/a2a-harness/backend/gen/harness/v1/harnessv1connect"
	"github.com/mirceanton/a2a-harness/backend/internal/access"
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
	svc, err := access.NewService(staticPolicies{&access.Objects{Models: []unstructured.Unstructured{{Object: obj}}}}, identity)
	if err != nil {
		t.Fatal(err)
	}
	return svc
}

// profileServer serves the real Connect ProfileService handler (with the production auth interceptor) over HTTP.
// A middleware stands in for the session: the X-Test-Roles header becomes the signed-in user's roles.
func profileServer(t *testing.T, h profileHandler) harnessv1connect.ProfileServiceClient {
	t.Helper()
	path, handler := harnessv1connect.NewProfileServiceHandler(h, connect.WithInterceptors(Interceptor()))
	mux := http.NewServeMux()
	mux.Handle(path, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if roles := r.Header.Get("X-Test-Roles"); roles != "" {
			user := User{ID: "u", Subject: "alice", Roles: strings.Split(roles, ",")}
			r = r.WithContext(context.WithValue(r.Context(), identityKey{}, identity{user: user}))
		}
		handler.ServeHTTP(w, r)
	}))
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return harnessv1connect.NewProfileServiceClient(srv.Client(), srv.URL)
}

func listAccess(t *testing.T, c harnessv1connect.ProfileServiceClient, roles string) (*harnessv1.ListAccessResponse, error) {
	t.Helper()
	req := connect.NewRequest(&harnessv1.ListAccessRequest{})
	if roles != "" {
		req.Header().Set("X-Test-Roles", roles)
	}
	res, err := c.ListAccess(t.Context(), req)
	if err != nil {
		return nil, err
	}
	return res.Msg, nil
}

// ListAccess used to fall through to the generated Unimplemented stub because nothing delegated to the access
// service; the unit tests called the service directly and missed it. These go through the real handler.
func TestProfileListAccessThroughConnectHandler(t *testing.T) {
	svc := accessTestService(t)
	client := profileServer(t, profileHandler{access: func() AccessService { return svc }})

	res, err := listAccess(t, client, "model.example-model,other")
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
	res, err = listAccess(t, client, "unrelated")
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
