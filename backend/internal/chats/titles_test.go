package chats

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	harnessv1 "github.com/mirceanton/a2a-harness/backend/gen/harness/v1"
)

func TestTitleGateway(t *testing.T) {
	t.Setenv("HARNESS_TITLE_MODEL", " ")
	t.Setenv("HARNESS_GATEWAY_LLM_URL", "")
	if g, err := loadTitleGenerator(); err != nil || g != nil {
		t.Fatalf("disabled: %v %v", g, err)
	}
	t.Setenv("HARNESS_TITLE_MODEL", " small ")
	for _, invalid := range []string{"", "http://insecure/v1", "https://user:pass@gateway/v1"} {
		t.Setenv("HARNESS_GATEWAY_LLM_URL", invalid)
		if g, err := loadTitleGenerator(); err == nil || g != nil {
			t.Fatalf("accepted %q", invalid)
		}
	}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer caller" {
			t.Errorf("unexpected gateway request")
		}
		var req struct {
			Model    string
			Messages []struct{ Role, Content string }
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Model != "small" || len(req.Messages) != 2 || req.Messages[1].Role != "user" {
			t.Errorf("unexpected request: %+v", req)
			return
		}
		switch req.Messages[1].Content {
		case "check the nodes":
			_, _ = fmt.Fprint(w, `{"choices":[{"message":{"content":"Node Health"}}]}`)
		case "denied":
			http.Error(w, "private upstream detail", http.StatusForbidden)
		default:
			_, _ = fmt.Fprint(w, `{"choices":[]}`)
		}
	}))
	defer srv.Close()
	t.Setenv("HARNESS_GATEWAY_LLM_URL", srv.URL+"/v1/")
	g, err := loadTitleGenerator()
	if err != nil {
		t.Fatal(err)
	}
	g.(*gatewayTitles).client.Transport = srv.Client().Transport
	if got, err := g.GenerateTitle(t.Context(), "check the nodes", "caller"); err != nil || got != "Node Health" {
		t.Fatalf("title = %q, %v", got, err)
	}
	for _, input := range []string{"denied", "empty"} {
		if _, err := g.GenerateTitle(t.Context(), input, "caller"); err == nil || strings.Contains(err.Error(), "private") {
			t.Fatalf("unexpected error: %v", err)
		}
	}
}

type titleFunc func(context.Context, string, string) (string, error)

func (f titleFunc) GenerateTitle(ctx context.Context, text, token string) (string, error) {
	return f(ctx, text, token)
}

