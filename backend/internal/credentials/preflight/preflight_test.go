package preflight

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/google/uuid"
	harnessv1 "github.com/mirceanton/a2a-harness/backend/gen/harness/v1"
	"github.com/mirceanton/a2a-harness/backend/internal/credentials"
)

const catalogYAML = `
apps:
  - id: firefly
    name: Firefly III
    description: finance
    credentialType: TOKEN
    mcpServers: [firefly-user]
    test: {url: "https://firefly.example/api/v1/about/user"}
  - id: navidrome
    name: Navidrome
    description: music
    credentialType: TOKEN
    mcpServers: [navidrome-user]
    test: {url: "https://navidrome.example/rest/ping"}
`

type fakeCreds struct {
	cat   *credentials.Catalog
	state map[string]credentials.State
	err   error
	calls int
}

func (f *fakeCreds) Catalog() *credentials.Catalog { return f.cat }

func (f *fakeCreds) List(context.Context, uuid.UUID) ([]credentials.AppStatus, error) {
	f.calls++
	if f.err != nil {
		return nil, f.err
	}
	var out []credentials.AppStatus
	for _, a := range f.cat.Apps() {
		out = append(out, credentials.AppStatus{App: a, State: f.state[a.ID]})
	}
	return out, nil
}

func newFake(t *testing.T, state map[string]credentials.State) *fakeCreds {
	t.Helper()
	cat, err := credentials.ParseCatalog([]byte(catalogYAML))
	if err != nil {
		t.Fatal(err)
	}
	return &fakeCreds{cat: cat, state: state}
}

func checker(c *fakeCreds) *Checker {
	return New(func() Credentials {
		if c == nil {
			return nil
		}
		return c
	}, slog.New(slog.DiscardHandler))
}

func TestCheck(t *testing.T) {
	user := uuid.New()
	cases := []struct {
		name    string
		state   map[string]credentials.State
		servers []string
		want    []string // "app:state"
	}{
		{"not connected", nil, []string{"firefly-user"}, []string{"firefly:0"}},
		{"connected", map[string]credentials.State{"firefly": credentials.StateConnected}, []string{"firefly-user"}, nil},
		{"expired", map[string]credentials.State{"firefly": credentials.StateExpired}, []string{"firefly-user"}, []string{"firefly:2"}},
		{"servers no app serves are skipped", nil, []string{"utils", "exa"}, nil},
		{"one gap per app and only the missing ones", map[string]credentials.State{"firefly": credentials.StateConnected},
			[]string{"firefly-user", "navidrome-user", "navidrome-user"}, []string{"navidrome:0"}},
		{"no servers", nil, nil, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gaps, err := checker(newFake(t, tc.state)).Check(context.Background(), user, tc.servers)
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, g := range gaps {
				got = append(got, g.App.ID+":"+string(rune('0'+int(g.State))))
			}
			if strings.Join(got, ",") != strings.Join(tc.want, ",") {
				t.Fatalf("gaps = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestCheckNeverBlocksWithoutAStore(t *testing.T) {
	user := uuid.New()
	// The credentials module is disabled.
	if gaps, err := checker(nil).Check(context.Background(), user, []string{"firefly-user"}); gaps != nil || err != nil {
		t.Fatalf("store off: gaps = %v, err = %v", gaps, err)
	}
	// A nil checker (no module wired).
	var none *Checker
	if gaps, err := none.Check(context.Background(), user, []string{"firefly-user"}); gaps != nil || err != nil {
		t.Fatalf("nil checker: gaps = %v, err = %v", gaps, err)
	}
	// A failing lookup is an error the caller logs and ignores.
	f := newFake(t, nil)
	f.err = errors.New("db down")
	if _, err := checker(f).Check(context.Background(), user, []string{"firefly-user"}); err == nil {
		t.Fatal("a failed lookup must be reported to the caller")
	}
	// No server needs an app: the store is not even read.
	g := newFake(t, nil)
	if _, err := checker(g).Check(context.Background(), user, []string{"utils"}); err != nil || g.calls != 0 {
		t.Fatalf("utils only: err = %v, store reads = %d", err, g.calls)
	}
}

func TestGapChatError(t *testing.T) {
	g := Gap{App: credentials.App{ID: "firefly", Name: "Firefly III"}, Server: "firefly-user", State: credentials.StateNotConnected}
	ce := g.ChatError("the firefly agent")
	if ce.GetCode() != harnessv1.ChatErrorCode_CHAT_ERROR_CODE_NOT_CONNECTED || ce.GetAppId() != "firefly" || ce.GetServerId() != "firefly-user" ||
		ce.GetConnectUrl() != "/profile/apps?connect=firefly" || ce.GetMessage() != "Connect Firefly III to let the firefly agent use your account." {
		t.Fatalf("error = %v", ce)
	}
	g.State = credentials.StateExpired
	if got := g.ChatError("this chat"); !strings.HasPrefix(got.GetMessage(), "Reconnect Firefly III") || got.GetCode() != harnessv1.ChatErrorCode_CHAT_ERROR_CODE_NOT_CONNECTED {
		t.Fatalf("expired error = %v", got)
	}
}
