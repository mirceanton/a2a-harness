// Package githubtest is an in-memory GitHub API for tests: app JWT to installation token, refs, trees, commits,
// tarballs and pull requests, with just enough fidelity for the T28 client and service.
package githubtest

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

// PR is a pull request the mock knows.
type PR struct {
	Number   int64
	Title    string
	Body     string
	Head     string
	Base     string
	Labels   []string
	State    string // open | closed
	Merged   bool
	MergedAt time.Time
}

// Server is the mock. Files holds the base branch; Branches maps a branch to its files.
type Server struct {
	*httptest.Server
	Key *rsa.PrivateKey
	PEM []byte

	Owner, Repo  string
	AppID        int64
	Installation int64

	mu       sync.Mutex
	Files    map[string]string            // base branch content
	Branches map[string]map[string]string // pushed branches
	PRs      map[int64]*PR
	Commits  map[string]commit
	Requests []string // "METHOD path" in order, for assertions
	// Tokens counts installation tokens issued.
	Tokens int
	nextPR int64
}

type commit struct{ tree string }

// New starts the mock for owner/repo with an RSA key and a base branch "main" holding files.
func New(t *testing.T, owner, repo string, appID, installation int64, files map[string]string) *Server {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{Key: key, Owner: owner, Repo: repo, AppID: appID, Installation: installation,
		PEM:   pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}),
		Files: map[string]string{}, Branches: map[string]map[string]string{}, PRs: map[int64]*PR{}, Commits: map[string]commit{}}
	for k, v := range files {
		s.Files[k] = v
	}
	s.Server = httptest.NewServer(http.HandlerFunc(s.serve))
	t.Cleanup(s.Close)
	return s
}

// Seen reports whether any request "METHOD path-prefix" was made.
func (s *Server) Seen(method, prefix string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, r := range s.Requests {
		if strings.HasPrefix(r, method+" "+prefix) {
			return true
		}
	}
	return false
}

// Writes counts the mutating requests made so far.
func (s *Server) Writes() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, r := range s.Requests {
		if !strings.HasPrefix(r, "GET ") && !strings.Contains(r, "/access_tokens") {
			n++
		}
	}
	return n
}

// Merge merges PR n: the branch's files become the base branch.
func (s *Server) Merge(n int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	pr := s.PRs[n]
	s.Files = copyFiles(s.Branches[pr.Head])
	pr.State, pr.Merged, pr.MergedAt = "closed", true, time.Now().UTC()
}

// Close closes PR n without merging.
func (s *Server) ClosePR(n int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.PRs[n].State = "closed"
}

// PR returns a copy of PR n.
func (s *Server) PR(n int64) PR {
	s.mu.Lock()
	defer s.mu.Unlock()
	return *s.PRs[n]
}

// BranchFiles returns a copy of a pushed branch's files.
func (s *Server) BranchFiles(branch string) map[string]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return copyFiles(s.Branches[branch])
}

