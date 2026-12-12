package github_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/mirceanton/a2a-harness/backend/internal/github"
	"github.com/mirceanton/a2a-harness/backend/internal/github/githubtest"
)

func TestValidatePath(t *testing.T) {
	for _, ok := range []string{"agents/media/kustomization.yaml", "teams/ops/app/members.yaml", "agents/kustomization.yaml", "teams/kustomization.yaml", "agents/a/b/c.yaml"} {
		if err := github.ValidatePath(ok); err != nil {
			t.Errorf("%q: %v", ok, err)
		}
	}
	for _, bad := range []string{
		"", "agents", "agents/", "teams", "README.md", ".github/workflows/ci.yml", "apps/agents/x.yaml", "/agents/x.yaml",
		"agents/../.github/workflows/x.yml", "agents/../../etc", "../agents/x.yaml", "agents/./x.yaml", "agents//x.yaml",
		"agents\\x.yaml", "agentsx/foo.yaml", "agents/README.md", "agents/foo.yaml", "teams/x.yaml", "agents/.github/x.yaml", "agents/Upper/x.yaml",
		"agents/-x/y.yaml", "kustomization.yaml", "agents/kustomization.yml", "teams/kustomization.yaml/x", "agents/" + strings.Repeat("a", 64) + "/x.yaml", "agents/x/", "Agents/x.yaml", "agents/x\x00.yaml", "teams/..",
	} {
		if err := github.ValidatePath(bad); !errors.Is(err, github.ErrForbiddenPath) {
			t.Errorf("%q must be refused, got %v", bad, err)
		}
	}
}

func newClient(t *testing.T, gh *githubtest.Server, installation int64) *github.Client {
	t.Helper()
	c, err := github.New(github.Config{AppID: gh.AppID, InstallationID: installation, PrivateKey: gh.PEM, Owner: gh.Owner, Repo: gh.Repo, APIURL: gh.URL})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestAppAuthDiscoversTheInstallationAndCachesTheToken(t *testing.T) {
	gh := githubtest.New(t, "o", "r", 900136, 42, map[string]string{"README.md": "x"})
	c := newClient(t, gh, 0) // discover
	ctx := context.Background()
	for range 3 {
		if _, err := c.BaseSHA(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if gh.Tokens != 1 {
		t.Fatalf("installation tokens issued = %d, want 1 (cached)", gh.Tokens)
	}
	if !gh.Seen("GET", "/repos/o/r/installation") {
		t.Fatal("the installation was not discovered by repository")
	}
}

func TestWrongKeyIsRejectedByGitHub(t *testing.T) {
	gh := githubtest.New(t, "o", "r", 900136, 42, nil)
	other := githubtest.New(t, "o", "r", 900136, 42, nil)
	c, err := github.New(github.Config{AppID: 900136, InstallationID: 42, PrivateKey: other.PEM, Owner: "o", Repo: "r", APIURL: gh.URL})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.BaseSHA(context.Background()); err == nil {
		t.Fatal("a token signed with another key must not work")
	}
}

func TestCommitBranchWritesOnlyAllowedPathsAndNothingOnAnyViolation(t *testing.T) {
	gh := githubtest.New(t, "o", "r", 1, 2, map[string]string{"agents/old/app.yaml": "old", ".github/workflows/ci.yml": "ci"})
	c := newClient(t, gh, 2)
	ctx := context.Background()
	base, err := c.BaseSHA(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// One bad path among good ones: no write request of any kind may reach GitHub.
	before := gh.Writes()
	_, err = c.CommitBranch(ctx, "harness/agent/x-1", base, "msg", []github.Change{
		{Path: "agents/x/a.yaml", Content: []byte("a")},
		{Path: ".github/workflows/ci.yml", Content: []byte("pwn")},
	})
	if !errors.Is(err, github.ErrForbiddenPath) || gh.Writes() != before {
		t.Fatalf("err = %v, writes = %d -> %d", err, before, gh.Writes())
	}
	// Deleting outside the allowed prefixes is refused the same way.
	if _, err = c.CommitBranch(ctx, "b", base, "m", []github.Change{{Path: "README.md", Delete: true}}); !errors.Is(err, github.ErrForbiddenPath) {
		t.Fatalf("delete outside = %v", err)
	}

	b, err := c.CommitBranch(ctx, "harness/agent/x-1", base, "feat: add x", []github.Change{
		{Path: "agents/x/a.yaml", Content: []byte("a")},
		{Path: "agents/old/app.yaml", Delete: true},
		{Path: "agents/kustomization.yaml", Content: []byte("k")},
	})
	if err != nil {
		t.Fatal(err)
	}
	files := gh.BranchFiles(b.Name)
	if files["agents/x/a.yaml"] != "a" || files["agents/kustomization.yaml"] != "k" || files[".github/workflows/ci.yml"] != "ci" {
		t.Fatalf("branch files = %v", files)
	}
	if _, gone := files["agents/old/app.yaml"]; gone {
		t.Fatal("the deleted file is still on the branch")
	}
	if gh.Files["agents/old/app.yaml"] != "old" {
		t.Fatal("the base branch must not change")
	}
}

func TestPullRequestLifecycleAndSnapshot(t *testing.T) {
	gh := githubtest.New(t, "o", "r", 1, 2, map[string]string{"agents/a/x.yaml": "kind: Agent", "docs/notes.md": "skip", "apps/s.yml": "kind: Secret"})
	c := newClient(t, gh, 2)
	ctx := context.Background()
	base, _ := c.BaseSHA(ctx)
	b, err := c.CommitBranch(ctx, "harness/agent/n-1", base, "m", []github.Change{{Path: "agents/n/a.yaml", Content: []byte("n")}})
	if err != nil {
		t.Fatal(err)
	}
	pr, err := c.OpenPR(ctx, b.Name, "title", "body", []string{"harness", "harness/agent"})
	if err != nil || pr.Number != 1 || pr.URL == "" {
		t.Fatalf("pr = %+v, %v", pr, err)
	}
	if got := gh.PR(1); got.Base != "main" || got.Head != b.Name || len(got.Labels) != 2 {
		t.Fatalf("mock PR = %+v", got)
	}
	if got, _ := c.GetPR(ctx, 1); got.State != "open" || got.Merged {
		t.Fatalf("open pr = %+v", got)
	}
	if err := c.ClosePR(ctx, 1); err != nil {
		t.Fatalf("close pr: %v", err)
	}
	if got, _ := c.GetPR(ctx, 1); got.State != "closed" || got.Merged {
		t.Fatalf("closed pr = %+v", got)
	}
	gh.Merge(1)
	if got, _ := c.GetPR(ctx, 1); !got.Merged || got.MergedAt.IsZero() {
		t.Fatalf("merged pr = %+v", got)
	}
	snap, err := c.Snapshot(ctx, "main")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := snap["agents/n/a.yaml"]; !ok || snap["apps/s.yml"] == nil || snap["docs/notes.md"] != nil {
		t.Fatalf("snapshot keys = %v", keys(snap))
	}
	if _, err := c.GetPR(ctx, 99); !errors.Is(err, github.ErrNotFound) {
		t.Fatalf("missing pr = %v", err)
	}
}

func keys(m map[string][]byte) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}
