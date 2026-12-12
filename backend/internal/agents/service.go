// Package agents is the T28 backend of the Agents page: it lists agents with the app's change state, serves the MCP
// catalog for the New agent form, previews a change as exact Git files, opens it as a PR with the app's own GitHub
// App identity, and follows the PR until Kagent reports the agent Ready.
//
// The catalog (backend/internal/agents/catalog) reads the cluster; this package reads Git (the gitops repository's
// base branch) and writes only under agents/ and teams/ (backend/internal/github enforces it).
//
// Permissions: any signed-in user may propose a new agent or team; editing or deleting one is for administrators
// only, and only for agents the app created (their Agent carries app.kubernetes.io/part-of=harness).
package agents

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"sort"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	harnessv1 "github.com/mirceanton/a2a-harness/backend/gen/harness/v1"
	"github.com/mirceanton/a2a-harness/backend/internal/agents/catalog"
	"github.com/mirceanton/a2a-harness/backend/internal/db"
	"github.com/mirceanton/a2a-harness/backend/internal/github"
	"github.com/mirceanton/a2a-harness/gitops/check"
	"github.com/mirceanton/a2a-harness/gitops/render"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// Identity is the signed-in caller.
type Identity struct {
	UserID   uuid.UUID
	Username string
	IsAdmin  bool
}

// IdentityFunc resolves the caller from the request context; an error means unauthenticated.
type IdentityFunc func(ctx context.Context) (Identity, error)

// Config wires a Service.
type Config struct {
	// Git is nil when the gitops repository is not configured; changes are then refused and listing still works.
	Git      Git
	Catalog  func() *catalog.Catalog
	Pool     *pgxpool.Pool
	Identity IdentityFunc
	Modes    Modes
	// Models supplies the allowlisted models (the same list ListModels serves). A change's model_id must be in it;
	// nil skips the check (tests and development without model chats).
	Models func(ctx context.Context) []*harnessv1.Model
	// PreviewKey signs preview tokens (HMAC-SHA256).
	PreviewKey   []byte
	RenderConfig render.Config
	Logger       *slog.Logger
	Now          func() time.Time
}

// Service implements catalog.Changes.
type Service struct {
	git       Git
	cat       func() *catalog.Catalog
	q         *db.Queries
	pool      *pgxpool.Pool
	identity  IdentityFunc
	models    func(ctx context.Context) []*harnessv1.Model
	log       *slog.Logger
	now       func() time.Time
	renderCfg render.Config
	snaps     *snapshots
	mcp       *mcpCatalog
	sign      *signer
}

var _ catalog.Changes = (*Service)(nil)

// New creates the service.
func New(cfg Config) *Service {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	if cfg.RenderConfig.Namespace == "" {
		cfg.RenderConfig = render.DefaultConfig()
	}
	s := &Service{git: cfg.Git, cat: cfg.Catalog, q: db.New(cfg.Pool), pool: cfg.Pool, identity: cfg.Identity, models: cfg.Models, log: cfg.Logger, now: cfg.Now,
		renderCfg: cfg.RenderConfig, sign: &signer{key: cfg.PreviewKey, now: cfg.Now},
		mcp: &mcpCatalog{cat: cfg.Catalog, modes: cfg.Modes, ttl: 30 * time.Second, now: cfg.Now}}
	if cfg.Git != nil {
		s.snaps = &snapshots{git: cfg.Git}
	}
	return s
}

func (s *Service) who(ctx context.Context) (Identity, error) {
	if s.identity == nil {
		return Identity{}, connect.NewError(connect.CodeUnauthenticated, errors.New("sign in required"))
	}
	id, err := s.identity(ctx)
	if err != nil {
		return Identity{}, connect.NewError(connect.CodeUnauthenticated, errors.New("sign in required"))
	}
	return id, nil
}

func (s *Service) needGit() error {
	if s.git == nil {
		return connect.NewError(connect.CodeFailedPrecondition, errors.New("agent management is not configured: set HARNESS_GITOPS_REPO and the GitHub App"))
	}
	return nil
}

func toConnect(err error) error {
	var pe *planError
	if errors.As(err, &pe) {
		return connect.NewError(pe.code, errors.New(pe.msg))
	}
	var ce *connect.Error
	if errors.As(err, &ce) {
		return err
	}
	return connect.NewError(connect.CodeUnavailable, errors.New("the gitops repository is temporarily unavailable"))
}