func copyFiles(m map[string]string) map[string]string {
	out := make(map[string]string, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

func sha(parts ...string) string {
	h := sha256.New()
	for _, p := range parts {
		h.Write([]byte(p))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))[:40]
}

func (s *Server) baseSHA() string {
	keys := make([]string, 0, len(s.Files))
	for k := range s.Files {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, k := range keys {
		b.WriteString(k + "=" + s.Files[k] + ";")
	}
	return sha("base", b.String())
}

func write(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func (s *Server) verifyJWT(tok string) bool {
	parts := strings.Split(tok, ".")
	if len(parts) != 3 {
		return false
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return false
	}
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if rsa.VerifyPKCS1v15(&s.Key.PublicKey, crypto.SHA256, sum[:], sig) != nil {
		return false
	}
	claims, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return false
	}
	var c struct {
		Iss string `json:"iss"`
		Exp int64  `json:"exp"`
	}
	return json.Unmarshal(claims, &c) == nil && c.Iss == fmt.Sprint(s.AppID) && c.Exp > time.Now().Unix()
}

func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Requests = append(s.Requests, r.Method+" "+r.URL.Path)
	auth := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	repo := fmt.Sprintf("/repos/%s/%s", s.Owner, s.Repo)
	p := r.URL.Path

	// App-authenticated endpoints.
	if p == repo+"/installation" || strings.HasPrefix(p, "/app/installations/") {
		if !s.verifyJWT(auth) {
			write(w, 401, map[string]string{"message": "bad credentials"})
			return
		}
		if p == repo+"/installation" {
			write(w, 200, map[string]any{"id": s.Installation})
			return
		}
		if p != fmt.Sprintf("/app/installations/%d/access_tokens", s.Installation) || r.Method != http.MethodPost {
			write(w, 404, map[string]string{"message": "not found"})
			return
		}
		s.Tokens++
		write(w, 201, map[string]any{"token": fmt.Sprintf("ghs_installation_%d", s.Tokens), "expires_at": time.Now().Add(time.Hour).UTC().Format(time.RFC3339)})
		return
	}
	// Everything else needs an installation token.
	if !strings.HasPrefix(auth, "ghs_installation_") {
		write(w, 401, map[string]string{"message": "bad credentials"})
		return
	}
	body := map[string]any{}
	if r.Body != nil && r.Method != http.MethodGet {
		_ = json.NewDecoder(r.Body).Decode(&body)
	}
	switch {
	case r.Method == http.MethodGet && p == repo+"/git/ref/heads/main":
		write(w, 200, map[string]any{"object": map[string]any{"sha": s.baseSHA()}})
	case r.Method == http.MethodGet && strings.HasPrefix(p, repo+"/git/commits/"):
		id := strings.TrimPrefix(p, repo+"/git/commits/")
		write(w, 200, map[string]any{"sha": id, "tree": map[string]any{"sha": "tree-" + id}})
	case r.Method == http.MethodPost && p == repo+"/git/trees":
		base, _ := body["base_tree"].(string)
		files := s.filesOfTree(base)
		entries, _ := body["tree"].([]any)
		for _, e := range entries {
			m := e.(map[string]any)
			path := m["path"].(string)
			if v, has := m["sha"]; has && v == nil {
				delete(files, path)
			} else {
				files[path], _ = m["content"].(string)
			}
		}
		id := sha("tree", fmt.Sprint(len(s.Commits)), fmt.Sprint(entries))
		s.Branches["tree:"+id] = files
		write(w, 201, map[string]any{"sha": id})
	case r.Method == http.MethodPost && p == repo+"/git/commits":
		tree, _ := body["tree"].(string)
		id := sha("commit", tree)
		s.Commits[id] = commit{tree: tree}
		write(w, 201, map[string]any{"sha": id})
	case r.Method == http.MethodPost && p == repo+"/git/refs":
		ref, _ := body["ref"].(string)
		id, _ := body["sha"].(string)
		branch := strings.TrimPrefix(ref, "refs/heads/")
		if _, exists := s.Branches[branch]; exists {
			write(w, 422, map[string]string{"message": "Reference already exists"})
			return
		}
		s.Branches[branch] = copyFiles(s.Branches["tree:"+s.Commits[id].tree])
		write(w, 201, map[string]any{"ref": ref})
	case r.Method == http.MethodDelete && strings.HasPrefix(p, repo+"/git/refs/heads/"):
		b := strings.TrimPrefix(p, repo+"/git/refs/heads/")
		if _, ok := s.Branches[b]; !ok {
			write(w, 404, map[string]string{"message": "not found"})
			return
		}
		delete(s.Branches, b)
		w.WriteHeader(204)
	case r.Method == http.MethodPost && p == repo+"/pulls":
		s.nextPR++
		pr := &PR{Number: s.nextPR, State: "open"}
		pr.Title, _ = body["title"].(string)
		pr.Body, _ = body["body"].(string)
		pr.Head, _ = body["head"].(string)
		pr.Base, _ = body["base"].(string)
		s.PRs[pr.Number] = pr
		write(w, 201, s.prJSON(pr))
	case r.Method == http.MethodPost && strings.HasSuffix(p, "/labels"):
		var n int64
		_, _ = fmt.Sscanf(strings.TrimPrefix(p, repo+"/issues/"), "%d", &n)
		if pr := s.PRs[n]; pr != nil {
			for _, l := range body["labels"].([]any) {
				pr.Labels = append(pr.Labels, l.(string))
			}
		}
		write(w, 200, []any{})
	case r.Method == http.MethodGet && strings.HasPrefix(p, repo+"/pulls/"):
		var n int64
		_, _ = fmt.Sscanf(strings.TrimPrefix(p, repo+"/pulls/"), "%d", &n)
		pr := s.PRs[n]
		if pr == nil {
			write(w, 404, map[string]string{"message": "not found"})
			return
		}
		write(w, 200, s.prJSON(pr))
	case r.Method == http.MethodPatch && strings.HasPrefix(p, repo+"/pulls/"):
		var n int64
		_, _ = fmt.Sscanf(strings.TrimPrefix(p, repo+"/pulls/"), "%d", &n)
		pr := s.PRs[n]
		if pr == nil {
			write(w, 404, map[string]string{"message": "not found"})
			return
		}
		if state, _ := body["state"].(string); state == "closed" && !pr.Merged {
			pr.State = "closed"
		}
		write(w, 200, s.prJSON(pr))
	case r.Method == http.MethodGet && strings.HasPrefix(p, repo+"/tarball/"):
		var buf bytes.Buffer
		gz := gzip.NewWriter(&buf)
		tw := tar.NewWriter(gz)
		keys := make([]string, 0, len(s.Files))
		for k := range s.Files {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			_ = tw.WriteHeader(&tar.Header{Name: s.Owner + "-" + s.Repo + "-abc123/" + k, Mode: 0o644, Size: int64(len(s.Files[k])), Typeflag: tar.TypeReg})
			_, _ = tw.Write([]byte(s.Files[k]))
		}
		_ = tw.Close()
		_ = gz.Close()
		w.Header().Set("Content-Type", "application/x-gzip")
		_, _ = w.Write(buf.Bytes())
	default:
		write(w, 404, map[string]string{"message": "not found: " + r.Method + " " + p})
	}
}

// filesOfTree resolves the tree of a commit: "tree-<base sha>" is the base branch, "tree:<id>" a created tree.
func (s *Server) filesOfTree(id string) map[string]string {
	if strings.HasPrefix(id, "tree-") {
		return copyFiles(s.Files)
	}
	return copyFiles(s.Branches["tree:"+id])
}

func (s *Server) prJSON(pr *PR) map[string]any {
	out := map[string]any{"number": pr.Number, "html_url": fmt.Sprintf("https://github.example/%s/%s/pull/%d", s.Owner, s.Repo, pr.Number),
		"state": pr.State, "merged": pr.Merged, "head": map[string]any{"ref": pr.Head}}
	if pr.Merged {
		out["merged_at"] = pr.MergedAt.Format(time.RFC3339)
	}
	return out
}
