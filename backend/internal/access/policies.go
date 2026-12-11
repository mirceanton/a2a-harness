package access

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

// Objects is the raw gateway configuration the parser works on: the four
// kinds that carry authorization rules and the items they guard.
type Objects struct {
	Policies []unstructured.Unstructured // agentgateway.dev/v1alpha1 AgentgatewayPolicy
	Backends []unstructured.Unstructured // agentgateway.dev/v1alpha1 AgentgatewayBackend
	Models   []unstructured.Unstructured // agentgateway.dev/v1alpha1 AgentgatewayModel
	Routes   []unstructured.Unstructured // gateway.networking.k8s.io/v1 HTTPRoute
}

// PolicyReader fetches the gateway configuration. ClusterReader implements it
// with a dynamic client; tests load the reference YAML into a fake client.
type PolicyReader interface {
	Read(ctx context.Context) (*Objects, error)
}

// ruleSet is the compiled authorization attached to one item. err is set when
// a policy could not be parsed or compiled: the item is then reported as
// unknown with that reason, never silently granted or dropped.
type ruleSet struct {
	allow []compiledRule
	deny  []compiledRule
	err   string
}

func (rs *ruleSet) merge(other ruleSet) {
	rs.allow = append(rs.allow, other.allow...)
	rs.deny = append(rs.deny, other.deny...)
	if rs.err == "" {
		rs.err = other.err
	}
}

type modelItem struct {
	name     string
	provider string // display route: "agentgateway / <provider>"
	rules    ruleSet
}

type mcpItem struct {
	target         string // the <target> in mcp.<target> / tool.<target>.<tool>
	credentialMode string // "agent" (static key), "user" (credential service) or ""
	rules          ruleSet
}

// snapshot is the parsed, CEL-compiled policy state, cached with a TTL.
type snapshot struct {
	models   []modelItem
	mcps     []mcpItem
	a2aFound bool // an A2A HTTPRoute exists
	a2aRules ruleSet
}

// policyCache caches the parsed snapshot. On refresh failure the last good
// snapshot keeps serving (with a warning); only a cold failure propagates.
type policyCache struct {
	reader PolicyReader
	ttl    time.Duration
	logger *slog.Logger

	mu       sync.Mutex
	cached   *snapshot
	cachedAt time.Time
}

func (c *policyCache) get(ctx context.Context) (*snapshot, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cached != nil && time.Since(c.cachedAt) < c.ttl {
		return c.cached, nil
	}
	objs, err := c.reader.Read(ctx)
	if err != nil {
		if c.cached != nil {
			c.logger.Warn("access: policy refresh failed, serving cached policies", "error", err)
			return c.cached, nil
		}
		return nil, fmt.Errorf("read gateway policies: %w", err)
	}
	snap, err := parseObjects(objs)
	if err != nil {
		if c.cached != nil {
			c.logger.Warn("access: policy parse failed, serving cached policies", "error", err)
			return c.cached, nil
		}
		return nil, err
	}
	c.cached = snap
	c.cachedAt = time.Now()
	return snap, nil
}
