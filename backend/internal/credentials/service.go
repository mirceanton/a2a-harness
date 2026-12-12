package credentials

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mirceanton/a2a-harness/backend/internal/db"
)

// State is a user's connection to an app.
type State int

const (
	StateNotConnected State = iota
	StateConnected
	StateExpired
)

var (
	ErrNotFound      = errors.New("unknown connected app")
	ErrUnknownServer = errors.New("no connected app serves this MCP server")
	ErrInvalid       = errors.New("invalid request")
	ErrExists        = errors.New("the app is already connected; replace the token instead")
	ErrNotConnected  = errors.New("the app is not connected")
	ErrRejected      = errors.New("the provider rejected the token")
	ErrUnavailable   = errors.New("the credential store is unavailable")
)

const (
	// refreshSkew refreshes an OAuth access token a little before it expires.
	refreshSkew = time.Minute
	// MaxGrantTTL is the longest an injected grant may be cached by the gateway: half the refresh skew, so a
	// token TokenFor returns is still valid for the whole time a cached copy can be served.
	MaxGrantTTL = refreshSkew / 2
	// usedEvery bounds the last_used_at writes of the injection hot path.
	usedEvery = time.Minute
	maxToken  = 4096
)

// Config builds a Service.
type Config struct {
	Pool    *pgxpool.Pool
	Keys    *Keyring
	Catalog *Catalog
	// PublicURL is the app origin; OAuth redirects come back to it.
	PublicURL string
	Logger    *slog.Logger
	HTTP      *http.Client // tests only; the default never follows redirects
	Now       func() time.Time
}

// Service stores credentials and answers the connected apps API and T25's lookups.
type Service struct {
	pool    *pgxpool.Pool
	q       *db.Queries
	keys    *Keyring
	catalog *Catalog
	public  string
	log     *slog.Logger
	http    *http.Client
	now     func() time.Time

	mu   sync.Mutex
	used map[string]time.Time
}

// New builds the service.
func New(c Config) *Service {
	s := &Service{pool: c.Pool, q: db.New(c.Pool), keys: c.Keys, catalog: c.Catalog, public: c.PublicURL, log: c.Logger,
		http: c.HTTP, now: c.Now, used: map[string]time.Time{}}
	if s.log == nil {
		s.log = slog.Default()
	}
	if s.http == nil {
		s.http = newHTTPClient()
	}
	if s.now == nil {
		s.now = time.Now
	}
	return s
}

// Catalog is the configured apps (T25 reads the app's Header scheme from it).
func (s *Service) Catalog() *Catalog { return s.catalog }

// secret is the encrypted payload. It never prints.
type secret struct {
	AccessToken  string     `json:"access_token"`
	RefreshToken string     `json:"refresh_token,omitempty"`
	ExpiresAt    *time.Time `json:"expires_at,omitempty"`
}

func (secret) String() string       { return "[redacted]" }
func (secret) GoString() string     { return "[redacted]" }
func (secret) LogValue() slog.Value { return slog.StringValue("[redacted]") }
func (s secret) due(now time.Time) bool {
	return s.ExpiresAt != nil && !now.Add(refreshSkew).Before(*s.ExpiresAt)
}

func pgUUID(id uuid.UUID) pgtype.UUID { return pgtype.UUID{Bytes: id, Valid: true} }

func (s *Service) seal(user uuid.UUID, app string, sec secret) (Envelope, error) {
	plain, err := json.Marshal(sec)
	if err != nil {
		return Envelope{}, err
	}
	return s.keys.Seal(plain, recordAAD(user.String(), app))
}

func (s *Service) open(user uuid.UUID, app string, e Envelope) (secret, error) {
	plain, err := s.keys.Open(e, recordAAD(user.String(), app))
	if err != nil {
		return secret{}, err
	}
	var sec secret
	if err := json.Unmarshal(plain, &sec); err != nil || sec.AccessToken == "" {
		return secret{}, errors.New("stored credential is unreadable")
	}
	return sec, nil
}

// AppStatus is an app with the caller's connection to it. It carries no secret.
type AppStatus struct {
	App   App
	State State
	Row   *db.ConnectedApp // nil when not connected
}

