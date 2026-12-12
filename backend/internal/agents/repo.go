package agents

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"

	"github.com/mirceanton/a2a-harness/backend/internal/github"
	"github.com/mirceanton/a2a-harness/gitops/render"
	"gopkg.in/yaml.v3"
)

// Annotation and label names the templates stamp (gitops/README.md).
const (
	annKind       = "harness.mirceanton.com/kind"
	annIcon       = "harness.mirceanton.com/icon-url"
	annCredential = "harness.mirceanton.com/credential-ref"
	annMembers    = "harness.mirceanton.com/team-members"
	labelPartOf   = "app.kubernetes.io/part-of"
	partOfHarness = "harness"
)

// Git is the part of the GitHub client the service uses (the mock in tests implements the same HTTP API).
type Git interface {
	Repo() string
	BaseBranch() string
	BaseSHA(ctx context.Context) (string, error)
	Snapshot(ctx context.Context, ref string) (map[string][]byte, error)
	CommitBranch(ctx context.Context, branch, baseSHA, message string, changes []github.Change) (github.Branch, error)
	OpenPR(ctx context.Context, branch, title, body string, labels []string) (github.PullRequest, error)
	GetPR(ctx context.Context, number int64) (github.PullRequest, error)
	ClosePR(ctx context.Context, number int64) error
	DeleteBranch(ctx context.Context, branch string) error
}

// snapshot is the repository's YAML at one commit.
type snapshot struct {
	sha   string
	files map[string][]byte
}

// snapshots caches the latest snapshot per base-branch commit sha.
type snapshots struct {
	git Git

	mu  sync.Mutex
	cur *snapshot
}

// get returns a snapshot of the base branch head, refetching only when the head moved.
func (s *snapshots) get(ctx context.Context) (*snapshot, error) {
	sha, err := s.git.BaseSHA(ctx)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cur != nil && s.cur.sha == sha {
		return s.cur, nil
	}
	files, err := s.git.Snapshot(ctx, sha)
	if err != nil {
		return nil, err
	}
	s.cur = &snapshot{sha: sha, files: files}
	return s.cur, nil
}

// dirFiles lists the files under agents/<name>/ or teams/<name>/, sorted.
func (sn *snapshot) dirFiles(kindDir, name string) []string {
	prefix := kindDir + "/" + name + "/"
	var out []string
	for p := range sn.files {
		if strings.HasPrefix(p, prefix) {
			out = append(out, p)
		}
	}
	sort.Strings(out)
	return out
}

// kindDirOf finds where a name lives: "agents", "teams" or "" when it does not exist.
func (sn *snapshot) kindDirOf(name string) string {
	for _, d := range []string{"agents", "teams"} {
		if len(sn.dirFiles(d, name)) > 0 {
			return d
		}
	}
	return ""
}

