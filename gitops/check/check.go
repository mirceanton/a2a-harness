// Package check implements the semantic GitOps checks that run next to
// kubeconform on every agents/teams PR: members exist and are not teams,
// nesting is at most one level, referenced MCP servers/tools/credentials
// exist, names are unique and the harness annotations are well-formed.
package check

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// Catalog is the owner's MCP catalog (T28 builds it from the cluster):
// the servers registered in Git and the tools each one exposes.
type Catalog struct {
	Servers []CatalogServer `json:"servers"`
}

// CatalogServer is one MCP server. Role is the shared Keycloak role, when
// the server uses one (per-tool servers list roles on the tools instead).
type CatalogServer struct {
	Name  string   `json:"name"`
	Role  string   `json:"role,omitempty"`
	Tools []string `json:"tools"`
}

// LoadCatalog reads a catalog from a file path or an http(s) URL.
func LoadCatalog(loc string) (*Catalog, error) {
	var data []byte
	if strings.HasPrefix(loc, "http://") || strings.HasPrefix(loc, "https://") {
		resp, err := http.Get(loc) //nolint:gosec // operator-supplied catalog URL
		if err != nil {
			return nil, fmt.Errorf("fetch catalog: %w", err)
		}
		defer func() { _ = resp.Body.Close() }()
		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("fetch catalog: HTTP %d", resp.StatusCode)
		}
		data, err = io.ReadAll(resp.Body)
		if err != nil {
			return nil, err
		}
	} else {
		var err error
		data, err = os.ReadFile(loc)
		if err != nil {
			return nil, err
		}
	}
	var c Catalog
	if err := json.Unmarshal(data, &c); err != nil {
		return nil, fmt.Errorf("parse catalog: %w", err)
	}
	return &c, nil
}

// Options configures a check run.
type Options struct {
	Repo    string   // repo root: secret scan + relative issue paths
	Paths   []string // manifest roots relative to Repo (default: agents, teams)
	Catalog *Catalog // optional; without it tool checks are skipped with a warning
	// GatewayHosts are the hosts a ModelConfig with tokenPassthrough may send the caller's token to (the model
	// gateway). Default: DefaultGatewayHosts.
	GatewayHosts []string
}

// DefaultNamespace is where agents live; objects without metadata.namespace are taken to be there (the bundle's
// kustomization.yaml sets it).
const DefaultNamespace = "ai-agents"

// DefaultGatewayHosts is the homelab's model gateway.
var DefaultGatewayHosts = []string{"llm-gw.home.mirceanton.com"}

// Issue is one finding. Severity is ERROR (fails the run) or WARN.
type Issue struct {
	Severity string
	File     string
	Message  string
}

type object struct {
	file        string
	apiVersion  string
	kind        string
	name        string
	namespace   string
	annotations map[string]string
	raw         map[string]any
}

func (o *object) key() string { return o.namespace + "/" + o.name }

type index struct {
	agents       map[string]*object
	templates    map[string]*object
	mcpServers   map[string]*object
	modelConfigs map[string]bool
	modelObjects []*object
	harnesses    map[string]bool
	secrets      map[string]bool
}

type runner struct {
	opts   Options
	issues []Issue
	idx    index
}

func (r *runner) errorf(file, format string, args ...any) {
	r.issues = append(r.issues, Issue{Severity: "ERROR", File: file, Message: fmt.Sprintf(format, args...)})
}

func (r *runner) warnf(file, format string, args ...any) {
	r.issues = append(r.issues, Issue{Severity: "WARN", File: file, Message: fmt.Sprintf(format, args...)})
}

var dnsSubdomain = regexp.MustCompile(`^[a-z0-9]([-a-z0-9.]*[a-z0-9])?$`)