// List returns every catalog app with the user's state.
func (s *Service) List(ctx context.Context, user uuid.UUID) ([]AppStatus, error) {
	rows, err := s.q.ListConnectedApps(ctx, pgUUID(user))
	if err != nil {
		return nil, err
	}
	byApp := make(map[string]db.ConnectedApp, len(rows))
	for _, r := range rows {
		byApp[r.AppID] = r
	}
	var out []AppStatus
	for _, a := range s.catalog.Apps() {
		st := AppStatus{App: a}
		if r, ok := byApp[a.ID]; ok {
			st.Row, st.State = &r, stateOf(r.Status)
		}
		out = append(out, st)
	}
	return out, nil
}

func stateOf(status string) State {
	switch status {
	case "CONNECTED":
		return StateConnected
	case "EXPIRED":
		return StateExpired
	}
	return StateNotConnected
}

func (s *Service) status(ctx context.Context, user uuid.UUID, app App) (AppStatus, error) {
	row, err := s.q.GetConnectedApp(ctx, db.GetConnectedAppParams{OwnerID: pgUUID(user), AppID: app.ID})
	if errors.Is(err, pgx.ErrNoRows) {
		return AppStatus{App: app}, nil
	}
	if err != nil {
		return AppStatus{}, err
	}
	return AppStatus{App: app, State: stateOf(row.Status), Row: &row}, nil
}

// SaveToken connects a TOKEN app (replace=false) or replaces its token (replace=true). The provider is asked
// once first: a 401 refuses the token, anything else (outage, rate limit) still stores it, without metadata.
func (s *Service) SaveToken(ctx context.Context, user uuid.UUID, appID, token string, replace bool) (AppStatus, error) {
	app, ok := s.catalog.App(appID)
	if !ok {
		return AppStatus{}, ErrNotFound
	}
	if app.Type != TypeToken {
		return AppStatus{}, fmt.Errorf("%w: %s connects with OAuth", ErrInvalid, app.Name)
	}
	if err := validToken(token); err != nil {
		return AppStatus{}, err
	}
	current, err := s.status(ctx, user, app)
	if err != nil {
		return AppStatus{}, err
	}
	switch {
	case !replace && current.Row != nil:
		return AppStatus{}, ErrExists
	case replace && current.Row == nil:
		return AppStatus{}, ErrNotConnected
	}
	res, err := s.probe(ctx, app, token)
	if err != nil {
		s.log.Warn("connected app: token not verified", "app", app.ID, "error", err)
	} else if res.rejected {
		return AppStatus{}, ErrRejected
	}
	action := "connected_app.add"
	if replace {
		action = "connected_app.replace"
	}
	return s.store(ctx, user, app, secret{AccessToken: token}, res.account, res.scopes, action, nil)
}

// store writes the credential, the app row and the audit entry in one transaction.
func (s *Service) store(ctx context.Context, user uuid.UUID, app App, sec secret, account string, scopes []string, action string, details map[string]any) (AppStatus, error) {
	env, err := s.seal(user, app.ID, sec)
	if err != nil {
		return AppStatus{}, err
	}
	if scopes == nil {
		scopes = []string{}
	}
	scopeJSON, _ := json.Marshal(scopes)
	serverJSON, _ := json.Marshal(app.MCPServers)
	var row db.ConnectedApp
	err = s.inTx(ctx, func(q *db.Queries) error {
		var err error
		row, err = q.PutConnectedApp(ctx, db.PutConnectedAppParams{OwnerID: pgUUID(user), AppID: app.ID, CredentialType: string(app.Type),
			Scopes: scopeJSON, McpServerIds: serverJSON, AccountName: account})
		if err != nil {
			return err
		}
		if err = q.UpsertCredential(ctx, db.UpsertCredentialParams{OwnerID: pgUUID(user), AppID: app.ID, KekID: env.KeyID,
			WrappedDek: env.WrappedDEK, Ciphertext: env.Ciphertext}); err != nil {
			return err
		}
		return s.audit(ctx, q, user, action, app.ID, details)
	})
	if err != nil {
		return AppStatus{}, err
	}
	s.forget(user, app.ID)
	return AppStatus{App: app, State: StateConnected, Row: &row}, nil
}

