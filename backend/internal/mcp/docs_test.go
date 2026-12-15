package mcp

import (
	"strings"
	"testing"
)

// Every embedded article parses into sections, and each section keeps its article title.
func TestKBSections(t *testing.T) {
	got := sections()
	if len(got) < 10 {
		t.Fatalf("only %d sections parsed from the knowledge base", len(got))
	}
	wantFiles := []string{
		"platform-overview.md", "models-and-access.md", "agents-and-teams.md",
		"gitops-change-flow.md", "automations.md", "mcp-servers-and-credentials.md", "assistant-guide.md",
	}
	seen := map[string]bool{}
	for _, s := range got {
		seen[s.source] = true
		if s.title == "" || strings.TrimSpace(s.text) == "" {
			t.Errorf("empty section: %+v", s)
		}
	}
	for _, f := range wantFiles {
		if !seen[f] {
			t.Errorf("article %s missing from the knowledge base", f)
		}
	}
}

func TestSearchDocsRanking(t *testing.T) {
	// A webhook-secret question must surface the automations article's webhook material first.
	hits := searchDocs("webhook secret rotate", 3)
	if len(hits) == 0 {
		t.Fatal("no hits for webhook secret rotate")
	}
	if hits[0].source != "automations.md" {
		t.Errorf("top hit = %s (%s), want automations.md", hits[0].source, hits[0].title)
	}
	// The GitOps flow article must answer preview-token questions.
	hits = searchDocs("preview token open pull request", 3)
	found := false
	for _, h := range hits {
		if h.source == "gitops-change-flow.md" {
			found = true
		}
	}
	if !found {
		t.Errorf("gitops-change-flow.md not among top hits: %+v", hits)
	}
	if searchDocs("zzzzqxvplugh", 5) != nil {
		t.Error("nonsense query must return nothing")
	}
	if searchDocs("", 5) != nil {
		t.Error("empty query must return nothing")
	}
}

func TestSearchDocsLimit(t *testing.T) {
	hits := searchDocs("agent", 2)
	if len(hits) > 2 {
		t.Errorf("limit ignored: %d hits", len(hits))
	}
}
