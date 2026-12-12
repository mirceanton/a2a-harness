// Package preflight checks, before a turn is sent, that the user has connected every app the turn's MCP servers
// act through (S7). Without it the agent only sees the credential hook's bare 403 on its first tool call; with it
// the chat shows the Connect prompt and the automation run fails with a clear reason.
//
// The check is advisory. When the credential store is off or a lookup fails it lets the turn through (and logs):
// the gateway's FailClosed hook still refuses an unconnected user, so nothing is ever sent upstream without a token.
package preflight

import (
	"context"
	"fmt"
	"log/slog"
	"net/url"
	"strings"

	"github.com/google/uuid"
	harnessv1 "github.com/mirceanton/a2a-harness/backend/gen/harness/v1"
	"github.com/mirceanton/a2a-harness/backend/internal/credentials"
)

// Credentials is the part of the credential store the check reads (*credentials.Service implements it).
type Credentials interface {
	List(ctx context.Context, user uuid.UUID) ([]credentials.AppStatus, error)
	Catalog() *credentials.Catalog
}

// Gap is one app a turn needs and the user has not (or no longer) connected.
type Gap struct {
	App    credentials.App
	Server string // the MCP server that needs the app
	State  credentials.State
}

// ConnectURL is the path of the Connected apps tab prepared to connect the app.
func (g Gap) ConnectURL() string { return "/profile/apps?connect=" + url.QueryEscape(g.App.ID) }

// Reason is the sentence for a run's failure and the chat's error text. who says what needs the account: "the
// firefly agent", "this chat".
func (g Gap) Reason(who string) string {
	if g.State == credentials.StateExpired {
		return fmt.Sprintf("Reconnect %s: its saved credential was rejected, so %s cannot use your account.", g.App.Name, who)
	}
	return fmt.Sprintf("Connect %s to let %s use your account.", g.App.Name, who)
}

// ChatError is the not_connected event the Connect prompt renders: app_id is the real app, server_id the MCP
// server, connect_url a path on this app.
func (g Gap) ChatError(who string) *harnessv1.ChatError {
	return &harnessv1.ChatError{
		Code:       harnessv1.ChatErrorCode_CHAT_ERROR_CODE_NOT_CONNECTED,
		Message:    g.Reason(who),
		AppId:      g.App.ID,
		ServerId:   g.Server,
		ConnectUrl: g.ConnectURL(),
	}
}

// Checker answers which of a turn's MCP servers still need the user's connection.
type Checker struct {
	credentials func() Credentials
	log         *slog.Logger
}

// New creates a checker. credentials is read per call because the credentials module may be disabled or not yet
// registered; it may return nil.
func New(credentials func() Credentials, log *slog.Logger) *Checker {
	if log == nil {
		log = slog.Default()
	}
	return &Checker{credentials: credentials, log: log}
}

// Check returns the first gap per app among servers (MCP server names as the gateway and the catalog know them).
// Servers no connected app serves (agent-mode servers, a passthrough utils) are not the user's to connect and are
// skipped. It returns nothing when the store is off, and an error when the state cannot be read: callers log the
// error and send anyway.
func (c *Checker) Check(ctx context.Context, user uuid.UUID, servers []string) ([]Gap, error) {
	if c == nil || c.credentials == nil || len(servers) == 0 {
		return nil, nil
	}
	creds := c.credentials()
	if creds == nil {
		return nil, nil
	}
	cat := creds.Catalog()
	if cat == nil {
		return nil, nil
	}
	var need []credentials.App
	serverOf := map[string]string{}
	for _, s := range servers {
		app, ok := cat.ForServer(strings.TrimSpace(s))
		if !ok {
			continue
		}
		if _, seen := serverOf[app.ID]; !seen {
			serverOf[app.ID] = s
			need = append(need, app)
		}
	}
	if len(need) == 0 {
		return nil, nil
	}
	statuses, err := creds.List(ctx, user)
	if err != nil {
		return nil, fmt.Errorf("read connected apps: %w", err)
	}
	state := map[string]credentials.State{}
	for _, st := range statuses {
		state[st.App.ID] = st.State
	}
	var gaps []Gap
	for _, app := range need {
		if st := state[app.ID]; st != credentials.StateConnected {
			gaps = append(gaps, Gap{App: app, Server: serverOf[app.ID], State: st})
		}
	}
	return gaps, nil
}

// Log reports a failed check once, at the place that lets the turn through.
func (c *Checker) Log(what string, err error) {
	if c != nil {
		c.log.Warn("connected-apps pre-flight failed; sending anyway ("+what+")", "error", err)
	}
}