// Remove deletes the user's credential and connection. Removing what is not connected is not an error.
func (s *Service) Remove(ctx context.Context, user uuid.UUID, appID string) error {
	app, ok := s.catalog.App(appID)
	if !ok {
		return ErrNotFound
	}
	return s.inTx(ctx, func(q *db.Queries) error {
		n, err := q.DeleteConnectedApp(ctx, db.DeleteConnectedAppParams{OwnerID: pgUUID(user), AppID: app.ID})
		if err != nil || n == 0 {
			return err
		}
		s.forget(user, app.ID)
		return s.audit(ctx, q, user, "connected_app.remove", app.ID, nil)
	})
}

// TestResult is the outcome of Test.
type TestResult struct {
	Success bool
	Message string
	Status  AppStatus
}

// Test calls the provider with the stored token. 2xx refreshes the account metadata (and un-expires the app),
// 401 marks it Expired, anything else leaves it as is and says what happened.
func (s *Service) Test(ctx context.Context, user uuid.UUID, appID string) (TestResult, error) {
	app, ok := s.catalog.App(appID)
	if !ok {
		return TestResult{}, ErrNotFound
	}
	st, err := s.status(ctx, user, app)
	if err != nil {
		return TestResult{}, err
	}
	if st.Row == nil {
		return TestResult{}, ErrNotConnected
	}
	// An expired record is still tried: the provider may accept it again (a revoked then restored token).
	sec, err := s.load(ctx, user, app)
	if err != nil {
		return TestResult{}, err
	}
	if sec.due(s.now()) {
		if sec, err = s.refresh(ctx, user, app); err != nil {
			return TestResult{}, err
		}
		if sec.AccessToken == "" { // the grant is gone; refresh marked the app Expired
			st, err = s.status(ctx, user, app)
			return TestResult{Message: app.Name + " no longer accepts the connection.", Status: st}, err
		}
	}
	res, err := s.probe(ctx, app, sec.AccessToken)
	out := TestResult{Status: st}
	var audit map[string]any
	switch {
	case err != nil:
		out.Message = "Could not reach " + app.Name + "."
		audit = map[string]any{"result": "unreachable"}
	case res.ok:
		account, scopes := res.account, res.scopes
		if account == "" {
			account = st.Row.AccountName
		}
		if scopes == nil {
			scopes = decodeStrings(st.Row.Scopes)
		}
		scopeJSON, _ := json.Marshal(scopes)
		row, err := s.q.SetConnectedAppAccount(ctx, db.SetConnectedAppAccountParams{OwnerID: pgUUID(user), AppID: app.ID, AccountName: account, Scopes: scopeJSON})
		if err != nil {
			return TestResult{}, err
		}
		out.Success, out.Message, out.Status = true, app.Name+" accepted the token.", AppStatus{App: app, State: StateConnected, Row: &row}
		audit = map[string]any{"result": "ok"}
	case res.rejected:
		if err := s.MarkExpired(ctx, user, app.ID); err != nil {
			return TestResult{}, err
		}
		if out.Status, err = s.status(ctx, user, app); err != nil {
			return TestResult{}, err
		}
		out.Message = app.Name + " rejected the token."
		audit = map[string]any{"result": "rejected"}
	default:
		out.Message = fmt.Sprintf("%s answered %d.", app.Name, res.status)
		audit = map[string]any{"result": "error", "status": res.status}
	}
	if err := s.inTx(ctx, func(q *db.Queries) error { return s.audit(ctx, q, user, "connected_app.test", app.ID, audit) }); err != nil {
		return TestResult{}, err
	}
	return out, nil
}

// load reads and decrypts a credential without refreshing it.
func (s *Service) load(ctx context.Context, user uuid.UUID, app App) (secret, error) {
	row, err := s.q.GetCredential(ctx, db.GetCredentialParams{OwnerID: pgUUID(user), AppID: app.ID})
	if err != nil {
		return secret{}, err
	}
	return s.open(user, app.ID, Envelope{KeyID: row.KekID, WrappedDEK: row.WrappedDek, Ciphertext: row.Ciphertext})
}

