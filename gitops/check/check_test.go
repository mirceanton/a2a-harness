package check

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func loadTestCatalog(t *testing.T) *Catalog {
	t.Helper()
	c, err := LoadCatalog("../examples/catalog.json")
	if err != nil {
		t.Fatalf("load catalog: %v", err)
	}
	return c
}

func TestValidExamplesPass(t *testing.T) {
	issues, err := Run(Options{
		Repo:    "../examples/valid",
		Catalog: loadTestCatalog(t),
	})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	for _, i := range issues {
		t.Errorf("unexpected %s %s: %s", i.Severity, i.File, i.Message)
	}
}

func TestValidExamplesWithoutCatalogWarnOnly(t *testing.T) {
	issues, err := Run(Options{Repo: "../examples/valid"})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	warnings := 0
	for _, i := range issues {
		if i.Severity == "ERROR" {
			t.Errorf("unexpected error without catalog: %s: %s", i.File, i.Message)
		}
		warnings++
	}
	if warnings != 1 {
		t.Errorf("want exactly the no-catalog warning, got %d issues", warnings)
	}
}

// TestInvalidExamplesFail is the CI table: every case under
// examples/invalid/<case>/ must fail with its expected message.
func TestInvalidExamplesFail(t *testing.T) {
	cases := []struct {
		name string
		want string
	}{
		{"member-missing", "member ai-agents/ghost not found"},
		{"member-is-team", "is a team"},
		{"agent-with-subagent", "only teams may compile members"},
		{"nested-template", "nesting is limited to one level"},
		{"unknown-server", "not in the owner catalog"},
		{"missing-server", "RemoteMCPServer ai-agents/rogue-agent-ghost not found"},
		{"credential-missing", `credential secret "ghost-secret" not found`},
		{"duplicate-name", "duplicate Agent ai-agents/twin"},
		{"bad-members-annotation", "not a JSON array"},
		{"bad-icon", "not an absolute http(s) URL"},
		{"missing-kind", "missing the harness.mirceanton.com/kind annotation"},
		{"missing-template", "which is not in the repo"},
		{"flux-kustomization-in-bundle", "single Flux Kustomization"},
		{"not-in-aggregator", "is not listed in the aggregator"},
		{"file-not-listed", "not listed in kustomization.yaml"},
		{"missing-bundle-kustomization", "list the bundle's YAML files here"},
		{"passthrough-foreign-host", "which is not a model gateway host"},
		{"passthrough-no-baseurl", "no baseUrl names the model gateway"},
		{"passthrough-http", "in cleartext"},
	}
	catalog := loadTestCatalog(t)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			issues, err := Run(Options{
				Repo:    "../examples/invalid/" + tc.name,
				Catalog: catalog,
			})
			if err != nil {
				t.Fatalf("run: %v", err)
			}
			found := false
			for _, i := range issues {
				if i.Severity == "ERROR" && strings.Contains(i.Message, tc.want) {
					found = true
				}
			}
			if !found {
				t.Fatalf("no ERROR containing %q; got:\n%s", tc.want, formatIssues(issues))
			}
		})
	}
}

// TestUnknownToolWarnsButPasses: tools missing from the catalog are skipped
// with a warning, not an error (the catalog may lag the server).
func TestUnknownToolWarnsButPasses(t *testing.T) {
	issues, err := Run(Options{
		Repo:    "../examples/invalid/unknown-tool",
		Catalog: loadTestCatalog(t),
	})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	warned := false
	for _, i := range issues {
		if i.Severity == "ERROR" {
			t.Errorf("unexpected error: %s: %s", i.File, i.Message)
		}
		if i.Severity == "WARN" && strings.Contains(i.Message, "utils_not_a_real_tool") {
			warned = true
		}
	}
	if !warned {
		t.Fatalf("want a warning about utils_not_a_real_tool; got:\n%s", formatIssues(issues))
	}
}

func formatIssues(issues []Issue) string {
	var b strings.Builder
	for _, i := range issues {
		b.WriteString(i.Severity + " " + i.File + ": " + i.Message + "\n")
	}
	return b.String()
}

// The gateway allowlist is configurable: a passthrough ModelConfig on another gateway host passes when listed.
func TestGatewayHostsAreConfigurable(t *testing.T) {
	issues, err := Run(Options{Repo: "../examples/invalid/passthrough-foreign-host", Catalog: loadTestCatalog(t), GatewayHosts: []string{"api.example.com"}})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	for _, i := range issues {
		if strings.Contains(i.Message, "model gateway") {
			t.Errorf("a listed gateway host must pass: %s: %s", i.File, i.Message)
		}
	}
}

// Hand-written bundles leave metadata.namespace to the bundle's kustomization.yaml: every reference still resolves.
func TestObjectsWithoutNamespaceResolveInTheDefaultNamespace(t *testing.T) {
	repo := t.TempDir()
	if err := copyWithoutNamespaces("../examples/valid", repo); err != nil {
		t.Fatal(err)
	}
	issues, err := Run(Options{Repo: repo, Catalog: loadTestCatalog(t)})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	for _, i := range issues {
		t.Errorf("unexpected %s %s: %s", i.Severity, i.File, i.Message)
	}
}

func copyWithoutNamespaces(src, dst string) error {
	return filepath.WalkDir(src, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		if d.IsDir() {
			return os.MkdirAll(filepath.Join(dst, rel), 0o755)
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		if filepath.Base(p) != "kustomization.yaml" { // the bundle kustomization keeps `namespace:`
			data = []byte(strings.ReplaceAll(string(data), "\n  namespace: ai-agents", ""))
		}
		return os.WriteFile(filepath.Join(dst, rel), data, 0o644)
	})
}
