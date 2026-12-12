package a2a

import (
	"errors"
	"net/http"
	"regexp"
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
	budgetText       = regexp.MustCompile(`(?i)\b429\b|too many requests|budget (reached|exceeded)|token budget`)
	notConnectedText = regexp.MustCompile(`not_connected`)
	// serverField finds the app id in the credential service's JSON body (S6): {"error":"not_connected","server":"x",...}
	serverField  = regexp.MustCompile(`\\?"server\\?"\s*:\s*\\?"([^"\\]+)`)
	connectParam = regexp.MustCompile(`connect=([A-Za-z0-9._-]+)`)
)

// ChatErrorFromError maps a transport or protocol failure to the chat's error event.
func ChatErrorFromError(err error) *harnessv1.ChatError {
	if err == nil {
		return nil
	}
	var status *StatusError
	switch {
	case errors.As(err, &status) && status.Status == http.StatusTooManyRequests:
		return &harnessv1.ChatError{Code: harnessv1.ChatErrorCode_CHAT_ERROR_CODE_BUDGET_REACHED, Message: "Budget reached"}
	case errors.Is(err, ErrNoToken):
		return &harnessv1.ChatError{Code: harnessv1.ChatErrorCode_CHAT_ERROR_CODE_OTHER, Message: "Not signed in"}
	case errors.Is(err, a2a.ErrUnauthenticated):
		return &harnessv1.ChatError{Code: harnessv1.ChatErrorCode_CHAT_ERROR_CODE_OTHER, Message: "The gateway rejected the sign-in"}
	case errors.Is(err, a2a.ErrUnauthorized):
		return &harnessv1.ChatError{Code: harnessv1.ChatErrorCode_CHAT_ERROR_CODE_OTHER, Message: "You don't have access to this agent"}
	}
	return classifyText(err.Error())
}

// classifyText recognises the failures that reach the chat only as agent error text: an MCP call refused
// because the user has not connected an app (S6), and model calls refused by a spent budget.
func classifyText(text string) *harnessv1.ChatError {
	switch {
	case notConnectedText.MatchString(text):
		return &harnessv1.ChatError{Code: harnessv1.ChatErrorCode_CHAT_ERROR_CODE_NOT_CONNECTED, Message: text, AppId: appID(text), ServerId: serverID(text)}
	case budgetText.MatchString(text):
		return &harnessv1.ChatError{Code: harnessv1.ChatErrorCode_CHAT_ERROR_CODE_BUDGET_REACHED, Message: text}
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