// TokenFor is the lookup T25's credential hook makes on every MCP request: the user's token for the app that
// serves mcpServer. Only StateConnected comes with a token. A store failure is an error, never "not connected",
// so the caller can fail closed. OAuth tokens near expiry are refreshed here.
func (s *Service) TokenFor(ctx context.Context, user uuid.UUID, mcpServer string) (string, State, error) {
	app, ok := s.catalog.ForServer(mcpServer)
	if !ok {
		return "", StateNotConnected, ErrUnknownServer
	}
	row, err := s.q.GetCredential(ctx, db.GetCredentialParams{OwnerID: pgUUID(user), AppID: app.ID})
	if errors.Is(err, pgx.ErrNoRows) {
		return "", StateNotConnected, nil
	}
	if err != nil {
		return "", StateNotConnected, err
	}
	if row.Status == "EXPIRED" {
		return "", StateExpired, nil
	}
	sec, err := s.open(user, app.ID, Envelope{KeyID: row.KekID, WrappedDEK: row.WrappedDek, Ciphertext: row.Ciphertext})
	if err != nil {
		return "", StateNotConnected, err
	}
	if sec.due(s.now()) {
		if sec, err = s.refresh(ctx, user, app); err != nil {
			return "", StateNotConnected, err
		}
		if sec.AccessToken == "" {
			return "", StateExpired, nil
		}
	}
	s.touch(ctx, user, app.ID)
	return sec.AccessToken, StateConnected, nil
}

// refresh renews an OAuth access token under a row lock, so two replicas do not both spend the refresh token.
// It returns an empty secret when the grant is gone and the app has been marked Expired.
func (s *Service) refresh(ctx context.Context, user uuid.UUID, app App) (secret, error) {
	var out secret
	err := s.inTx(ctx, func(q *db.Queries) error {
		row, err := q.LockCredential(ctx, db.LockCredentialParams{OwnerID: pgUUID(user), AppID: app.ID})
		if err != nil {
			return err
		}
		sec, err := s.open(user, app.ID, Envelope{KeyID: row.KekID, WrappedDEK: row.WrappedDek, Ciphertext: row.Ciphertext})
		if err != nil {
			return err
		}
		if !sec.due(s.now()) { // another replica got there first
			out = sec
			return nil
		}
		if app.OAuth == nil || sec.RefreshToken == "" {
			return s.expire(ctx, q, user, app.ID, "no_refresh_token")
		}
		g, err := s.tokenRequest(ctx, app, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {sec.RefreshToken}})
		// Only a grant the provider no longer honours expires the app. Other refusals (a wrong client secret,
		// a rate limit) are our problem, not the user's: they fail the lookup and leave the state alone.
		var refused *oauthError
		if errors.As(err, &refused) && (refused.code == "invalid_grant" || refused.code == "bad_refresh_token") {
			return s.expire(ctx, q, user, app.ID, refused.code)
		}
		if err != nil {
			return err
		}
		next := secret{AccessToken: g.AccessToken, RefreshToken: sec.RefreshToken, ExpiresAt: g.ExpiresAt}
		if g.RefreshToken != "" {
			next.RefreshToken = g.RefreshToken // providers that rotate refresh tokens
		}
		env, err := s.seal(user, app.ID, next)
		if err != nil {
			return err
		}
		out = next
		return q.UpsertCredential(ctx, db.UpsertCredentialParams{OwnerID: pgUUID(user), AppID: app.ID, KekID: env.KeyID,
			WrappedDek: env.WrappedDEK, Ciphertext: env.Ciphertext})
	})
	return out, err
}

// MarkExpired records that the provider rejected the user's token (T25 calls it when an upstream 401 is
// reported). The credential stays so the user can see which app to reconnect.
func (s *Service) MarkExpired(ctx context.Context, user uuid.UUID, appID string) error {
	if _, ok := s.catalog.App(appID); !ok {
		return ErrNotFound
	}
	return s.inTx(ctx, func(q *db.Queries) error { return s.expire(ctx, q, user, appID, "provider_rejected") })
}