func TestBackgroundTitles(t *testing.T) {
	for _, scenario := range []string{"success", "failure", "manual", "same-value rename"} {
		t.Run(scenario, func(t *testing.T) {
			e := newEnv(t, nil)
			owner := e.db.user(t, "alice")
			chat := e.create(owner, agentOf("cluster-doctor"))
			const fallback = "check the nodes"
			release := make(chan struct{})
			started := make(chan string, 2)
			model := titleFunc(func(ctx context.Context, text, token string) (string, error) {
				started <- text + ":" + token
				select {
				case <-release:
				case <-ctx.Done():
					return "", ctx.Err()
				}
				if scenario == "failure" {
					return "", errors.New("unavailable")
				}
				return " “Node\n Health” ", nil
			})
			titles := newTitles(t.Context(), e.db.q, model, slog.New(slog.DiscardHandler), e.svc.cfg.Identity)
			e.svc.cfg.AutoTitles = titles
			if _, err := e.send(owner, chat, "@cluster-doctor "+fallback); err != nil {
				t.Fatal(err)
			}
			select {
			case got := <-started:
				if got != fallback+":user-token" {
					t.Fatal(got)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("title request never started")
			}
			e.finished(chat)
			snapshot := e.get(owner, chat)
			if snapshot.Chat.Title != fallback {
				t.Fatal(snapshot.Chat.Title)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			stream := e.open(ctx, owner, chat, snapshot.LastEventId)
			if first := <-stream; first.resp.GetTitle() != fallback {
				t.Fatalf("opening title: %v", first)
			}
			want := fallback
			switch scenario {
			case "success":
				want = "Node Health"
			case "manual", "same-value rename":
				if scenario == "manual" {
					want = "My own title"
				}
				if _, err := e.client.RenameChat(as(ctx, owner, &harnessv1.RenameChatRequest{ChatId: chat, Title: want})); err != nil {
					t.Fatal(err)
				}
			}
			close(release)
			eventually(t, "title job finished", func() bool { return len(titles.slots) == 0 })
			if want != fallback {
				if update := <-stream; update.resp.GetTitle() != want {
					t.Fatalf("live title: %v", update)
				}
			}
			list, err := e.client.ListChats(as(ctx, owner, &harnessv1.ListChatsRequest{}))
			if err != nil || len(list.Groups) != 1 || list.Groups[0].Chats[0].Title != want {
				t.Fatalf("history: %v %v, want %q", list, err, want)
			}
			if _, err := e.send(owner, chat, "another turn"); err != nil {
				t.Fatal(err)
			}
			e.finished(chat)
			if len(started) != 0 || e.get(owner, chat).Chat.Title != want {
				t.Fatal("later turn triggered generation or changed title")
			}
			if e.titleManual(t, chat) != (scenario == "manual" || scenario == "same-value rename") {
				t.Fatal("incorrect manual marker after title generation")
			}
		})
	}
}

func TestRegenerateManualTitle(t *testing.T) {
	for _, scenario := range []string{"success", "failure", "concurrent rename"} {
		t.Run(scenario, func(t *testing.T) {
			e := newEnv(t, nil)
			owner := e.db.user(t, "alice")
			chat := e.create(owner, agentOf("cluster-doctor"))
			ctx := t.Context()
			rename := func(name string) {
				t.Helper()
				if _, err := e.client.RenameChat(as(ctx, owner, &harnessv1.RenameChatRequest{ChatId: chat, Title: name})); err != nil {
					t.Fatal(err)
				}
			}
			rename("Pinned")
			release := make(chan struct{})
			started := make(chan string, 2)
			model := titleFunc(func(ctx context.Context, text, token string) (string, error) {
				started <- text + ":" + token
				select {
				case <-release:
				case <-ctx.Done():
					return "", ctx.Err()
				}
				if scenario == "failure" {
					return "", errors.New("model unavailable")
				}
				return "Node Health", nil
			})
			titles := newTitles(ctx, e.db.q, model, slog.New(slog.DiscardHandler), e.svc.cfg.Identity)
			e.svc.cfg.AutoTitles = titles
			if _, err := e.send(owner, chat, "check the nodes"); err != nil {
				t.Fatal(err)
			}
			e.finished(chat)
			if len(titles.slots) != 0 {
				t.Fatal("manual title triggered automatic generation")
			}
			if _, err := e.client.RegenerateChatTitle(as(ctx, owner, &harnessv1.RegenerateChatTitleRequest{ChatId: chat})); err != nil {
				t.Fatal(err)
			}
			select {
			case got := <-started:
				if got != "check the nodes:user-token" || !e.titleManual(t, chat) {
					t.Fatalf("unexpected generation request or premature manual marker removal: %q", got)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("regeneration never started")
			}
			want, revision := "Node Health", int64(2)
			switch scenario {
			case "failure":
				want, revision = "Pinned", 1
			case "concurrent rename":
				want = "Newer manual title"
				rename(want)
			}
			close(release)
			eventually(t, "regeneration finished", func() bool { return len(titles.slots) == 0 })
			if got := e.get(owner, chat).Chat.Title; got != want || e.titleRevision(t, chat) != revision || e.titleManual(t, chat) != (scenario != "success") {
				t.Fatalf("unexpected title state: %q, revision %d, manual %v", got, e.titleRevision(t, chat), e.titleManual(t, chat))
			}
		})
	}
}