// ---- catalog data ----------------------------------------------------------------------------------------------

// McpCatalog implements catalog.Changes.
func (s *Service) McpCatalog(ctx context.Context) ([]*harnessv1.McpServer, error) {
	return s.mcp.servers(ctx)
}

// ListCredentialReferences lists the Secrets that exist in Git and can be referenced by an agent.
func (s *Service) ListCredentialReferences(ctx context.Context, _ *connect.Request[harnessv1.ListCredentialReferencesRequest]) (*connect.Response[harnessv1.ListCredentialReferencesResponse], error) {
	if _, err := s.who(ctx); err != nil {
		return nil, err
	}
	if err := s.needGit(); err != nil {
		return nil, err
	}
	sn, err := s.snaps.get(ctx)
	if err != nil {
		s.log.Warn("read the gitops repository", "error", err)
		return nil, toConnect(err)
	}
	return connect.NewResponse(&harnessv1.ListCredentialReferencesResponse{References: sn.credentialRefs()}), nil
}

// GetAgentDefinition reads an agent or team back from Git.
func (s *Service) GetAgentDefinition(ctx context.Context, req *connect.Request[harnessv1.GetAgentDefinitionRequest]) (*connect.Response[harnessv1.GetAgentDefinitionResponse], error) {
	if _, err := s.who(ctx); err != nil {
		return nil, err
	}
	if err := s.needGit(); err != nil {
		return nil, err
	}
	sn, err := s.snaps.get(ctx)
	if err != nil {
		s.log.Warn("read the gitops repository", "error", err)
		return nil, toConnect(err)
	}
	d, _, err := sn.readDefinition(req.Msg.GetName())
	if err != nil {
		return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("%q is not in %s", req.Msg.GetName(), s.git.Repo()))
	}
	return connect.NewResponse(&harnessv1.GetAgentDefinitionResponse{Definition: definitionProto(d), AppManaged: d.Managed}), nil
}

// ---- preview and open ------------------------------------------------------------------------------------------

func (s *Service) authorize(id Identity, op harnessv1.ChangeOperation) error {
	if op != harnessv1.ChangeOperation_CHANGE_OPERATION_CREATE && !id.IsAdmin {
		return connect.NewError(connect.CodePermissionDenied, errors.New("only administrators can edit or delete agents and teams; anyone can propose a new one"))
	}
	return nil
}

func (s *Service) clusterHas(ctx context.Context) func(string) bool {
	return func(name string) bool {
		if c := s.cat(); c != nil {
			_, err := c.Lookup(ctx, name)
			return err == nil
		}
		return false
	}
}

// prepared is everything Preview and Open compute.
type prepared struct {
	plan     *plan
	snap     *snapshot
	messages []*harnessv1.ValidationMessage
}

func (p *prepared) hasErrors() bool {
	for _, m := range p.messages {
		if m.GetSeverity() == "ERROR" {
			return true
		}
	}
	return false
}