// Run executes all checks and returns the findings in file order.
func Run(opts Options) ([]Issue, error) {
	if opts.Repo == "" {
		opts.Repo = "."
	}
	if len(opts.Paths) == 0 {
		opts.Paths = []string{"agents", "teams"}
	}
	if len(opts.GatewayHosts) == 0 {
		opts.GatewayHosts = DefaultGatewayHosts
	}
	r := &runner{
		opts: opts,
		idx: index{
			agents:       map[string]*object{},
			templates:    map[string]*object{},
			mcpServers:   map[string]*object{},
			modelConfigs: map[string]bool{},
			harnesses:    map[string]bool{},
			secrets:      map[string]bool{},
		},
	}
	if opts.Catalog == nil {
		r.warnf("-", "no MCP catalog provided (-catalog); skipping server/tool catalog checks")
	}
	if err := r.loadManifests(); err != nil {
		return nil, err
	}
	if err := r.scanSecrets(); err != nil {
		return nil, err
	}
	r.checkObjects()
	r.checkLayout()
	return r.issues, nil
}

func (r *runner) rel(p string) string {
	if rel, err := filepath.Rel(r.opts.Repo, p); err == nil {
		return rel
	}
	return p
}

func (r *runner) loadManifests() error {
	found := false
	for _, root := range r.opts.Paths {
		abs := filepath.Join(r.opts.Repo, root)
		if _, err := os.Stat(abs); os.IsNotExist(err) {
			continue // a repo may have only agents/ or only teams/
		}
		found = true
		err := filepath.WalkDir(abs, func(p string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() || (filepath.Ext(p) != ".yaml" && filepath.Ext(p) != ".yml") {
				return nil
			}
			return r.loadFile(p)
		})
		if err != nil {
			return fmt.Errorf("load manifests under %s: %w", root, err)
		}
	}
	if !found {
		return fmt.Errorf("none of the manifest paths %v exist under %s", r.opts.Paths, r.opts.Repo)
	}
	return nil
}

func (r *runner) loadFile(p string) error {
	data, err := os.ReadFile(p)
	if err != nil {
		return err
	}
	dec := yaml.NewDecoder(strings.NewReader(string(data)))
	for {
		var v any
		if err := dec.Decode(&v); err != nil {
			if err == io.EOF {
				return nil
			}
			r.errorf(r.rel(p), "invalid YAML: %v", err)
			return nil
		}
		m, ok := v.(map[string]any)
		if !ok || m == nil {
			continue
		}
		// kustomize.config.k8s.io Kustomization files are build config, not
		// cluster objects (no metadata); kubeconform skips them too.
		if av, _ := m["apiVersion"].(string); strings.HasPrefix(av, "kustomize.config.k8s.io/") {
			continue
		}
		o, err := parseObject(r.rel(p), m)
		if err != nil {
			r.errorf(r.rel(p), "%v", err)
			continue
		}
		r.add(o)
	}
}

func parseObject(file string, m map[string]any) (*object, error) {
	o := &object{file: file, raw: m}
	o.apiVersion, _ = m["apiVersion"].(string)
	o.kind, _ = m["kind"].(string)
	if o.kind == "" {
		return nil, fmt.Errorf("manifest has no kind")
	}
	md, _ := m["metadata"].(map[string]any)
	if md == nil {
		return nil, fmt.Errorf("%s has no metadata", o.kind)
	}
	o.name, _ = md["name"].(string)
	o.namespace, _ = md["namespace"].(string)
	if o.namespace == "" {
		// The bundles' kustomization.yaml sets the namespace, so hand-written manifests leave it out.
		o.namespace = DefaultNamespace
	}
	if o.name == "" {
		return nil, fmt.Errorf("%s has no metadata.name", o.kind)
	}
	if ann, ok := md["annotations"].(map[string]any); ok {
		o.annotations = map[string]string{}
		for k, v := range ann {
			s, _ := v.(string)
			o.annotations[k] = s
		}
	}
	return o, nil
}

