package a2a

import (
	"testing"

	"github.com/a2aproject/a2a-go/v2/a2a"
	harnessv1 "github.com/mirceanton/a2a-harness/backend/gen/harness/v1"
)

func agentFailure(code, server string) a2a.Event {
	msg := a2a.NewMessage(a2a.MessageRoleAgent, a2a.NewTextPart("text of "+code),
		a2a.NewDataPart(map[string]any{"error": map[string]any{"code": code, "message": "text of " + code, "server": server, "connect_url": "https://h/connect?" + server}}))
	return &a2a.TaskStatusUpdateEvent{TaskID: "t", ContextID: "c", Status: a2a.TaskStatus{State: a2a.TaskStateFailed, Message: msg},
		Metadata: map[string]any{ErrorsMetadataKey: []any{map[string]any{"code": code, "message": "text of " + code, "server": server}}}}
}

func errorsOf(events []*harnessv1.ChatEvent) []*harnessv1.ChatError {
	var out []*harnessv1.ChatError
	for _, e := range events {
		if ce := e.GetError(); ce != nil {
			out = append(out, ce)
		}
	}
	return out
}

func TestGenericAgentErrorsMapToChatErrors(t *testing.T) {
	for _, tc := range []struct {
		code string
		want harnessv1.ChatErrorCode
		app  string
		url  string
	}{
		{"not_connected", harnessv1.ChatErrorCode_CHAT_ERROR_CODE_NOT_CONNECTED, "gh", "https://h/connect?gh"},
		{"upstream_unauthorized", harnessv1.ChatErrorCode_CHAT_ERROR_CODE_UPSTREAM_UNAUTHORIZED, "gh", ""},
		{"model_not_allowed", harnessv1.ChatErrorCode_CHAT_ERROR_CODE_NOT_ALLOWED, "", ""},
		{"mcp_server_not_allowed", harnessv1.ChatErrorCode_CHAT_ERROR_CODE_NOT_ALLOWED, "", ""},
		{"budget_reached", harnessv1.ChatErrorCode_CHAT_ERROR_CODE_BUDGET_REACHED, "", ""},
		{"session_expired", harnessv1.ChatErrorCode_CHAT_ERROR_CODE_SESSION_EXPIRED, "", ""},
		{"model_rate_limited", harnessv1.ChatErrorCode_CHAT_ERROR_CODE_RATE_LIMITED, "", ""},
		{"token_exchange_failed", harnessv1.ChatErrorCode_CHAT_ERROR_CODE_OTHER, "", ""},
		{"attachment_unsupported", harnessv1.ChatErrorCode_CHAT_ERROR_CODE_OTHER, "", ""},
	} {
		n := NewNormalizer("", "")
		var errs []*harnessv1.ChatError
		for _, ev := range []a2a.Event{&a2a.Task{ID: "t", ContextID: "c", Status: a2a.TaskStatus{State: a2a.TaskStateSubmitted}}, agentFailure(tc.code, "gh")} {
			errs = append(errs, errorsOf(n.Normalize(ev).Events)...)
		}
		if len(errs) != 1 { // message part and metadata carry the same error: reported once
			t.Fatalf("%s: errors = %v", tc.code, errs)
		}
		got := errs[0]
		wantApp := tc.app
		if tc.code == "model_not_allowed" || tc.code == "mcp_server_not_allowed" || tc.code == "token_exchange_failed" || tc.code == "attachment_unsupported" {
			wantApp = ""
		}
		if got.Code != tc.want || got.AppId != wantApp || got.ServerId != wantApp || got.ConnectUrl != tc.url || got.Message != "text of "+tc.code {
			t.Fatalf("%s: error = %v", tc.code, got)
		}
	}
}

func TestMidTurnToolErrorsOnACompletedTurnAreReported(t *testing.T) {
	n := NewNormalizer("", "")
	done := &a2a.TaskStatusUpdateEvent{TaskID: "t", ContextID: "c", Status: a2a.TaskStatus{State: a2a.TaskStateCompleted},
		Metadata: map[string]any{ErrorsMetadataKey: []any{map[string]any{"code": "upstream_unauthorized", "message": "gh: the gateway rejected the user's token", "server": "gh"}}}}
	var errs []*harnessv1.ChatError
	for _, ev := range []a2a.Event{&a2a.Task{ID: "t", ContextID: "c", Status: a2a.TaskStatus{State: a2a.TaskStateWorking}}, done, done} {
		errs = append(errs, errorsOf(n.Normalize(ev).Events)...)
	}
	if len(errs) != 1 || errs[0].Code != harnessv1.ChatErrorCode_CHAT_ERROR_CODE_UPSTREAM_UNAUTHORIZED || errs[0].AppId != "gh" {
		t.Fatalf("errors = %v", errs)
	}
}

func TestFailedTurnsWithoutStructuredErrorsKeepTheTextMapping(t *testing.T) {
	n := NewNormalizer("", "")
	failed := &a2a.TaskStatusUpdateEvent{TaskID: "t", ContextID: "c", Status: a2a.TaskStatus{State: a2a.TaskStateFailed,
		Message: a2a.NewMessage(a2a.MessageRoleAgent, a2a.NewTextPart("boom"))}}
	errs := errorsOf(n.Normalize(failed).Events)
	if len(errs) != 1 || errs[0].Code != harnessv1.ChatErrorCode_CHAT_ERROR_CODE_OTHER || errs[0].Message != "boom" {
		t.Fatalf("errors = %v", errs)
	}
}
