package notify

import (
	"context"
	"encoding/base64"
	"io"
	"mime"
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
		if got := s.routes(tt.event, []string{"ntfy"}); !reflect.DeepEqual(got, tt.want) {
			t.Errorf("%s: %v", tt.event, got)
		}
	}
	defaults := Settings{}
	both := []string{"ntfy", "pushover"}
	if len(defaults.routes(ApprovalNeededEvent, both)) != 2 || len(defaults.routes(RunFailedEvent, []string{"pushover"})) != 1 || len(defaults.routes(RunFinishedEvent, both)) != 0 || len(defaults.routes(RunFailedEvent, nil)) != 0 {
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
func TestQuietHoursDST(t *testing.T) {
	for _, tt := range []struct{ name, start, end, now, want string }{
		// Fall back: 01:30 occurs twice; now is in the second (EST) occurrence, so quiet ends at the second 01:30.
		{"ambiguous end", "22:00", "01:30", "2026-11-01T06:15:00Z", "2026-11-01T06:30:00Z"},
		// Spring forward: 02:30 does not exist; quiet ends at that wall-clock reading after the jump (03:30 EDT).
		{"nonexistent end", "01:00", "02:30", "2026-03-08T06:30:00Z", "2026-03-08T07:30:00Z"},
		{"nonexistent end before jump", "01:00", "02:30", "2026-03-08T06:00:00Z", "2026-03-08T07:30:00Z"},
	} {
		q := QuietHours{Enabled: true, Start: tt.start, End: tt.end, TimeZone: "America/New_York"}
		now, _ := time.Parse(time.RFC3339, tt.now)
		got, err := q.quietUntil(now)
		if err != nil {
			t.Fatal(err)
		}
		want, _ := time.Parse(time.RFC3339, tt.want)
		if !got.Equal(want) || !got.After(now) {
			t.Errorf("%s: got %s want %s", tt.name, got.UTC(), want)
		}
	}
	// An empty window (start == end) never defers.
	q := QuietHours{Enabled: true, Start: "02:00", End: "02:00", TimeZone: "UTC"}
	if got, err := q.quietUntil(time.Date(2026, 1, 1, 2, 0, 0, 0, time.UTC)); err != nil || !got.IsZero() {
		t.Fatalf("%s %v", got, err)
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

func TestNtfyHeaderSafety(t *testing.T) {
	var got http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { got = r.Header.Clone() }))
	defer srv.Close()
	n := Ntfy{Server: srv.URL}
	msg := Message{Title: "Run failed\r\nX-Injected: yes\x00", Tags: []string{"warning", "🔥"}, Body: "body"}
	if err := n.Send(context.Background(), Recipient{Topic: "topic"}, msg); err != nil {
		t.Fatal(err)
	}
	if want := "Run failed X-Injected: yes"; got.Get("Title") != want {
		t.Errorf("Title=%q want %q", got.Get("Title"), want)
	}
	if got.Get("X-Injected") != "" {
		t.Error("header injected")
	}
	if want := "warning," + mime.BEncoding.Encode("utf-8", "🔥"); got.Get("Tags") != want {
		t.Errorf("Tags=%q want %q", got.Get("Tags"), want)
	}
	msg = Message{Title: "Äpfel", Body: "body"}
	if err := n.Send(context.Background(), Recipient{Topic: "topic"}, msg); err != nil {
		t.Fatal(err)
	}
	if want := mime.BEncoding.Encode("utf-8", "Äpfel"); got.Get("Title") != want {
		t.Errorf("Title=%q want %q", got.Get("Title"), want)
	}
}
func TestNtfyRejectsUnsafeLinks(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("request must not be sent")
	}))
	defer srv.Close()
	n := Ntfy{Server: srv.URL}
	for _, m := range []Message{
		{ClickURL: "javascript:alert(1)"},
		{ClickURL: "https://user:pass@app.example/"},
		{ClickURL: "https://app.example/\r\nX-Injected: yes"},
		{Actions: []Action{{Label: "Approve", URL: "javascript:alert(1)"}}},
		{Actions: []Action{{Label: "a,b", URL: "https://app.example/"}}},
		{Actions: []Action{{Label: "ok", URL: "https://app.example/?a=1,2"}}},
		{Actions: []Action{{Label: "", URL: "https://app.example/"}}},
	} {
		if err := n.Send(context.Background(), Recipient{Topic: "topic"}, m); err == nil {
			t.Errorf("accepted %+v", m)
		}
	}
}
func TestNtfyAuthAndValidation(t *testing.T) {
	var auth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { auth = r.Header.Get("Authorization") }))
	defer srv.Close()
	n := Ntfy{Server: srv.URL, Username: "u", Password: "p"}
	if err := n.Send(context.Background(), Recipient{Topic: "topic"}, Message{Body: "b"}); err != nil {
		t.Fatal(err)
	}
	if want := "Basic " + base64.StdEncoding.EncodeToString([]byte("u:p")); auth != want {
		t.Errorf("auth=%q want %q", auth, want)
	}
	n.Token = "t"
	if err := n.Send(context.Background(), Recipient{Topic: "topic"}, Message{Body: "b"}); err != nil || auth != "Bearer t" {
		t.Fatalf("%q %v", auth, err)
	}
	if err := n.Send(context.Background(), Recipient{Topic: "../other"}, Message{}); err == nil {
		t.Error("invalid topic accepted")
	}
	if err := (&Ntfy{Server: "ftp://ntfy.example"}).Send(context.Background(), Recipient{Topic: "topic"}, Message{}); err == nil {
		t.Error("invalid server accepted")
	}
}