func (r *runner) add(o *object) {
	if !dnsSubdomain.MatchString(o.name) || len(o.name) > 253 {
		r.errorf(o.file, "%s name %q is not a valid DNS subdomain (lowercase letters, digits, '-', '.')", o.kind, o.name)
	}
	switch {
	case o.kind == "Agent" && strings.HasPrefix(o.apiVersion, "api.kagent.dev/"):
		if prev, dup := r.idx.agents[o.key()]; dup {
			r.errorf(o.file, "duplicate Agent %s (also defined in %s); agent and team names must be unique", o.key(), prev.file)
		}
		r.idx.agents[o.key()] = o
	case o.kind == "AgentTemplate" && strings.HasPrefix(o.apiVersion, "api.kagent.dev/"):
		if prev, dup := r.idx.templates[o.key()]; dup {
			r.errorf(o.file, "duplicate AgentTemplate %s (also defined in %s)", o.key(), prev.file)
		}
		r.idx.templates[o.key()] = o
	case o.kind == "RemoteMCPServer" && strings.HasPrefix(o.apiVersion, "api.kagent.dev/"):
		if prev, dup := r.idx.mcpServers[o.key()]; dup {
			r.errorf(o.file, "duplicate RemoteMCPServer %s (also defined in %s)", o.key(), prev.file)
		}
		r.idx.mcpServers[o.key()] = o
	case o.kind == "ModelConfig" && strings.HasPrefix(o.apiVersion, "api.kagent.dev/"):
		r.idx.modelConfigs[o.key()] = true
		r.idx.modelObjects = append(r.idx.modelObjects, o)
	case o.kind == "Harness" && strings.HasPrefix(o.apiVersion, "api.kagent.dev/"):
		r.idx.harnesses[o.key()] = true
	case o.kind == "Secret":
		r.idx.secrets[o.name] = true
	case o.kind == "Kustomization" && strings.HasPrefix(o.apiVersion, "kustomize.toolkit.fluxcd.io/"):
		r.errorf(o.file, "Flux Kustomization %s: agent and team directories are applied by the repository's single Flux Kustomization; remove this per-agent Kustomization (no app.ks.yaml)", o.key())
	}
}

// scanSecrets finds every Secret manifest in the repo (SOPS files keep
// metadata in plaintext); only names are read, never values.
func (r *runner) scanSecrets() error {
	return filepath.WalkDir(r.opts.Repo, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == ".git" {
				return filepath.SkipDir
			}
			return nil
		}
		if filepath.Ext(p) != ".yaml" && filepath.Ext(p) != ".yml" {
			return nil
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		dec := yaml.NewDecoder(strings.NewReader(string(data)))
		for {
			var v any
			if err := dec.Decode(&v); err != nil {
				if err == io.EOF {
					return nil
				}
				return nil // invalid YAML outside the manifest paths is not ours to judge
			}
			m, ok := v.(map[string]any)
			if !ok {
				continue
			}
			if m["kind"] != "Secret" {
				continue
			}
			if md, ok := m["metadata"].(map[string]any); ok {
				if name, ok := md["name"].(string); ok {
					r.idx.secrets[name] = true
				}
			}
		}
	})
}

func (r *runner) checkObjects() {
	for _, o := range r.idx.modelObjects {
		r.checkModelConfig(o)
	}
	for _, key := range sortedKeys(r.idx.agents) {
		r.checkAgent(r.idx.agents[key])
	}
	for _, key := range sortedKeys(r.idx.templates) {
		r.checkTemplate(r.idx.templates[key])
	}
}

