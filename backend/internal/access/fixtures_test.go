package access

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	harnessv1 "github.com/mirceanton/a2a-harness/backend/gen/harness/v1"
	"gopkg.in/yaml.v3"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic/fake"
)

// loadTestdata reads every YAML document under the given testdata roots and
// keeps the four kinds the ClusterReader lists. The fixtures are the actual
// reference manifests from examples/agentgateway plus the gitops identity
// bundle and extra cases (second model, broken policies, deny-wins server).
func loadTestdata(t *testing.T, roots ...string) []unstructured.Unstructured {
	t.Helper()
	var out []unstructured.Unstructured
	for _, root := range roots {
		err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() || filepath.Ext(path) != ".yaml" {
				return err
			}
			f, err := os.Open(path)
			if err != nil {
				return err
			}
			defer func() { _ = f.Close() }()
			dec := yaml.NewDecoder(f)
			for {
				var doc map[string]any
				if err := dec.Decode(&doc); err != nil {
					if errors.Is(err, io.EOF) {
						break
					}
					return err
				}
				if doc == nil {
					continue
				}
				// Normalize to JSON types so unstructured helpers behave
				// exactly as they do against the API server.
				b, err := json.Marshal(doc)
				if err != nil {
					return err
				}
				var obj map[string]any
				if err := json.Unmarshal(b, &obj); err != nil {
					return err
				}
				u := unstructured.Unstructured{Object: obj}
				switch u.GetKind() {
				case "AgentgatewayPolicy", "AgentgatewayBackend", "AgentgatewayModel", "HTTPRoute":
					out = append(out, u)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatalf("load testdata %s: %v", root, err)
		}
	}
	return out
}

func gvrForKind(kind string) schema.GroupVersionResource {
	switch kind {
	case "AgentgatewayPolicy":
		return policyGVR
	case "AgentgatewayBackend":
		return backendGVR
	case "AgentgatewayModel":
		return modelGVR
	default:
		return routeGVR
	}
}

// fakeClient loads the fixtures into a fake dynamic client, exercising the
// real ClusterReader code path without a cluster.
func fakeClient(t *testing.T, objs []unstructured.Unstructured) *fake.FakeDynamicClient {
	t.Helper()
	scheme := runtime.NewScheme()
	listKinds := map[schema.GroupVersionResource]string{
		policyGVR:  "AgentgatewayPolicyList",
		backendGVR: "AgentgatewayBackendList",
		modelGVR:   "AgentgatewayModelList",
		routeGVR:   "HTTPRouteList",
	}
	client := fake.NewSimpleDynamicClientWithCustomListKinds(scheme, listKinds)
	for i := range objs {
		u := objs[i]
		if err := client.Tracker().Create(gvrForKind(u.GetKind()), &u, u.GetNamespace()); err != nil {
			t.Fatalf("track %s %s: %v", u.GetKind(), u.GetName(), err)
		}
	}
	return client
}

func testReader(t *testing.T) *ClusterReader {
	t.Helper()
	return NewClusterReaderFromClient(fakeClient(t, loadTestdata(t, "testdata/agentgateway", "testdata/extra")))
}

func identityFor(roles []string) Identity {
	return func(context.Context) ([]string, bool) { return roles, true }
}

type stubCatalog struct {
	agents []CatalogAgent
	err    error
}

func (s stubCatalog) ListAgents(context.Context) ([]CatalogAgent, error) { return s.agents, s.err }

func testCatalog() stubCatalog {
	return stubCatalog{agents: []CatalogAgent{
		{Namespace: "ai-agents", Name: "cluster-doctor", Info: &harnessv1.Agent{
			Name: "cluster-doctor", DisplayName: "Cluster Doctor", Kind: harnessv1.AgentKind_AGENT_KIND_AGENT,
			ModelId: "deepseek-v4.1-flash",
		}},
		{Namespace: "ai-agents", Name: "infra-team", Info: &harnessv1.Agent{
			Name: "infra-team", DisplayName: "Infra Team", Kind: harnessv1.AgentKind_AGENT_KIND_TEAM,
			ModelId: "example-model", MemberNames: []string{"cluster-doctor"},
		}},
		{Name: "streamarr"}, // namespace defaults to ai-agents, no display info
	}}
}

// countingReader counts reads and can be switched to failing, for the cache
// and stale-on-error tests.
type countingReader struct {
	inner PolicyReader
	reads atomic.Int32
	fail  atomic.Bool
}

func (r *countingReader) Read(ctx context.Context) (*Objects, error) {
	r.reads.Add(1)
	if r.fail.Load() {
		return nil, errors.New("cluster unreachable")
	}
	return r.inner.Read(ctx)
}

// entryIndex keys entries by "<kind>/<id>" for assertions.
func entryIndex(entries []*harnessv1.AccessEntry) map[string]*harnessv1.AccessEntry {
	m := make(map[string]*harnessv1.AccessEntry, len(entries))
	for _, e := range entries {
		m[e.GetKind().String()+"/"+e.GetId()] = e
	}
	return m
}
