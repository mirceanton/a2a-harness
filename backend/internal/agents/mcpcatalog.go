package agents

import (
	"context"
	"errors"
	"net/url"
	"sort"
	"sync"
	"time"

	harnessv1 "github.com/mirceanton/a2a-harness/backend/gen/harness/v1"
	"github.com/mirceanton/a2a-harness/backend/internal/agents/catalog"
	"github.com/mirceanton/a2a-harness/gitops/check"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

var errNoCatalog = errors.New("the agent catalog is not available")

var remoteMCPGVR = schema.GroupVersionResource{Group: catalog.Group, Version: catalog.Version, Resource: "remotemcpservers"}

// Modes maps an MCP server to its credential mode ("agent" or "user") as the gateway config says (access.LazyModes).
type Modes func(ctx context.Context) (map[string]string, error)

// mcpCatalog lists the gateway's MCP servers and their tools from the cluster: every RemoteMCPServer that points at
// https://<gateway>/mcp/<server> is one use of the server, and the tools Kagent discovered are the server's tools.
// Servers whose discovery is disabled (user-mode servers called with the caller's token) have no discovered list;
// their tools are read from the agents that already bind them.
type mcpCatalog struct {
	cat   func() *catalog.Catalog
	modes Modes
	ttl   time.Duration
	now   func() time.Time

	mu   sync.Mutex
	at   time.Time
	list []*harnessv1.McpServer
}

func (m *mcpCatalog) servers(ctx context.Context) ([]*harnessv1.McpServer, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.list != nil && m.now().Sub(m.at) < m.ttl {
		return m.list, nil
	}
	cat := m.cat()
	if cat == nil {
		return nil, errNoCatalog
	}
	type server struct {
		desc       string
		tools      map[string]string
		discovered bool // Kagent listed this server's tools
	}
	byName := map[string]*server{}
	remoteToGW := map[string]string{} // RemoteMCPServer name -> gateway server
	for _, ns := range cat.Namespaces() {
		l, err := cat.Dynamic().Resource(remoteMCPGVR).Namespace(ns).List(ctx, metav1.ListOptions{})
		if err != nil {
			return nil, err
		}
		for i := range l.Items {
			o := &l.Items[i]
			rawURL, _, _ := unstructured.NestedString(o.Object, "spec", "url")
			u, err := url.Parse(rawURL)
			if err != nil {
				continue
			}
			mm := gatewayServer.FindStringSubmatch(u.Path)
			if mm == nil {
				continue
			}
			gw := mm[1]
			remoteToGW[o.GetName()] = gw
			sv := byName[gw]
			if sv == nil {
				sv = &server{tools: map[string]string{}}
				byName[gw] = sv
			}
			if d, _, _ := unstructured.NestedString(o.Object, "spec", "description"); d != "" && sv.desc == "" {
				sv.desc = d
			}
			disc, _, _ := unstructured.NestedSlice(o.Object, "status", "discoveredTools")
			for _, t := range disc {
				tm, _ := t.(map[string]any)
				if n := asStr(tm["name"]); n != "" {
					sv.tools[n] = firstLine(asStr(tm["description"]))
					sv.discovered = true
				}
			}
		}
	}
	// Tools bound by agents, for servers without a discovered list.
	if entries, err := cat.List(ctx, nil); err == nil {
		for _, e := range entries {
			for _, sel := range e.Tools {
				gw, ok := remoteToGW[sel.GetServerId()]
				if !ok || byName[gw].discovered {
					continue
				}
				for _, n := range sel.GetToolNames() {
					byName[gw].tools[n] = ""
				}
			}
		}
	}
	var modes map[string]string
	if m.modes != nil {
		modes, _ = m.modes(ctx)
	}
	names := make([]string, 0, len(byName))
	for n := range byName {
		names = append(names, n)
	}
	sort.Strings(names)
	out := make([]*harnessv1.McpServer, 0, len(names))
	for _, n := range names {
		sv := byName[n]
		ms := &harnessv1.McpServer{Id: n, Name: n, Description: sv.desc, CredentialMode: modes[n]}
		tn := make([]string, 0, len(sv.tools))
		for t := range sv.tools {
			tn = append(tn, t)
		}
		sort.Strings(tn)
		for _, t := range tn {
			ms.Tools = append(ms.Tools, &harnessv1.Tool{Name: t, Description: sv.tools[t]})
		}
		out = append(out, ms)
	}
	m.list, m.at = out, m.now()
	return out, nil
}

func firstLine(s string) string {
	for i, r := range s {
		if r == '\n' {
			return s[:i]
		}
	}
	return s
}

// checkCatalog is the catalog the GitOps checker validates server and tool references against.
func checkCatalog(servers []*harnessv1.McpServer) *check.Catalog {
	c := &check.Catalog{}
	for _, s := range servers {
		cs := check.CatalogServer{Name: s.GetId()}
		for _, t := range s.GetTools() {
			cs.Tools = append(cs.Tools, t.GetName())
		}
		c.Servers = append(c.Servers, cs)
	}
	return c
}