// checkModelConfig guards tokenPassthrough: it sends the caller's gateway token as the model API key, so it may only
// go to the model gateway. Every baseUrl in the spec must be on the allowlist, and a spec without one would send it
// to the provider's default endpoint.
func (r *runner) checkModelConfig(o *object) {
	spec, _ := o.raw["spec"].(map[string]any)
	if pass, _ := spec["tokenPassthrough"].(bool); !pass {
		return
	}
	var urls []string
	for _, v := range spec {
		if sub, ok := v.(map[string]any); ok {
			for _, key := range []string{"baseUrl", "baseURL"} {
				if u, ok := sub[key].(string); ok && u != "" {
					urls = append(urls, u)
				}
			}
		}
	}
	if len(urls) == 0 {
		r.errorf(o.file, "ModelConfig %s: tokenPassthrough is set but no baseUrl names the model gateway; the caller's token would go to the provider's default endpoint", o.name)
	}
	for _, raw := range urls {
		u, err := url.Parse(raw)
		switch {
		case err != nil || u.Hostname() == "" || !slices.Contains(r.opts.GatewayHosts, u.Hostname()):
			r.errorf(o.file, "ModelConfig %s: tokenPassthrough sends the caller's token to %q, which is not a model gateway host (%s)", o.name, raw, strings.Join(r.opts.GatewayHosts, ", "))
		case u.Scheme != "https":
			r.errorf(o.file, "ModelConfig %s: tokenPassthrough sends the caller's token to %q in cleartext; the gateway must be reached over https", o.name, raw)
		}
	}
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

const (
	annKind       = "harness.mirceanton.com/kind"
	annIcon       = "harness.mirceanton.com/icon-url"
	annMembers    = "harness.mirceanton.com/team-members"
	annCredential = "harness.mirceanton.com/credential-ref"
)

func (r *runner) checkAgent(o *object) {
	kind := o.annotations[annKind]
	switch kind {
	case "agent", "team":
	case "":
		r.errorf(o.file, "Agent %s is missing the %s annotation (agent or team)", o.name, annKind)
	default:
		r.errorf(o.file, "Agent %s has invalid %s annotation %q (want agent or team)", o.name, annKind, kind)
	}

	// Directory convention: agents/<name>/ and teams/<name>/, dir == Agent name.
	parts := strings.Split(filepath.ToSlash(o.file), "/")
	for i := 0; i+1 < len(parts); i++ {
		if parts[i] == "agents" || parts[i] == "teams" {
			dir, want := parts[i+1], parts[i][:len(parts[i])-1]
			if dir != o.name {
				r.errorf(o.file, "Agent %s lives in %s/%s/; the directory must be named after the agent (%s/%s/)", o.name, parts[i], dir, parts[i], o.name)
			}
			if kind != "" && kind != want {
				r.errorf(o.file, "Agent %s has kind %q but lives under %s/ (want kind %q)", o.name, kind, parts[i], want)
			}
			break
		}
	}

	if icon := o.annotations[annIcon]; icon != "" {
		u, err := url.Parse(icon)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			r.errorf(o.file, "Agent %s: %s annotation %q is not an absolute http(s) URL", o.name, annIcon, icon)
		}
	}
	if cred := o.annotations[annCredential]; cred != "" {
		if !r.idx.secrets[cred] {
			r.errorf(o.file, "Agent %s: credential secret %q not found in the repo; only credentials already in Git (SOPS) can be referenced", o.name, cred)
		}
	}

	spec, _ := o.raw["spec"].(map[string]any)
	if spec == nil {
		r.errorf(o.file, "Agent %s has no spec", o.name)
		return
	}
	if ref, ok := spec["harnessRef"].(map[string]any); ok {
		name, _ := ref["name"].(string)
		ns := refNS(ref, o.namespace)
		if !r.idx.harnesses[ns+"/"+name] {
			r.errorf(o.file, "Agent %s: harnessRef %q not found in the repo", o.name, ns+"/"+name)
		}
	}
	tmpl, _ := spec["template"].(map[string]any)
	inline, _ := tmpl["inline"].(map[string]any)
	if inline == nil {
		r.errorf(o.file, "Agent %s: spec.template.inline is required (the templates never use template.ref)", o.name)
		return
	}
	if mc, ok := inline["modelConfig"].(map[string]any); ok {
		name, _ := mc["name"].(string)
		ns := refNS(mc, o.namespace)
		if !r.idx.modelConfigs[ns+"/"+name] {
			r.errorf(o.file, "Agent %s: modelConfig %q not found in the repo", o.name, ns+"/"+name)
		}
	}
	tools, _ := inline["tools"].([]any)
	r.checkTools(o, tools, kind)

	members := r.checkMembersAnnotation(o, kind)
	if kind == "team" {
		r.checkTeamBindings(o, tools, members)
	}
}

