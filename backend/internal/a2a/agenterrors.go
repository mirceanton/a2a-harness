package a2a

import (
	"fmt"

	"github.com/a2aproject/a2a-go/v2/a2a"
	harnessv1 "github.com/mirceanton/a2a-harness/backend/gen/harness/v1"
)

// ErrorsMetadataKey is the metadata key on the generic agent's final status update listing every structured
// error seen during the turn (agents/generic/README.md). A failed turn also carries the first one as a data part
// `{"error": {...}}` in the status message.
const ErrorsMetadataKey = "harness.mirceanton.com/errors"

// agentErrors reads the structured errors of the generic agent from a failed status message.
func agentErrors(parts a2a.ContentParts) []*harnessv1.ChatError {
	var out []*harnessv1.ChatError
	for _, p := range parts {
		data, ok := p.Data().(map[string]any)
		if !ok {
			continue
		}
		if e, ok := data["error"].(map[string]any); ok {
			if ce := chatErrorFromAgent(e); ce != nil {
				out = append(out, ce)
			}
		}
	}
	return out
}

// metadataErrors reads the list under ErrorsMetadataKey.
func metadataErrors(meta map[string]any) []*harnessv1.ChatError {
	list, _ := meta[ErrorsMetadataKey].([]any)
	var out []*harnessv1.ChatError
	for _, item := range list {
		if e, ok := item.(map[string]any); ok {
			if ce := chatErrorFromAgent(e); ce != nil {
				out = append(out, ce)
			}
		}
	}
	return out
}

// chatErrorFromAgent maps one {code, message, server?, connect_url?} object to the chat's error event.
// Codes without a dedicated chat error (token exchange, upstream_forbidden, ...) become OTHER with the agent's
// message, which is written for the user.
func chatErrorFromAgent(e map[string]any) *harnessv1.ChatError {
	code, _ := e["code"].(string)
	if code == "" {
		return nil
	}
	message, _ := e["message"].(string)
	server, _ := e["server"].(string)
	connect, _ := e["connect_url"].(string)
	ce := &harnessv1.ChatError{Message: message}
	switch code {
	case "budget_reached":
		ce.Code = harnessv1.ChatErrorCode_CHAT_ERROR_CODE_BUDGET_REACHED
		if message == "" {
			ce.Message = "Budget reached"
		}
	case "session_expired":
		ce.Code = harnessv1.ChatErrorCode_CHAT_ERROR_CODE_SESSION_EXPIRED
		if message == "" {
			ce.Message = "Your session expired during the turn. Send the message again."
		}
	case "model_rate_limited":
		ce.Code = harnessv1.ChatErrorCode_CHAT_ERROR_CODE_RATE_LIMITED
		if message == "" {
			ce.Message = "The model is rate limited right now. Try again in a moment."
		}
	case "not_connected":
		ce.Code, ce.AppId, ce.ServerId, ce.ConnectUrl = harnessv1.ChatErrorCode_CHAT_ERROR_CODE_NOT_CONNECTED, server, server, connect
	case "upstream_unauthorized":
		ce.Code, ce.AppId, ce.ServerId = harnessv1.ChatErrorCode_CHAT_ERROR_CODE_UPSTREAM_UNAUTHORIZED, server, server
	case "model_not_allowed", "mcp_server_not_allowed":
		ce.Code = harnessv1.ChatErrorCode_CHAT_ERROR_CODE_NOT_ALLOWED
	default:
		ce.Code = harnessv1.ChatErrorCode_CHAT_ERROR_CODE_OTHER
		if message == "" {
			ce.Message = fmt.Sprintf("The agent refused the turn (%s)", code)
		}
	}
	return ce
}

// emitAgentErrors emits each error once per task, however many carriers (message part, metadata) repeat it.
func (n *Normalizer) emitAgentErrors(u *Update, errs []*harnessv1.ChatError) {
	for _, ce := range errs {
		key := "agent-error|" + n.taskID + "|" + ce.GetCode().String() + "|" + ce.GetAppId()
		if n.pauses[key] {
			continue
		}
		n.pauses[key] = true
		n.emit(u, func(e *harnessv1.ChatEvent) { e.Event = &harnessv1.ChatEvent_Error{Error: ce} })
	}
}