func (s *Service) prepare(ctx context.Context, id Identity, spec *harnessv1.AgentChangeSpec) (*prepared, error) {
	if err := s.needGit(); err != nil {
		return nil, err
	}
	if err := s.authorize(id, spec.GetOperation()); err != nil {
		return nil, err
	}
	// The model maps a model.<id> Keycloak role on the agent's client, so it must come from the allowlist the
	// picker serves, never from free text. An empty model_id takes the renderer's default.
	if spec.GetOperation() != harnessv1.ChangeOperation_CHANGE_OPERATION_DELETE && spec.GetDefinition().GetModelId() != "" && s.models != nil {
		model := spec.GetDefinition().GetModelId()
		allowed := false
		for _, m := range s.models(ctx) {
			if m.GetId() == model {
				allowed = true
				break
			}
		}
		if !allowed {
			return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("model %q is not in the allowlist; pick one of the offered models", model))
		}
	}
	sn, err := s.snaps.get(ctx)
	if err != nil {
		s.log.Warn("read the gitops repository", "error", err)
		return nil, toConnect(err)
	}
	pl, err := s.buildPlan(sn, spec, s.clusterHas(ctx))
	if err != nil {
		return nil, toConnect(err)
	}
	// Every path the change touches must be inside agents/ and teams/ before anyone is shown a preview.
	for _, p := range append(pl.changed(), pl.deletes...) {
		if err := github.ValidatePath(p); err != nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, err)
		}
	}
	// Server and tool references are checked against the cluster catalog. If the catalog cannot be read the
	// change is refused (fail closed); only a deployment without a cluster at all skips the check.
	var cc *check.Catalog
	servers, err := s.mcp.servers(ctx)
	switch {
	case err == nil:
		cc = checkCatalog(servers)
	case errors.Is(err, errNoCatalog):
		// No cluster configured (development); the checker runs without tool references.
	case spec.GetOperation() != harnessv1.ChangeOperation_CHANGE_OPERATION_DELETE:
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("the MCP catalog is temporarily unavailable; preview again in a moment"))
	}
	msgs, err := s.validate(ctx, sn, pl, cc)
	if err != nil {
		s.log.Error("validate agent change", "error", err)
		return nil, connect.NewError(connect.CodeInternal, errors.New("the change could not be validated"))
	}
	return &prepared{plan: pl, snap: sn, messages: msgs}, nil
}

// validate runs the GitOps checker on the repository with the change applied and returns the findings the change
// introduces: those not already present before it, so unrelated problems elsewhere never block a PR.
func (s *Service) validate(ctx context.Context, sn *snapshot, p *plan, cc *check.Catalog) ([]*harnessv1.ValidationMessage, error) {
	run := func(files map[string][]byte) ([]check.Issue, error) {
		dir, err := os.MkdirTemp("", "harness-check-")
		if err != nil {
			return nil, err
		}
		defer func() { _ = os.RemoveAll(dir) }()
		if err := materialize(dir, files); err != nil {
			return nil, err
		}
		return check.Run(check.Options{Repo: dir, Paths: []string{"agents", "teams"}, Catalog: cc})
	}
	key := func(i check.Issue) string { return i.Severity + "|" + i.File + "|" + i.Message }
	existing := map[string]bool{}
	if base, err := run(sn.files); err == nil { // an empty repository has no manifests to check yet
		for _, i := range base {
			existing[key(i)] = true
		}
	}
	proposed := map[string][]byte{}
	for k, v := range sn.files {
		proposed[k] = v
	}
	for _, d := range p.deletes {
		delete(proposed, d)
	}
	for k, v := range p.writes {
		proposed[k] = v
	}
	issues, err := run(proposed)
	if err != nil {
		return nil, err
	}
	var out []*harnessv1.ValidationMessage
	for _, i := range issues {
		if existing[key(i)] || i.File == "-" && i.Severity == "WARN" && cc == nil {
			continue
		}
		out = append(out, &harnessv1.ValidationMessage{Severity: i.Severity, File: i.File, Message: i.Message})
	}
	return out, nil
}

// PreviewAgentChange renders the files of a change and checks them without opening a PR.
func (s *Service) PreviewAgentChange(ctx context.Context, req *connect.Request[harnessv1.PreviewAgentChangeRequest]) (*connect.Response[harnessv1.PreviewAgentChangeResponse], error) {
	id, err := s.who(ctx)
	if err != nil {
		return nil, err
	}
	spec := req.Msg.GetChange()
	pr, err := s.prepare(ctx, id, spec)
	if err != nil {
		return nil, err
	}
	token, err := s.sign.issue(id.UserID, spec)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, errors.New("cannot issue a preview token"))
	}
	resp := &harnessv1.PreviewAgentChangeResponse{PreviewToken: token, Messages: pr.messages, DeletedPaths: pr.plan.deletes}
	for _, p := range pr.plan.changed() {
		resp.Files = append(resp.Files, &harnessv1.PreviewFile{Path: p, Yaml: string(pr.plan.writes[p])})
	}
	return connect.NewResponse(resp), nil
}

