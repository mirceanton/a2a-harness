package notify

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"
)

func TestRouting(t *testing.T) {
	s := Settings{Channels: map[string]ChannelSettings{"ntfy": {Enabled: true, Destination: "mine"}, "email": {Enabled: false}}, Matrix: map[Event][]string{RunFinishedEvent: {"ntfy", "email"}}}
	for _, tt := range []struct {
		event Event
		want  []string
	}{{ApprovalNeededEvent, nil}, {RunFinishedEvent, []string{"ntfy"}}, {RunFailedEvent, nil}} {
		if got := s.routes(tt.event, s.topic("fallback")); !reflect.DeepEqual(got, tt.want) {
			t.Errorf("%s: %v", tt.event, got)
		}
	}
	defaults := Settings{}
	if len(defaults.routes(ApprovalNeededEvent, "topic")) != 1 || len(defaults.routes(RunFailedEvent, "topic")) != 1 || len(defaults.routes(RunFinishedEvent, "topic")) != 0 || len(defaults.routes(RunFailedEvent, "")) != 0 {
		t.Fatal("incorrect defaults")
	}
}
func TestQuietHours(t *testing.T) {
	q := QuietHours{Enabled: true, Start: "22:00", End: "07:00", TimeZone: "America/New_York"}
	for _, tt := range []struct{ now, want string }{{"2026-01-02T03:00:00Z", "2026-01-02T12:00:00Z"}, {"2026-01-02T11:00:00Z", "2026-01-02T12:00:00Z"}, {"2026-01-02T17:00:00Z", ""}, {"2026-07-02T03:00:00Z", "2026-07-02T11:00:00Z"}} {
		now, _ := time.Parse(time.RFC3339, tt.now)
		got, err := q.quietUntil(now)
		if err != nil {
			t.Fatal(err)
		}
		if tt.want == "" {
			if !got.IsZero() {
				t.Fatal(got)
			}
			continue
		}
		want, _ := time.Parse(time.RFC3339, tt.want)
		if !got.Equal(want) {
			t.Errorf("got %s want %s", got, want)
		}
	}
}
func TestNtfy(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/topic" {
			t.Errorf("request %s %s", r.Method, r.URL.Path)
		}
		for k, v := range map[string]string{"Title": "Hello", "Priority": "4", "Tags": "warning,robot", "Click": "https://app.test/chat", "Actions": "view, Approve, https://app.test/inbox; view, Reject, https://app.test/inbox", "Authorization": "Bearer secret"} {
			if got := r.Header.Get(k); got != v {
				t.Errorf("%s=%q", k, got)
			}
		}
		b, _ := io.ReadAll(r.Body)
		if string(b) != "body" {
			t.Errorf("body %q", b)
		}
	}))
	defer srv.Close()
	n := Ntfy{Server: srv.URL, Token: "secret"}
	err := n.Send(context.Background(), Recipient{Topic: "topic"}, Message{Title: "Hello", Body: "body", Priority: 4, Tags: []string{"warning", "robot"}, ClickURL: "https://app.test/chat", Actions: []Action{{"Approve", "https://app.test/inbox"}, {"Reject", "https://app.test/inbox"}}})
	if err != nil {
		t.Fatal(err)
	}
}