// checkMembersAnnotation validates the team-members JSON and resolves every
// member against the repo: members must exist and be specialized agents.
func (r *runner) checkMembersAnnotation(o *object, kind string) []map[string]string {
	raw := o.annotations[annMembers]
	if kind == "agent" {
		if raw != "" {
			r.errorf(o.file, "Agent %s has kind agent but carries a %s annotation; only teams have members", o.name, annMembers)
		}
		return nil
	}
	if kind != "team" {
		return nil
	}
	if raw == "" {
		r.errorf(o.file, "team %s is missing the %s annotation", o.name, annMembers)
		return nil
	}
	var refs []map[string]string
	if err := json.Unmarshal([]byte(raw), &refs); err != nil {
		r.errorf(o.file, "team %s: %s annotation is not a JSON array of {namespace,name}: %v", o.name, annMembers, err)
		return nil
	}
	if len(refs) == 0 {
		r.errorf(o.file, "team %s: %s annotation is empty; a team needs at least one member", o.name, annMembers)
	}
	for _, ref := range refs {
		ns, name := ref["namespace"], ref["name"]
		if ns == "" || name == "" {
			r.errorf(o.file, "team %s: %s entry %v needs non-empty namespace and name", o.name, annMembers, ref)
			continue
		}
		member, ok := r.idx.agents[ns+"/"+name]
		if !ok {
			r.errorf(o.file, "team %s: member %s/%s not found in the repo; members must be existing specialized agents", o.name, ns, name)
			continue
		}
		if member.annotations[annKind] != "agent" {
			r.errorf(o.file, "team %s: member %s/%s is a team (or has no kind annotation); teams never contain teams — at most one level of nesting", o.name, ns, name)
		}
	}
	return refs
}

// checkTeamBindings keeps the subAgent tools and the annotation in sync.
func (r *runner) checkTeamBindings(o *object, tools []any, members []map[string]string) {
	bound := map[string]bool{}
	for _, t := range tools {
		binding, _ := t.(map[string]any)
		sub, _ := binding["subAgent"].(map[string]any)
		if sub == nil {
			continue
		}
		name, _ := sub["name"].(string)
		bound[name] = true
		ref, _ := sub["templateRef"].(map[string]any)
		refName, _ := ref["name"].(string)
		if _, ok := r.idx.templates[o.namespace+"/"+refName]; !ok {
			r.errorf(o.file, "team %s: subAgent %q references AgentTemplate %q which is not in the repo", o.name, name, refName)
		}
	}
	for _, m := range members {
		if !bound[m["name"]] {
			r.errorf(o.file, "team %s: member %q is in the %s annotation but has no subAgent tool binding", o.name, m["name"], annMembers)
		}
	}
	for _, name := range sortedKeys(bound) {
		found := false
		for _, m := range members {
			if m["name"] == name {
				found = true
				break
			}
		}
		if !found {
			r.errorf(o.file, "team %s: subAgent %q is not listed in the %s annotation", o.name, name, annMembers)
		}
	}
}