// OpenAgentChange opens the PR for a change that was previewed with the same token.
func (s *Service) OpenAgentChange(ctx context.Context, req *connect.Request[harnessv1.OpenAgentChangeRequest]) (*connect.Response[harnessv1.OpenAgentChangeResponse], error) {
	id, err := s.who(ctx)
	if err != nil {
		return nil, err
	}
	spec := req.Msg.GetChange()
	if err := s.needGit(); err != nil {
		return nil, err
	}
	if err := s.authorize(id, spec.GetOperation()); err != nil {
		return nil, err
	}
	if err := s.sign.verify(req.Msg.GetPreviewToken(), id.UserID, spec); err != nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, err)
	}
	pr, err := s.prepare(ctx, id, spec)
	if err != nil {
		return nil, err
	}
	if pr.hasErrors() {
		return nil, connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("the change has validation errors: %s", firstError(pr.messages)))
	}
	pl := pr.plan
	changeID := uuid.New()
	branch := fmt.Sprintf("harness/%s/%s-%s", pl.kind, pl.name, strings.ReplaceAll(changeID.String(), "-", "")[:8])
	var baseGen int64
	if c := s.cat(); c != nil {
		if e, err := c.Lookup(ctx, pl.name); err == nil {
			baseGen = e.Generation
		}
	}
	specJSON, err := protojson.Marshal(spec)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	row, err := s.q.CreateAgentChange(ctx, db.CreateAgentChangeParams{ID: pgUUID(changeID), Kind: strings.ToUpper(pl.kind), Name: pl.name,
		Operation: opName(pl.op), RequestedBy: pgUUID(id.UserID), RequesterName: id.Username, Branch: branch, BaseGeneration: baseGen, Spec: specJSON})
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return nil, connect.NewError(connect.CodeAlreadyExists, fmt.Errorf("there is already an open change for %q; finish or close it first", pl.name))
		}
		return nil, connect.NewError(connect.CodeInternal, errors.New("cannot record the change"))
	}
	fail := func(cause error, message string) error {
		_ = s.q.FailAgentChangeOpen(context.WithoutCancel(ctx), db.FailAgentChangeOpenParams{ID: row.ID, Message: message})
		s.log.Error("open agent change", "name", pl.name, "error", cause)
		return connect.NewError(connect.CodeUnavailable, errors.New("the pull request could not be opened: "+message))
	}
	var changes []github.Change
	for _, p := range pl.changed() {
		changes = append(changes, github.Change{Path: p, Content: pl.writes[p]})
	}
	for _, p := range pl.deletes {
		changes = append(changes, github.Change{Path: p, Delete: true})
	}
	title := commitTitle(pl)
	if _, err := s.git.CommitBranch(ctx, branch, pr.snap.sha, title+"\n\nRequested by "+id.Username+" in the harness.", changes); err != nil {
		return nil, fail(err, "GitHub refused the commit")
	}
	pull, err := s.git.OpenPR(ctx, branch, title, prBody(pl, id.Username, pr.messages), []string{"harness", "harness/" + pl.kind, "harness/" + strings.ToLower(opName(pl.op))})
	if err != nil {
		_ = s.git.DeleteBranch(context.WithoutCancel(ctx), branch)
		return nil, fail(err, "GitHub refused the pull request")
	}
	row, err = s.q.SetAgentChangePR(ctx, db.SetAgentChangePRParams{ID: row.ID, PrNumber: pull.Number, PrUrl: pull.URL})
	if err != nil {
		// The PR exists but the app cannot follow it: close it and free the name instead of leaving a row that
		// blocks the name forever with pr_number 0.
		_ = s.git.ClosePR(context.WithoutCancel(ctx), pull.Number)
		_ = s.git.DeleteBranch(context.WithoutCancel(ctx), branch)
		return nil, fail(err, "the PR was opened but could not be recorded; it was closed again")
	}
	return connect.NewResponse(&harnessv1.OpenAgentChangeResponse{Change: changeProto(row)}), nil
}

// GetAgentChange returns one tracked change.
func (s *Service) GetAgentChange(ctx context.Context, req *connect.Request[harnessv1.GetAgentChangeRequest]) (*connect.Response[harnessv1.GetAgentChangeResponse], error) {
	if _, err := s.who(ctx); err != nil {
		return nil, err
	}
	id, err := uuid.Parse(req.Msg.GetChangeId())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("invalid change id"))
	}
	row, err := s.q.GetAgentChange(ctx, pgUUID(id))
	if err != nil {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("no such change"))
	}
	return connect.NewResponse(&harnessv1.GetAgentChangeResponse{Change: changeProto(row)}), nil
}

