package notify

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func pushoverServer(t *testing.T, status int, body string, got *url.Values) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.Header.Get("Content-Type") != "application/x-www-form-urlencoded" {
			t.Errorf("request %s %s", r.Method, r.Header.Get("Content-Type"))
		}
		if got != nil {
			_ = r.ParseForm()
			*got = r.PostForm
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestPushoverRequest(t *testing.T) {
	for _, tt := range []struct {
		name     string
		priority int
		want     string
	}{{"high", 4, "1"}, {"normal", 0, "0"}, {"never emergency", 5, "1"}} {
		var form url.Values
		srv := pushoverServer(t, 200, `{"status":1,"request":"x"}`, &form)
		p := Pushover{URL: srv.URL, Token: "app-token"}
		err := p.Send(context.Background(), Recipient{PushoverKey: "user-key"}, Message{Title: "Approval needed", Body: "Deploy?", Priority: tt.priority, ClickURL: "https://app.test/inbox?approval=1"})
		if err != nil {
			t.Fatal(err)
		}
		want := map[string]string{"token": "app-token", "user": "user-key", "title": "Approval needed", "message": "Deploy?", "url": "https://app.test/inbox?approval=1", "url_title": "Open in app", "priority": tt.want}
		for k, v := range want {
			if form.Get(k) != v {
				t.Errorf("%s: %s=%q want %q", tt.name, k, form.Get(k), v)
			}
		}
		if form.Has("html") {
			t.Error("html must be off by default")
		}
	}
}

func TestPushoverLimitsAndFallbacks(t *testing.T) {
	var form url.Values
	srv := pushoverServer(t, 200, `{"status":1}`, &form)
	p := Pushover{URL: srv.URL, Token: "t"}
	if err := p.Send(context.Background(), Recipient{PushoverKey: "k"}, Message{Title: "only title"}); err != nil {
		t.Fatal(err)
	}
	if form.Get("message") != "only title" || form.Has("url") {
		t.Errorf("%v", form)
	}
	if err := p.Send(context.Background(), Recipient{PushoverKey: "k"}, Message{Body: strings.Repeat("é", 2000)}); err != nil {
		t.Fatal(err)
	}
	if n := len([]rune(form.Get("message"))); n != pushoverMessageMax {
		t.Errorf("message length %d", n)
	}
	for _, link := range []string{"javascript:alert(1)", "https://u:p@app.test/"} {
		err := p.Send(context.Background(), Recipient{PushoverKey: "k"}, Message{Body: "b", ClickURL: link})
		var perm *PermanentError
		if !errors.As(err, &perm) {
			t.Errorf("link %q: %v", link, err)
		}
	}
	var perm *PermanentError
	if err := p.Send(context.Background(), Recipient{}, Message{Body: "b"}); !errors.As(err, &perm) {
		t.Errorf("missing key: %v", err)
	}
}

func TestPushoverErrors(t *testing.T) {
	for _, tt := range []struct {
		name      string
		status    int
		body      string
		permanent bool
		contains  string
	}{
		{"invalid user", 400, `{"status":0,"errors":["invalid user secret-user"]}`, true, "HTTP 400"},
		{"bad token", 400, `{"status":0,"errors":["invalid token secret-token"]}`, true, "HTTP 400"},
		{"2xx without status", 200, `{"status":0}`, true, "HTTP 200"},
		{"2xx not json", 200, `ok`, true, "HTTP 200"},
		{"rate limited", 429, `{"status":0,"errors":["monthly limit"]}`, false, "429"},
		{"server error", 500, ``, false, "500"},
		{"unavailable", 503, `{"status":0}`, false, "503"},
	} {
		srv := pushoverServer(t, tt.status, tt.body, nil)
		p := Pushover{URL: srv.URL, Token: "secret-token"}
		err := p.Send(context.Background(), Recipient{PushoverKey: "secret-user"}, Message{Body: "b"})
		var perm *PermanentError
		if err == nil || errors.As(err, &perm) != tt.permanent || !strings.Contains(err.Error(), tt.contains) {
			t.Errorf("%s: %v", tt.name, err)
		}
		if err != nil && (strings.Contains(err.Error(), "secret-token") || strings.Contains(err.Error(), "secret-user")) {
			t.Errorf("%s: error leaks credentials: %v", tt.name, err)
		}
	}
	// Network failure is transient and does not leak credentials.
	srv := httptest.NewServer(http.NotFoundHandler())
	srv.Close()
	err := (&Pushover{URL: srv.URL, Token: "secret-token"}).Send(context.Background(), Recipient{PushoverKey: "secret-user"}, Message{Body: "b"})
	var perm *PermanentError
	if err == nil || errors.As(err, &perm) {
		t.Errorf("network error: %v", err)
	}
}

func TestPushoverCredentialRule(t *testing.T) {
	ch := func(enabled bool, key, token string) Settings {
		return Settings{Channels: map[string]ChannelSettings{"pushover": {Enabled: enabled, Destination: key, Token: token}}}
	}
	for _, tt := range []struct {
		name         string
		s            Settings
		app          string // operator fallback application token
		admin, forAl bool
		wantKey      string
		wantToken    string
	}{
		{"own key and token, no fallback", ch(true, "own", "mine"), "", false, false, "own", "mine"},
		{"own token beats the fallback", ch(true, "own", "mine"), "app", true, true, "own", "mine"},
		{"own key without token uses the fallback", ch(true, "own", ""), "app", false, false, "own", "app"},
		{"own key without token, no fallback", ch(true, "own", ""), "", false, false, "own", ""},
		{"admin, no settings, with fallback", Settings{}, "app", true, false, "default", "app"},
		{"admin, no settings, no fallback", Settings{}, "", true, true, "", ""},
		{"non-admin, no settings", Settings{}, "app", false, false, "", ""},
		{"non-admin, default for all", Settings{}, "app", false, true, "default", "app"},
		{"non-admin, enabled without key", ch(true, "", "mine"), "app", false, false, "", ""},
		{"admin, enabled without key", ch(true, "", ""), "app", true, false, "default", "app"},
		{"disabled channel", ch(false, "own", "mine"), "app", true, true, "", ""},
	} {
		key, token := tt.s.pushoverCredentials(tt.app, "default", tt.admin, tt.forAl)
		if key != tt.wantKey || token != tt.wantToken {
			t.Errorf("%s: got %q/%q want %q/%q", tt.name, key, token, tt.wantKey, tt.wantToken)
		}
	}
}

func TestPushoverUserTokenOverridesFallback(t *testing.T) {
	var form url.Values
	srv := pushoverServer(t, 200, `{"status":1}`, &form)
	p := Pushover{URL: srv.URL, Token: "fallback"}
	if err := p.Send(context.Background(), Recipient{PushoverKey: "k", PushoverToken: "mine"}, Message{Body: "b"}); err != nil || form.Get("token") != "mine" {
		t.Fatalf("own token: %v %q", err, form.Get("token"))
	}
	if err := p.Send(context.Background(), Recipient{PushoverKey: "k"}, Message{Body: "b"}); err != nil || form.Get("token") != "fallback" {
		t.Fatalf("fallback: %v %q", err, form.Get("token"))
	}
	err := (&Pushover{URL: srv.URL}).Send(context.Background(), Recipient{PushoverKey: "k"}, Message{Body: "b"})
	var perm *PermanentError
	if !errors.As(err, &perm) {
		t.Fatalf("no application token must be permanent: %v", err)
	}
}

func TestPushoverRoutingDefaults(t *testing.T) {
	s := Settings{}
	if got := s.routes(ApprovalNeededEvent, []string{"pushover"}); len(got) != 1 || got[0] != "pushover" {
		t.Errorf("approval: %v", got)
	}
	if got := s.routes(RunFailedEvent, []string{"ntfy", "pushover"}); len(got) != 2 {
		t.Errorf("failed with both: %v", got)
	}
	if got := s.routes(RunFinishedEvent, []string{"pushover"}); len(got) != 0 {
		t.Errorf("finished: %v", got)
	}
	explicit := Settings{Channels: map[string]ChannelSettings{"pushover": {Enabled: true}}, Matrix: map[Event][]string{RunFinishedEvent: {"pushover"}}}
	if got := explicit.routes(RunFinishedEvent, nil); len(got) != 1 {
		t.Errorf("explicit: %v", got)
	}
}