func (r *runner) checkTemplate(o *object) {
	spec, _ := o.raw["spec"].(map[string]any)
	if spec == nil {
		r.errorf(o.file, "AgentTemplate %s has no spec", o.name)
		return
	}
	if mc, ok := spec["modelConfig"].(map[string]any); ok {
		name, _ := mc["name"].(string)
		ns := refNS(mc, o.namespace)
		if !r.idx.modelConfigs[ns+"/"+name] {
			r.errorf(o.file, "AgentTemplate %s: modelConfig %q not found in the repo", o.name, ns+"/"+name)
		}
	}
	tools, _ := spec["tools"].([]any)
	r.checkTools(o, tools, "template")
}

func (r *runner) checkTools(o *object, tools []any, kind string) {
	for _, t := range tools {
		binding, _ := t.(map[string]any)
		if binding == nil {
			r.errorf(o.file, "%s %s: tool binding is not an object", o.kind, o.name)
			continue
		}
		mcp, hasMCP := binding["mcp"].(map[string]any)
		_, hasSub := binding["subAgent"].(map[string]any)
		switch {
		case hasMCP && hasSub:
			r.errorf(o.file, "%s %s: tool binding sets both mcp and subAgent; exactly one is allowed", o.kind, o.name)
		case !hasMCP && !hasSub:
			r.errorf(o.file, "%s %s: tool binding sets neither mcp nor subAgent", o.kind, o.name)
		case hasSub:
			if kind == "agent" {
				r.errorf(o.file, "agent %s binds a subAgent tool; only teams may compile members (kind must be team)", o.name)
			}
			if kind == "template" {
				r.errorf(o.file, "AgentTemplate %s binds a subAgent tool; nesting is limited to one level (the compiler rejects consecutive subagent tools)", o.name)
			}
		case hasMCP:
			r.checkMCPBinding(o, mcp)
		}
	}
}

func (r *runner) checkMCPBinding(o *object, mcp map[string]any) {
	server, _ := mcp["server"].(map[string]any)
	if server == nil {
		r.errorf(o.file, "%s %s: mcp binding has no server", o.kind, o.name)
		return
	}
	if k, _ := server["kind"].(string); k != "RemoteMCPServer" {
		r.errorf(o.file, "%s %s: mcp server kind %q is not RemoteMCPServer", o.kind, o.name, k)
		return
	}
	name, _ := server["name"].(string)
	ns := refNS(server, o.namespace)
	obj, ok := r.idx.mcpServers[ns+"/"+name]
	if !ok {
		r.errorf(o.file, "%s %s: RemoteMCPServer %s not found in the repo", o.kind, o.name, ns+"/"+name)
		return
	}
	tools, _ := mcp["tools"].([]any)
	if len(tools) == 0 {
		r.errorf(o.file, "%s %s: mcp binding for %s selects no tools", o.kind, o.name, name)
	}
	if r.opts.Catalog == nil {
		return
	}
	spec, _ := obj.raw["spec"].(map[string]any)
	rawURL, _ := spec["url"].(string)
	u, err := url.Parse(rawURL)
	if err != nil || u.Path == "" {
		r.warnf(o.file, "%s %s: cannot derive catalog server from RemoteMCPServer %s url %q; skipping catalog checks", o.kind, o.name, name, rawURL)
		return
	}
	catName := path.Base(u.Path)
	var cs *CatalogServer
	for i := range r.opts.Catalog.Servers {
		if r.opts.Catalog.Servers[i].Name == catName {
			cs = &r.opts.Catalog.Servers[i]
			break
		}
	}
	if cs == nil {
		r.errorf(o.file, "%s %s: MCP server %q (RemoteMCPServer %s) is not in the owner catalog; only servers registered in Git can be used", o.kind, o.name, catName, name)
		return
	}
	known := map[string]bool{}
	for _, t := range cs.Tools {
		known[t] = true
	}
	for _, t := range tools {
		tool, _ := t.(string)
		if !known[tool] {
			r.warnf(o.file, "%s %s: tool %q is not in the catalog for server %q; skipping (catalog may lag the server)", o.kind, o.name, tool, catName)
		}
	}
}

