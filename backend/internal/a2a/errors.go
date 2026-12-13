package a2a

import (
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/a2aproject/a2a-go/v2/a2a"
	harnessv1 "github.com/mirceanton/a2a-harness/backend/gen/harness/v1"
)

// ErrAlreadyDecided means the task is already terminal, so a decision arrived too late
// (Kagent answers -32004 UNSUPPORTED_OPERATION; S3). Expiry jobs racing a user treat it as success.
var ErrAlreadyDecided = errors.New("a2a: task already finished")

// IsAlreadyDecided reports whether err is Kagent refusing input for a terminal task.
func IsAlreadyDecided(err error) bool {
	if errors.Is(err, ErrAlreadyDecided) {
		return true
	}
	return errors.Is(err, a2a.ErrUnsupportedOperation) && strings.Contains(err.Error(), "terminal state")
}

var (
	// A budget refusal is the gateway's rate-limit service speaking: its response carries the x-ratelimit-* headers
	// or says so in the body. A provider's own 429 is throttling, not the user's allowance.
	budgetText       = regexp.MustCompile(`(?i)budget[_ ](reached|exceeded)|token budget`)
	rateLimitedText  = regexp.MustCompile(`(?i)\b429\b|too many requests|rate[ _-]?limit`)
	expiredText      = regexp.MustCompile(`(?i)\b401\b|unauthori[sz]ed|token (is )?expired|invalid[_ ]token|\bjwt\b.{0,40}\b(expired|invalid)\b|\b(expired|invalid)\b.{0,40}\bjwt\b`)
	forbiddenText    = regexp.MustCompile(`(?i)\b403\b|forbidden`)
	notConnectedText = regexp.MustCompile(`not_connected`)
	// serverField finds the app id in the credential service's JSON body (S6): {"error":"not_connected","server":"x",...}
	serverField  = regexp.MustCompile(`\\?"server\\?"\s*:\s*\\?"([^"\\]+)`)
	connectParam = regexp.MustCompile(`connect=([A-Za-z0-9._-]+)`)
)

// IsBudgetLimit reports whether a 429 is the gateway's per-user token budget, deciding by the body first.
//
// The gateway stamps advisory x-ratelimit-limit/-remaining/-reset headers on every response while the limiter is
// deployed, allowed checks and a provider's own 429 included, so the headers alone prove nothing. A body that names
// the budget is the limiter (home-ops rewrites its denial into {"error":{"code":"budget_reached",...}}); any other
// non-empty body is the provider throttling. Only a bare, empty-bodied 429 is judged by the headers, and then only
// x-ratelimit-remaining at zero counts: an advisory header on a throttled request still shows allowance left.
func IsBudgetLimit(header http.Header, body string) bool {
	if body = strings.TrimSpace(body); body != "" {
		return budgetText.MatchString(body)
	}
	remaining, err := strconv.Atoi(strings.TrimSpace(header.Get("X-Ratelimit-Remaining")))
	return err == nil && remaining <= 0
}

// ChatErrorFromError maps a transport or protocol failure to the chat's error event.
func ChatErrorFromError(err error) *harnessv1.ChatError {
	if err == nil {
		return nil
	}
	var status *StatusError
	switch {
	case errors.As(err, &status) && status.Status == http.StatusTooManyRequests:
		if IsBudgetLimit(status.Header, status.Body) {
			return &harnessv1.ChatError{Code: harnessv1.ChatErrorCode_CHAT_ERROR_CODE_BUDGET_REACHED, Message: "Budget reached"}
		}
		return &harnessv1.ChatError{Code: harnessv1.ChatErrorCode_CHAT_ERROR_CODE_RATE_LIMITED, Message: "The model is rate limited right now. Try again in a moment."}
	case errors.Is(err, ErrNoToken):
		return &harnessv1.ChatError{Code: harnessv1.ChatErrorCode_CHAT_ERROR_CODE_SESSION_EXPIRED, Message: "Your session expired. Sign in again."}
	case errors.Is(err, a2a.ErrUnauthenticated):
		return &harnessv1.ChatError{Code: harnessv1.ChatErrorCode_CHAT_ERROR_CODE_SESSION_EXPIRED, Message: "Your session expired. Send the message again."}
	case errors.Is(err, a2a.ErrUnauthorized):
		return &harnessv1.ChatError{Code: harnessv1.ChatErrorCode_CHAT_ERROR_CODE_OTHER, Message: "You don't have access to this agent"}
	}
	return classifyText(err.Error())
}

// classifyText recognises the failures that reach the chat only as agent error text (Kagent agents report model
// refusals as the provider client's message): an MCP call refused because the user has not connected an app (S6), a
// spent budget (the limiter's body names it), throttling, and a user token that expired mid-turn.
func classifyText(text string) *harnessv1.ChatError {
	switch {
	case notConnectedText.MatchString(text):
		return &harnessv1.ChatError{Code: harnessv1.ChatErrorCode_CHAT_ERROR_CODE_NOT_CONNECTED, Message: text, AppId: appID(text), ServerId: serverID(text)}
	case budgetText.MatchString(text):
		return &harnessv1.ChatError{Code: harnessv1.ChatErrorCode_CHAT_ERROR_CODE_BUDGET_REACHED, Message: "Budget reached"}
	case rateLimitedText.MatchString(text):
		return &harnessv1.ChatError{Code: harnessv1.ChatErrorCode_CHAT_ERROR_CODE_RATE_LIMITED, Message: "The model is rate limited right now. Try again in a moment."}
	case expiredText.MatchString(text):
		return &harnessv1.ChatError{Code: harnessv1.ChatErrorCode_CHAT_ERROR_CODE_SESSION_EXPIRED, Message: "Your session expired during the turn. Send the message again."}
	case forbiddenText.MatchString(text):
		return &harnessv1.ChatError{Code: harnessv1.ChatErrorCode_CHAT_ERROR_CODE_NOT_ALLOWED, Message: "You don't have access to what this agent needs (its model or a tool)."}
	}
	return &harnessv1.ChatError{Code: harnessv1.ChatErrorCode_CHAT_ERROR_CODE_OTHER, Message: text}
}

// serverID is the MCP server the credential service names in its body, when it does.
func serverID(text string) string {
	if m := serverField.FindStringSubmatch(text); m != nil {
		return m[1]
	}
	return ""
}

func appID(text string) string {
	if m := serverField.FindStringSubmatch(text); m != nil {
		return m[1]
	}
	if m := connectParam.FindStringSubmatch(text); m != nil {
		return m[1]
	}
	return ""
}