// ---- listing ---------------------------------------------------------------------------------------------------

// Overlay adds the change state to listed agents and appends agents that so far exist only as an open PR.
func (s *Service) Overlay(ctx context.Context, list []*harnessv1.Agent) ([]*harnessv1.Agent, error) {
	rows, err := s.q.ListAgentChangesForListing(ctx)
	if err != nil {
		return nil, err
	}
	byName := map[string]db.AgentChange{}
	for _, r := range rows {
		byName[r.Name] = r
	}
	present := map[string]bool{}
	for _, a := range list {
		present[a.GetName()] = true
		if r, ok := byName[a.GetName()]; ok {
			a.Change = changeProto(r)
		}
	}
	for _, r := range rows {
		if present[r.Name] || r.Operation != "CREATE" {
			continue
		}
		spec := &harnessv1.AgentChangeSpec{}
		_ = protojson.Unmarshal(r.Spec, spec)
		def := spec.GetDefinition()
		kind := harnessv1.AgentKind_AGENT_KIND_AGENT
		if r.Kind == "TEAM" {
			kind = harnessv1.AgentKind_AGENT_KIND_TEAM
		}
		list = append(list, &harnessv1.Agent{Name: r.Name, DisplayName: titleName(r.Name), Kind: kind, Description: def.GetDescription(),
			IconUrl: def.GetIconUrl(), Status: strings.ToLower(r.State), MemberNames: def.GetMemberNames(), Tools: def.GetTools(), ModelId: def.GetModelId(),
			AppManaged: true, Change: changeProto(r)})
	}
	sort.SliceStable(list, func(i, j int) bool {
		ti, tj := list[i].GetKind() == harnessv1.AgentKind_AGENT_KIND_TEAM, list[j].GetKind() == harnessv1.AgentKind_AGENT_KIND_TEAM
		if ti != tj {
			return ti
		}
		return list[i].GetName() < list[j].GetName()
	})
	return list, nil
}

func titleName(name string) string {
	words := strings.FieldsFunc(name, func(r rune) bool { return r == '-' || r == '_' })
	for i, w := range words {
		words[i] = strings.ToUpper(w[:1]) + w[1:]
	}
	return strings.Join(words, " ")
}

// ---- helpers ---------------------------------------------------------------------------------------------------

func pgUUID(id uuid.UUID) pgtype.UUID { return pgtype.UUID{Bytes: id, Valid: true} }

func opName(op harnessv1.ChangeOperation) string {
	switch op {
	case harnessv1.ChangeOperation_CHANGE_OPERATION_CREATE:
		return "CREATE"
	case harnessv1.ChangeOperation_CHANGE_OPERATION_EDIT:
		return "EDIT"
	}
	return "DELETE"
}

func opProto(op string) harnessv1.ChangeOperation {
	switch op {
	case "CREATE":
		return harnessv1.ChangeOperation_CHANGE_OPERATION_CREATE
	case "EDIT":
		return harnessv1.ChangeOperation_CHANGE_OPERATION_EDIT
	case "DELETE":
		return harnessv1.ChangeOperation_CHANGE_OPERATION_DELETE
	}
	return harnessv1.ChangeOperation_CHANGE_OPERATION_UNSPECIFIED
}

// changeProto converts a row to the API message. States are lower-case words (see agent.proto).
func changeProto(r db.AgentChange) *harnessv1.AgentChange {
	kind := harnessv1.AgentKind_AGENT_KIND_AGENT
	if r.Kind == "TEAM" {
		kind = harnessv1.AgentKind_AGENT_KIND_TEAM
	}
	out := &harnessv1.AgentChange{Id: uuid.UUID(r.ID.Bytes).String(), PrNumber: r.PrNumber, PrUrl: r.PrUrl, State: strings.ToLower(r.State),
		AgentName: r.Name, Kind: kind, RequestedBy: r.RequesterName, Operation: opProto(r.Operation), Message: r.Message, Branch: r.Branch,
		CreatedAt: timestamppb.New(r.CreatedAt.Time), UpdatedAt: timestamppb.New(r.UpdatedAt.Time)}
	var conds []catalog.Condition
	if json.Unmarshal(r.Conditions, &conds) == nil {
		for _, c := range conds {
			out.Conditions = append(out.Conditions, &harnessv1.AgentCondition{Type: c.Type, Status: c.Status, Reason: c.Reason, Message: c.Message})
		}
	}
	return out
}