func refNS(ref map[string]any, fallback string) string {
	if ns, ok := ref["namespace"].(string); ok && ns != "" {
		return ns
	}
	return fallback
}

// checkLayout enforces the single-Kustomization layout: every directory under a manifest root is listed in the
// root's kustomization.yaml aggregator, has its own kustomization.yaml, and that kustomization lists every YAML file
// of the directory (a file it does not list would never be applied).
func (r *runner) checkLayout() {
	for _, root := range r.opts.Paths {
		abs := filepath.Join(r.opts.Repo, root)
		entries, err := os.ReadDir(abs)
		if err != nil {
			continue
		}
		listed, haveAggregator := kustomizeResources(filepath.Join(abs, "kustomization.yaml"))
		inAggregator := map[string]bool{}
		for _, res := range listed {
			inAggregator[strings.TrimSuffix(strings.TrimPrefix(res, "./"), "/")] = true
		}
		dirs := map[string]bool{}
		for _, e := range entries {
			if !e.IsDir() || strings.HasPrefix(e.Name(), ".") || !hasYAML(filepath.Join(abs, e.Name())) {
				continue
			}
			dirs[e.Name()] = true
			rel := filepath.ToSlash(filepath.Join(root, e.Name()))
			if !haveAggregator {
				r.errorf(filepath.ToSlash(filepath.Join(root, "kustomization.yaml")), "missing: the single Flux Kustomization builds %s through this file; list ./%s in it", root, e.Name())
				haveAggregator = true // one message per root
			} else if !inAggregator[e.Name()] {
				r.errorf(filepath.ToSlash(filepath.Join(root, "kustomization.yaml")), "%s/ is not listed in the aggregator, so Flux would never apply it; add `- ./%s`", rel, e.Name())
			}
			r.checkBundle(rel, filepath.Join(abs, e.Name()))
		}
		for name := range inAggregator {
			if !dirs[name] {
				if _, err := os.Stat(filepath.Join(abs, name)); err != nil {
					r.errorf(filepath.ToSlash(filepath.Join(root, "kustomization.yaml")), "lists ./%s, which does not exist", name)
				}
			}
		}
	}
}

// checkBundle verifies one agent or team directory's own kustomization.
func (r *runner) checkBundle(rel, abs string) {
	covered := map[string]bool{}
	var walk func(dir string, depth int) bool
	walk = func(dir string, depth int) bool {
		res, ok := kustomizeResources(filepath.Join(dir, "kustomization.yaml"))
		if !ok {
			return false
		}
		covered[filepath.Join(dir, "kustomization.yaml")] = true
		for _, item := range res {
			p := filepath.Join(dir, filepath.FromSlash(item))
			if st, err := os.Stat(p); err == nil && st.IsDir() {
				if depth < 3 {
					walk(p, depth+1)
				}
				continue
			}
			covered[p] = true
		}
		return true
	}
	if !walk(abs, 0) {
		r.errorf(rel+"/kustomization.yaml", "missing: list the bundle's YAML files here (namespace: ai-agents) so the single Flux Kustomization can build %s/", rel)
		return
	}
	_ = filepath.WalkDir(abs, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || (filepath.Ext(p) != ".yaml" && filepath.Ext(p) != ".yml") || covered[p] {
			return nil
		}
		r.errorf(r.rel(p), "not listed in kustomization.yaml, so Flux would never apply it")
		return nil
	})
}

func hasYAML(dir string) bool {
	found := false
	_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && (filepath.Ext(p) == ".yaml" || filepath.Ext(p) == ".yml") {
			found = true
		}
		return nil
	})
	return found
}

// kustomizeResources reads the resources list of a kustomization.yaml; ok is false when the file is missing.
func kustomizeResources(file string) ([]string, bool) {
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, false
	}
	var doc struct {
		Resources []string `yaml:"resources"`
	}
	_ = yaml.Unmarshal(data, &doc)
	return doc.Resources, true
}