// credentialRefs lists the Secret names in the repository (SOPS metadata is plaintext; values are never read).
func (sn *snapshot) credentialRefs() []string {
	set := map[string]bool{}
	for _, data := range sn.files {
		for _, doc := range decodeAll(data) {
			if doc["kind"] != "Secret" {
				continue
			}
			if md, ok := doc["metadata"].(map[string]any); ok {
				if n, _ := md["name"].(string); n != "" && !generatedSecret(n) {
					set[n] = true
				}
			}
		}
	}
	out := make([]string, 0, len(set))
	for n := range set {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// generatedSecret hides the secrets the bundles create themselves (OIDC client secrets and tokens).
func generatedSecret(name string) bool {
	return strings.HasPrefix(name, "kagent-") && (strings.HasSuffix(name, "-oidc") || strings.HasSuffix(name, "-token"))
}

func decodeAll(data []byte) []map[string]any {
	dec := yaml.NewDecoder(strings.NewReader(string(data)))
	var out []map[string]any
	for {
		var v any
		if err := dec.Decode(&v); err != nil {
			return out
		}
		if m, ok := v.(map[string]any); ok {
			out = append(out, m)
		}
	}
}

func asMap(v any) map[string]any { m, _ := v.(map[string]any); return m }
func asList(v any) []any         { l, _ := v.([]any); return l }
func asStr(v any) string         { s, _ := v.(string); return s }

// materialize writes the snapshot, with changes applied, under dir so the checker (which walks a directory) can run.
func materialize(dir string, files map[string][]byte) error {
	for p, b := range files {
		full := filepath.Join(dir, filepath.FromSlash(p))
		if !strings.HasPrefix(full, filepath.Clean(dir)+string(os.PathSeparator)) {
			return fmt.Errorf("refusing to write %q outside the working directory", p)
		}
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(full, b, 0o600); err != nil {
			return err
		}
	}
	return nil
}

// definition is an agent or team as read back from its Git files.
type definition struct {
	Kind          string // agent | team
	Name          string
	Description   string
	IconURL       string
	Model         string
	Instructions  string
	CredentialRef string
	Servers       []render.MCPServer
	Members       []string
	Managed       bool
}

var gatewayServer = regexp.MustCompile(`^/mcp/([^/]+)/?$`)

// readDefinition reads agents/<name>/ or teams/<name>/ back into a definition. It understands the shape the
// templates render and, for agents Git holds in the owner's hand-written layout, the same Kagent objects.
func (sn *snapshot) readDefinition(name string) (*definition, string, error) {
	dir := sn.kindDirOf(name)
	if dir == "" {
		return nil, "", fmt.Errorf("%q is not in the repository", name)
	}
	var agent map[string]any
	modelConfigs := map[string]string{}
	configMaps := map[string]map[string]string{}
	remote := map[string]string{} // RemoteMCPServer name -> gateway server
	for _, p := range sn.dirFiles(dir, name) {
		if !strings.HasSuffix(p, ".yaml") {
			continue
		}
		for _, doc := range decodeAll(sn.files[p]) {
			md := asMap(doc["metadata"])
			switch doc["kind"] {
			case "Agent":
				if asStr(md["name"]) == name {
					agent = doc
				}
			case "ModelConfig":
				modelConfigs[asStr(md["name"])] = asStr(asMap(doc["spec"])["model"])
			case "ConfigMap":
				data := map[string]string{}
				for k, v := range asMap(doc["data"]) {
					data[k] = asStr(v)
				}
				configMaps[asStr(md["name"])] = data
			case "RemoteMCPServer":
				if u, err := url.Parse(asStr(asMap(doc["spec"])["url"])); err == nil {
					if m := gatewayServer.FindStringSubmatch(u.Path); m != nil {
						remote[asStr(md["name"])] = m[1]
					}
				}
			}
		}
	}
	if agent == nil {
		return nil, "", fmt.Errorf("no Agent named %q under %s/%s/", name, dir, name)
	}
	md := asMap(agent["metadata"])
	ann := asMap(md["annotations"])
	inline := asMap(asMap(asMap(agent["spec"])["template"])["inline"])
	d := &definition{
		Kind:          asStr(ann[annKind]),
		Name:          name,
		Description:   asStr(inline["description"]),
		IconURL:       asStr(ann[annIcon]),
		CredentialRef: asStr(ann[annCredential]),
		Managed:       asStr(asMap(md["labels"])[labelPartOf]) == partOfHarness,
		Model:         modelConfigs[asStr(asMap(inline["modelConfig"])["name"])],
	}
	if d.Kind == "" {
		d.Kind = strings.TrimSuffix(dir, "s")
	}
	if from := asMap(inline["systemPromptFrom"]); from != nil {
		d.Instructions = strings.TrimSpace(configMaps[asStr(from["name"])][asStr(from["key"])])
	} else {
		d.Instructions = strings.TrimSpace(asStr(inline["systemMessage"]))
	}
	byServer := map[string]int{}
	for _, b := range asList(inline["tools"]) {
		bm := asMap(b)
		if sub := asMap(bm["subAgent"]); sub != nil {
			if n := asStr(sub["name"]); n != "" {
				d.Members = append(d.Members, n)
			}
			continue
		}
		mcp := asMap(bm["mcp"])
		if mcp == nil {
			continue
		}
		gw, ok := remote[asStr(asMap(mcp["server"])["name"])]
		if !ok {
			continue // the controller's delegation tools and other non-gateway servers are not selectable
		}
		i, seen := byServer[gw]
		if !seen {
			i = len(d.Servers)
			byServer[gw] = i
			d.Servers = append(d.Servers, render.MCPServer{Name: gw})
		}
		approval, _ := mcp["requireApproval"].(bool)
		for _, t := range asList(mcp["tools"]) {
			d.Servers[i].Tools = append(d.Servers[i].Tools, render.Tool{Name: asStr(t), RequireApproval: approval})
		}
	}
	if len(d.Members) == 0 && d.Kind == "team" {
		var list []struct{ Name string }
		_ = json.Unmarshal([]byte(asStr(ann[annMembers])), &list)
		for _, m := range list {
			d.Members = append(d.Members, m.Name)
		}
	}
	return d, dir, nil
}

// ---- aggregators -----------------------------------------------------------------------------------------------

var kustomizeHeader = "apiVersion: kustomize.config.k8s.io/v1beta1\nkind: Kustomization\nresources:\n"

var resourceLine = regexp.MustCompile(`^(\s*)-\s*(\./)?([A-Za-z0-9._-]+)/?\s*(#.*)?$`)

// updateAggregator adds or removes `- ./<name>` in agents/kustomization.yaml or teams/kustomization.yaml, keeping
// the other lines (and any comments) untouched. add=true keeps the list sorted by inserting before the first
// larger name; an existing line is never duplicated.
func updateAggregator(current []byte, name string, add bool) []byte {
	if len(current) == 0 {
		if !add {
			return nil
		}
		return []byte(kustomizeHeader + "  - ./" + name + "\n")
	}
	lines := strings.Split(strings.TrimRight(string(current), "\n"), "\n")
	inResources, last := false, -1
	indent := "  "
	var out []string
	inserted := false
	for _, line := range lines {
		trim := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(trim, "resources:"):
			inResources = true
		case inResources && trim != "" && !strings.HasPrefix(trim, "-") && !strings.HasPrefix(trim, "#"):
			inResources = false
		}
		if inResources {
			if m := resourceLine.FindStringSubmatch(line); m != nil {
				indent = m[1]
				if m[3] == name {
					if add {
						return current // already listed
					}
					continue // removed
				}
				if add && !inserted && m[3] > name {
					out = append(out, indent+"- ./"+name)
					inserted = true
				}
				out = append(out, line)
				last = len(out) - 1
				continue
			}
		}
		out = append(out, line)
	}
	if add && !inserted {
		if last >= 0 {
			out = append(out[:last+1], append([]string{indent + "- ./" + name}, out[last+1:]...)...)
		} else {
			out = append(out, indent+"- ./"+name)
		}
	}
	return []byte(strings.Join(out, "\n") + "\n")
}

// aggregatorPath is the kustomization the app maintains for a kind directory.
func aggregatorPath(kindDir string) string { return path.Join(kindDir, "kustomization.yaml") }