func commitTitle(p *plan) string {
	switch p.op {
	case harnessv1.ChangeOperation_CHANGE_OPERATION_CREATE:
		return fmt.Sprintf("feat(%ss): add %s %s", p.kind, p.kind, p.name)
	case harnessv1.ChangeOperation_CHANGE_OPERATION_EDIT:
		return fmt.Sprintf("feat(%ss): update %s %s", p.kind, p.kind, p.name)
	}
	return fmt.Sprintf("chore(%ss): remove %s %s", p.kind, p.kind, p.name)
}

func firstError(msgs []*harnessv1.ValidationMessage) string {
	for _, m := range msgs {
		if m.GetSeverity() == "ERROR" {
			return m.GetFile() + ": " + m.GetMessage()
		}
	}
	return ""
}

const maxBody = 60000 // GitHub's limit is 65536

// prBody is the PR description: what, who asked, the files and findings, and the rollout notes.
func prBody(p *plan, requester string, msgs []*harnessv1.ValidationMessage) string {
	var b strings.Builder
	verb := map[harnessv1.ChangeOperation]string{harnessv1.ChangeOperation_CHANGE_OPERATION_CREATE: "Add", harnessv1.ChangeOperation_CHANGE_OPERATION_EDIT: "Update", harnessv1.ChangeOperation_CHANGE_OPERATION_DELETE: "Remove"}[p.op]
	fmt.Fprintf(&b, "## %s %s `%s`\n\nRequested by **%s** from the a2a-harness Agents page. Merge this PR to let Flux roll it out; the app follows the PR and shows the %s as ready once Kagent reports it Ready.\n\n", verb, p.kind, p.name, requester, p.kind)
	if p.op == harnessv1.ChangeOperation_CHANGE_OPERATION_DELETE {
		b.WriteString("> **What deleting does.** The repository has a single Flux Kustomization, so removing this directory (and its line in the aggregator) takes the objects out of its inventory and Flux **prunes** them: the Agent, ModelConfig, RemoteMCPServers, worker runtime (WorkerPool, Harness, service account), prompt and credential RBAC. The identity and token objects (the KeycloakClient and its role mappings, the OIDC and token ExternalSecrets and generators) carry `kustomize.toolkit.fluxcd.io/prune: disabled`, so Flux **leaves them in the cluster**. Remove the Keycloak client explicitly for a full cleanup.\n\n")
	}
	if len(p.writes) > 0 {
		b.WriteString("### Files\n\n")
		for _, f := range p.changed() {
			fmt.Fprintf(&b, "- `%s`\n", f)
		}
		b.WriteString("\n")
	}
	if len(p.deletes) > 0 {
		b.WriteString("### Deleted files\n\n")
		for _, f := range p.deletes {
			fmt.Fprintf(&b, "- `%s`\n", f)
		}
		b.WriteString("\n")
	}
	var warns []string
	for _, m := range msgs {
		if m.GetSeverity() == "WARN" {
			warns = append(warns, fmt.Sprintf("- `%s`: %s", m.GetFile(), m.GetMessage()))
		}
	}
	if len(warns) > 0 {
		b.WriteString("### Warnings from the checks\n\n" + strings.Join(warns, "\n") + "\n\n")
	}
	if b.Len() < maxBody/2 {
		b.WriteString("### Preview\n\n")
		for _, f := range p.changed() {
			block := fmt.Sprintf("<details><summary><code>%s</code></summary>\n\n```yaml\n%s\n```\n\n</details>\n\n", f, strings.TrimRight(string(p.writes[f]), "\n"))
			if b.Len()+len(block) > maxBody {
				b.WriteString("_Further files are in the diff._\n")
				break
			}
			b.WriteString(block)
		}
	}
	b.WriteString("---\nOpened by the a2a-harness GitHub App. The app may only write under `agents/<name>/`, `teams/<name>/` and their two aggregators.")
	return b.String()
}