func (s *Service) expire(ctx context.Context, q *db.Queries, user uuid.UUID, appID, reason string) error {
	n, err := q.MarkConnectedAppExpired(ctx, db.MarkConnectedAppExpiredParams{OwnerID: pgUUID(user), AppID: appID})
	if err != nil || n == 0 {
		return err
	}
	return s.audit(ctx, q, user, "connected_app.expire", appID, map[string]any{"reason": reason})
}

// touch records use at most once a minute per user and app.
func (s *Service) touch(ctx context.Context, user uuid.UUID, appID string) {
	key, now := user.String()+"/"+appID, s.now()
	s.mu.Lock()
	if last, ok := s.used[key]; ok && now.Sub(last) < usedEvery {
		s.mu.Unlock()
		return
	}
	s.used[key] = now
	s.mu.Unlock()
	if err := s.q.TouchConnectedApp(ctx, db.TouchConnectedAppParams{OwnerID: pgUUID(user), AppID: appID}); err != nil {
		s.log.Warn("connected app: last-used not recorded", "app", appID, "error", err)
	}
}

func (s *Service) forget(user uuid.UUID, appID string) {
	s.mu.Lock()
	delete(s.used, user.String()+"/"+appID)
	s.mu.Unlock()
}

// Rewrap moves every record wrapped by an older KEK to the active one, in batches, and returns how many it
// moved. It never decrypts a secret and skips rows replaced meanwhile.
func (s *Service) Rewrap(ctx context.Context) (int, error) {
	moved := 0
	for {
		rows, err := s.q.ListCredentialsToRewrap(ctx, db.ListCredentialsToRewrapParams{KekID: s.keys.ActiveID(), Limit: 100})
		if err != nil {
			return moved, err
		}
		if len(rows) == 0 {
			return moved, nil
		}
		progress := 0
		for _, r := range rows {
			keyID, wrapped, err := s.keys.Rewrap(r.KekID, r.WrappedDek, recordAAD(uuid.UUID(r.OwnerID.Bytes).String(), r.AppID))
			if err != nil {
				s.log.Error("credentials: re-wrap failed", "app", r.AppID, "error", err)
				continue
			}
			n, err := s.q.RewrapCredential(ctx, db.RewrapCredentialParams{OwnerID: r.OwnerID, AppID: r.AppID, KekID: keyID, WrappedDek: wrapped, WrappedDek_2: r.WrappedDek})
			if err != nil {
				return moved, err
			}
			progress += int(n)
		}
		if progress == 0 { // only unrecoverable rows are left; do not spin on them
			return moved, errors.New("credentials: some records could not be re-wrapped (is the old key still configured?)")
		}
		moved += progress
	}
}

func (s *Service) inTx(ctx context.Context, f func(*db.Queries) error) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := f(s.q.WithTx(tx)); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// audit writes one entry; details never include a token.
func (s *Service) audit(ctx context.Context, q *db.Queries, user uuid.UUID, action, appID string, details map[string]any) error {
	if details == nil {
		details = map[string]any{}
	}
	details["app"] = appID
	b, _ := json.Marshal(details)
	_, err := q.CreateAuditLogEntry(ctx, db.CreateAuditLogEntryParams{ActorID: pgUUID(user), Action: action, SubjectType: "connected_app",
		SubjectID: user.String() + "/" + appID, Details: b})
	return err
}

func decodeStrings(b []byte) []string {
	var out []string
	_ = json.Unmarshal(b, &out)
	return out
}

// validToken accepts what can sit in an Authorization header: visible ASCII, no whitespace or control bytes.
func validToken(t string) error {
	if t == "" || len(t) > maxToken {
		return fmt.Errorf("%w: the token must be 1 to %d characters", ErrInvalid, maxToken)
	}
	for i := 0; i < len(t); i++ {
		if t[i] < 0x21 || t[i] > 0x7e {
			return fmt.Errorf("%w: the token may only contain visible ASCII characters", ErrInvalid)
		}
	}
	return nil
}
