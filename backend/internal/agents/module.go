package agents

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"

	harnessv1 "github.com/mirceanton/a2a-harness/backend/gen/harness/v1"
	"github.com/mirceanton/a2a-harness/backend/internal/agents/catalog"
	"github.com/mirceanton/a2a-harness/backend/internal/app"
	"github.com/mirceanton/a2a-harness/backend/internal/config"
	"github.com/mirceanton/a2a-harness/backend/internal/github"
	"github.com/mirceanton/a2a-harness/backend/internal/worker"
)

// Module provides the agent-change service to the catalog's AgentService and follows open changes in the worker.
//
// Settings (HARNESS_ prefix, each also readable from <NAME>_FILE):
//
//	GITOPS_REPO                      owner/name of the gitops repository (e.g. mirceanton/home-ops-agents); empty
//	                                 turns agent management off (listing still works)
//	GITOPS_BRANCH                    base branch, default main
//	GITHUB_APP_ID                    the GitHub App (mr-borboto)
//	GITHUB_APP_INSTALLATION_ID       its installation on the repository; discovered by repository when unset
//	GITHUB_APP_PRIVATE_KEY           the app's PEM private key (use _FILE for the mounted Secret)
//	GITHUB_API_URL                   default https://api.github.com
//	SESSION_KEY                      base64 key; preview tokens are signed with a key derived from it
type Module struct {
	identity IdentityFunc
	catalog  func() *catalog.Catalog
	modes    Modes
	models   func(ctx context.Context) []*harnessv1.Model
	git      Git // tests
	svc      *Service
}

// Option customises the module.
type Option func(*Module)

// WithIdentity supplies the caller (auth.FromContext).
func WithIdentity(f IdentityFunc) Option { return func(m *Module) { m.identity = f } }

// WithCatalog supplies the agent catalog (catalog.Module.Catalog), read per call because it registers earlier but may
// be disabled.
func WithCatalog(f func() *catalog.Catalog) Option { return func(m *Module) { m.catalog = f } }

// WithModes supplies the MCP servers' credential modes for the New agent form (access.LazyModes).
func WithModes(f Modes) Option { return func(m *Module) { m.modes = f } }

// WithModels supplies the allowlisted models (the generic chat pickers); a change's model_id must be in the list.
func WithModels(f func(ctx context.Context) []*harnessv1.Model) Option {
	return func(m *Module) { m.models = f }
}

// WithGit replaces the GitHub client (tests).
func WithGit(g Git) Option { return func(m *Module) { m.git = g } }

// NewModule creates the module.
func NewModule(opts ...Option) *Module {
	m := &Module{}
	for _, o := range opts {
		o(m)
	}
	return m
}

func (*Module) Name() string { return "agents" }

// Changes returns the service for catalog.WithChanges; nil when the module is disabled.
func (m *Module) Changes() catalog.Changes {
	if m.svc == nil {
		return nil
	}
	return m.svc
}

// Service returns the concrete service (tests).
func (m *Module) Service() *Service { return m.svc }

func (m *Module) Register(_ context.Context, d app.Deps, _ *app.Registry) error {
	logger := d.Logger
	if logger == nil {
		logger = slog.Default()
	}
	if m.catalog == nil {
		return errors.New("agents: a catalog is required")
	}
	git := m.git
	if git == nil {
		g, err := gitFromEnv(logger)
		if err != nil {
			return err
		}
		if g != nil {
			git = g
		}
	}
	key, err := previewKey(d.Config.Environment == "production")
	if err != nil {
		return err
	}
	m.svc = New(Config{Git: git, Catalog: m.catalog, Pool: d.DB.Pool, Identity: m.identity, Modes: m.modes, Models: m.models, PreviewKey: key, Logger: logger})
	worker.RegisterWorker(d.Jobs, &TrackWorker{svc: m.svc})
	d.Jobs.RegisterPeriodic(trackPeriodic())
	return nil
}

// gitFromEnv builds the GitHub client, or returns nil (agent management off) when no repository is configured.
func gitFromEnv(logger *slog.Logger) (Git, error) {
	repo, err := config.String("GITOPS_REPO")
	if err != nil {
		return nil, err
	}
	if repo == "" {
		logger.Info("agent management is off: HARNESS_GITOPS_REPO is not set")
		return nil, nil
	}
	owner, name, ok := strings.Cut(repo, "/")
	if !ok || owner == "" || name == "" || strings.Contains(name, "/") {
		return nil, fmt.Errorf("HARNESS_GITOPS_REPO %q must be owner/name", repo)
	}
	appID, err := intSetting("GITHUB_APP_ID")
	if err != nil {
		return nil, err
	}
	installation, err := intSetting("GITHUB_APP_INSTALLATION_ID")
	if err != nil {
		return nil, err
	}
	pem, err := config.String("GITHUB_APP_PRIVATE_KEY")
	if err != nil {
		return nil, err
	}
	if appID == 0 || pem == "" {
		return nil, errors.New("HARNESS_GITOPS_REPO is set, so HARNESS_GITHUB_APP_ID and HARNESS_GITHUB_APP_PRIVATE_KEY (or _FILE) are required")
	}
	branch, err := config.String("GITOPS_BRANCH")
	if err != nil {
		return nil, err
	}
	api, err := config.String("GITHUB_API_URL")
	if err != nil {
		return nil, err
	}
	return github.New(github.Config{AppID: appID, InstallationID: installation, PrivateKey: []byte(pem), Owner: owner, Repo: name, BaseBranch: branch, APIURL: api})
}

func intSetting(name string) (int64, error) {
	v, err := config.String(name)
	if err != nil || v == "" {
		return 0, err
	}
	n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("HARNESS_%s must be a number", name)
	}
	return n, nil
}

// previewKey derives the preview-signing key from HARNESS_SESSION_KEY; without one (development) a random key is
// used, so previews work within one process.
func previewKey(production bool) ([]byte, error) {
	raw, err := config.String("SESSION_KEY")
	if err != nil {
		return nil, err
	}
	if raw == "" {
		if production {
			return nil, errors.New("HARNESS_SESSION_KEY is required")
		}
		k := make([]byte, 32)
		if _, err := rand.Read(k); err != nil {
			return nil, err
		}
		return k, nil
	}
	b, err := base64.StdEncoding.DecodeString(strings.TrimSpace(raw))
	if err != nil || len(b) < 16 {
		return nil, errors.New("HARNESS_SESSION_KEY must be base64 of at least 16 bytes")
	}
	return b, nil
}
