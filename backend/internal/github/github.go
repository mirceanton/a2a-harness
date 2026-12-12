// Package github is the backend's own GitHub App client for the gitops repository (T28).
//
// The app authenticates as an installation (an RS256 JWT from the app's private key buys a short-lived installation
// token, cached until shortly before it expires). GitHub Apps cannot be restricted to paths, so this package
// enforces it: every file path of a commit is validated against the exact allowed set (agents/<name>/**, teams/<name>/** and the two aggregators) before the first write call.
package github

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strings"
	"sync"
	"time"
)

// DefaultAPI is the public GitHub API.
const DefaultAPI = "https://api.github.com"

// Aggregators are the two kustomizations the app maintains: one `- ./<name>` line per agent or team directory.
var Aggregators = []string{"agents/kustomization.yaml", "teams/kustomization.yaml"}

// ErrForbiddenPath means a file is outside the exact set the app may write.
var ErrForbiddenPath = errors.New("github: path outside agents/<name>/, teams/<name>/ and their aggregators")

// ErrNotFound is a 404 from GitHub.
var ErrNotFound = errors.New("github: not found")

var dirName = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`)

// ValidatePath accepts exactly: the two aggregator files, and any clean relative path strictly inside
// agents/<name>/ or teams/<name>/ where <name> is a DNS label. Anything else (the repository root, workflows, other
// files in agents/ or teams/, traversal, absolute or backslash paths) is refused.
func ValidatePath(p string) error {
	switch {
	case p == "" || p != path.Clean(p), strings.HasPrefix(p, "/"), strings.ContainsAny(p, "\\\x00"),
		strings.Contains(p, "//"), p == "." || p == "..", strings.HasPrefix(p, "../"), strings.Contains(p, "/../"), strings.HasSuffix(p, "/"):
		return fmt.Errorf("%w: %q", ErrForbiddenPath, p)
	}
	for _, agg := range Aggregators {
		if p == agg {
			return nil
		}
	}
	for _, root := range []string{"agents", "teams"} {
		rest, ok := strings.CutPrefix(p, root+"/")
		if !ok {
			continue
		}
		name, file, ok := strings.Cut(rest, "/")
		if ok && file != "" && dirName.MatchString(name) && len(name) <= 63 {
			return nil
		}
	}
	return fmt.Errorf("%w: %q", ErrForbiddenPath, p)
}

// Config describes the app, the repository and the API endpoint.
type Config struct {
	AppID          int64
	InstallationID int64 // 0 discovers the installation of Owner/Repo
	PrivateKey     []byte
	Owner, Repo    string
	BaseBranch     string
	APIURL         string // default DefaultAPI
	HTTP           *http.Client
	Now            func() time.Time
}

// Client talks to one repository as the app installation.
type Client struct {
	cfg  Config
	key  *rsa.PrivateKey
	http *http.Client
	api  string

	mu      sync.Mutex
	token   string
	expires time.Time
	install int64
}

// New parses the private key (PKCS#1 or PKCS#8 PEM) and returns a client.
func New(cfg Config) (*Client, error) {
	if cfg.AppID == 0 || cfg.Owner == "" || cfg.Repo == "" {
		return nil, errors.New("github: app id, owner and repository are required")
	}
	block, _ := pem.Decode(cfg.PrivateKey)
	if block == nil {
		return nil, errors.New("github: the private key is not PEM")
	}
	var key *rsa.PrivateKey
	if k, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
		key = k
	} else if k8, err := x509.ParsePKCS8PrivateKey(block.Bytes); err == nil {
		rk, ok := k8.(*rsa.PrivateKey)
		if !ok {
			return nil, errors.New("github: the private key is not RSA")
		}
		key = rk
	} else {
		return nil, errors.New("github: cannot parse the private key")
	}
	if cfg.BaseBranch == "" {
		cfg.BaseBranch = "main"
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.HTTP == nil {
		cfg.HTTP = &http.Client{Timeout: 30 * time.Second}
	}
	api := strings.TrimRight(cfg.APIURL, "/")
	if api == "" {
		api = DefaultAPI
	}
	return &Client{cfg: cfg, key: key, http: cfg.HTTP, api: api, install: cfg.InstallationID}, nil
}

// Repo is "owner/name".
func (c *Client) Repo() string { return c.cfg.Owner + "/" + c.cfg.Repo }

// BaseBranch is the branch PRs target.
func (c *Client) BaseBranch() string { return c.cfg.BaseBranch }

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

// appJWT signs the 9-minute app JWT GitHub asks for.
func (c *Client) appJWT() (string, error) {
	now := c.cfg.Now()
	header, _ := json.Marshal(map[string]string{"alg": "RS256", "typ": "JWT"})
	claims, _ := json.Marshal(map[string]any{"iat": now.Add(-time.Minute).Unix(), "exp": now.Add(9 * time.Minute).Unix(), "iss": fmt.Sprint(c.cfg.AppID)})
	signing := b64(header) + "." + b64(claims)
	sum := sha256.Sum256([]byte(signing))
	sig, err := rsa.SignPKCS1v15(rand.Reader, c.key, crypto.SHA256, sum[:])
	if err != nil {
		return "", err
	}
	return signing + "." + b64(sig), nil
}

// do sends a request with the given bearer and decodes a JSON answer into out (nil to skip).
func (c *Client) do(ctx context.Context, bearer, method, p string, body, out any) (int, error) {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return 0, err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.api+p, rd)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Authorization", "Bearer "+bearer)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", "a2a-harness")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return 0, fmt.Errorf("github %s %s: %w", method, p, err)
	}
	defer func() { _ = resp.Body.Close() }()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if resp.StatusCode == http.StatusNotFound {
		return resp.StatusCode, ErrNotFound
	}
	if resp.StatusCode/100 != 2 {
		return resp.StatusCode, fmt.Errorf("github %s %s: %s: %s", method, p, resp.Status, truncate(string(data), 300))
	}
	if out != nil && len(data) > 0 {
		if err := json.Unmarshal(data, out); err != nil {
			return resp.StatusCode, fmt.Errorf("github %s %s: decode: %w", method, p, err)
		}
	}
	return resp.StatusCode, nil
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

// installationToken returns a cached installation token, renewing it a minute before it expires. The token is
// never logged or returned to callers outside this package.
func (c *Client) installationToken(ctx context.Context) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.token != "" && c.cfg.Now().Add(time.Minute).Before(c.expires) {
		return c.token, nil
	}
	jwt, err := c.appJWT()
	if err != nil {
		return "", err
	}
	if c.install == 0 {
		var inst struct {
			ID int64 `json:"id"`
		}
		if _, err := c.do(ctx, jwt, http.MethodGet, "/repos/"+c.Repo()+"/installation", nil, &inst); err != nil {
			return "", fmt.Errorf("discover the app installation: %w", err)
		}
		c.install = inst.ID
	}
	var tok struct {
		Token     string    `json:"token"`
		ExpiresAt time.Time `json:"expires_at"`
	}
	if _, err := c.do(ctx, jwt, http.MethodPost, fmt.Sprintf("/app/installations/%d/access_tokens", c.install), map[string]any{}, &tok); err != nil {
		return "", fmt.Errorf("installation token: %w", err)
	}
	if tok.Token == "" {
		return "", errors.New("github: empty installation token")
	}
	c.token, c.expires = tok.Token, tok.ExpiresAt
	if c.expires.IsZero() {
		c.expires = c.cfg.Now().Add(50 * time.Minute)
	}
	return c.token, nil
}

func (c *Client) call(ctx context.Context, method, p string, body, out any) error {
	tok, err := c.installationToken(ctx)
	if err != nil {
		return err
	}
	status, err := c.do(ctx, tok, method, p, body, out)
	if status == http.StatusUnauthorized {
		// The token may have been revoked early: drop it so the next call mints a new one.
		c.mu.Lock()
		c.token = ""
		c.mu.Unlock()
	}
	return err
}

func (c *Client) repoPath(rest string) string { return "/repos/" + c.Repo() + rest }

// BaseSHA is the head commit of the base branch.
func (c *Client) BaseSHA(ctx context.Context) (string, error) {
	var ref struct {
		Object struct {
			SHA string `json:"sha"`
		} `json:"object"`
	}
	if err := c.call(ctx, http.MethodGet, c.repoPath("/git/ref/heads/"+c.cfg.BaseBranch), nil, &ref); err != nil {
		return "", err
	}
	return ref.Object.SHA, nil
}

// MaxSnapshotBytes bounds the YAML read from the repository tarball.
const MaxSnapshotBytes = 64 << 20

// Snapshot returns the YAML files of the repository at ref (path to content), read from the tarball.
func (c *Client) Snapshot(ctx context.Context, ref string) (map[string][]byte, error) {
	tok, err := c.installationToken(ctx)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.api+c.repoPath("/tarball/"+url.PathEscape(ref)), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("User-Agent", "a2a-harness")
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode/100 != 2 {
		return nil, fmt.Errorf("github tarball: %s", resp.Status)
	}
	zr, err := gzip.NewReader(resp.Body)
	if err != nil {
		return nil, err
	}
	tr := tar.NewReader(zr)
	files := map[string][]byte{}
	var total int64
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return files, nil
		}
		if err != nil {
			return nil, err
		}
		if h.Typeflag != tar.TypeReg {
			continue
		}
		// Entries are "<owner>-<repo>-<sha>/path".
		_, rel, ok := strings.Cut(h.Name, "/")
		if !ok || (!strings.HasSuffix(rel, ".yaml") && !strings.HasSuffix(rel, ".yml")) {
			continue
		}
		total += h.Size
		if total > MaxSnapshotBytes {
			return nil, errors.New("github: the repository's YAML is too large")
		}
		b, err := io.ReadAll(tr)
		if err != nil {
			return nil, err
		}
		files[rel] = b
	}
}

// Change is one file written (Content) or deleted (Delete) by a commit.
type Change struct {
	Path    string
	Content []byte
	Delete  bool
}

// Branch is a pushed branch with its commit.
type Branch struct {
	Name, CommitSHA string
}

// CommitBranch creates branch from base and commits the changes as one commit. Every path is validated before any
// request is made, so a bad path can never cause a partial write.
func (c *Client) CommitBranch(ctx context.Context, branch, baseSHA, message string, changes []Change) (Branch, error) {
	if len(changes) == 0 {
		return Branch{}, errors.New("github: nothing to commit")
	}
	for _, ch := range changes {
		if err := ValidatePath(ch.Path); err != nil {
			return Branch{}, err
		}
	}
	var baseCommit struct {
		Tree struct {
			SHA string `json:"sha"`
		} `json:"tree"`
	}
	if err := c.call(ctx, http.MethodGet, c.repoPath("/git/commits/"+baseSHA), nil, &baseCommit); err != nil {
		return Branch{}, err
	}
	entries := make([]map[string]any, 0, len(changes))
	for _, ch := range changes {
		e := map[string]any{"path": ch.Path, "mode": "100644", "type": "blob"}
		if ch.Delete {
			e["sha"] = nil
		} else {
			e["content"] = string(ch.Content)
		}
		entries = append(entries, e)
	}
	var tree struct {
		SHA string `json:"sha"`
	}
	if err := c.call(ctx, http.MethodPost, c.repoPath("/git/trees"), map[string]any{"base_tree": baseCommit.Tree.SHA, "tree": entries}, &tree); err != nil {
		return Branch{}, err
	}
	var commit struct {
		SHA string `json:"sha"`
	}
	if err := c.call(ctx, http.MethodPost, c.repoPath("/git/commits"), map[string]any{"message": message, "tree": tree.SHA, "parents": []string{baseSHA}}, &commit); err != nil {
		return Branch{}, err
	}
	if err := c.call(ctx, http.MethodPost, c.repoPath("/git/refs"), map[string]any{"ref": "refs/heads/" + branch, "sha": commit.SHA}, nil); err != nil {
		return Branch{}, err
	}
	return Branch{Name: branch, CommitSHA: commit.SHA}, nil
}

// PullRequest is the part of a PR the app follows.
type PullRequest struct {
	Number   int64     `json:"number"`
	URL      string    `json:"html_url"`
	State    string    `json:"state"` // open | closed
	Merged   bool      `json:"merged"`
	MergedAt time.Time `json:"merged_at"`
	Head     struct {
		Ref string `json:"ref"`
	} `json:"head"`
}

// OpenPR opens a pull request from branch into the base branch and applies labels.
func (c *Client) OpenPR(ctx context.Context, branch, title, body string, labels []string) (PullRequest, error) {
	var pr PullRequest
	if err := c.call(ctx, http.MethodPost, c.repoPath("/pulls"), map[string]any{"title": title, "head": branch, "base": c.cfg.BaseBranch, "body": body}, &pr); err != nil {
		return PullRequest{}, err
	}
	if len(labels) > 0 {
		// Labels are cosmetic: the PR exists either way.
		_ = c.call(ctx, http.MethodPost, c.repoPath(fmt.Sprintf("/issues/%d/labels", pr.Number)), map[string]any{"labels": labels}, nil)
	}
	return pr, nil
}

// GetPR reads a pull request.
func (c *Client) GetPR(ctx context.Context, number int64) (PullRequest, error) {
	var pr PullRequest
	err := c.call(ctx, http.MethodGet, c.repoPath(fmt.Sprintf("/pulls/%d", number)), nil, &pr)
	return pr, err
}

// ClosePR closes a pull request without merging (cleanup when a change could not be recorded).
func (c *Client) ClosePR(ctx context.Context, number int64) error {
	return c.call(ctx, http.MethodPatch, c.repoPath(fmt.Sprintf("/pulls/%d", number)), map[string]any{"state": "closed"}, nil)
}

// DeleteBranch removes a branch the app created (best effort; GitHub may already have deleted it on merge).
func (c *Client) DeleteBranch(ctx context.Context, branch string) error {
	err := c.call(ctx, http.MethodDelete, c.repoPath("/git/refs/heads/"+branch), nil, nil)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	return err
}
