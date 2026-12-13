package notify

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const defaultPushoverURL = "https://api.pushover.net/1/messages.json"

// Pushover limits (https://pushover.net/api#limits), in characters.
const (
	pushoverTitleMax   = 250
	pushoverMessageMax = 1024
	pushoverURLMax     = 512
)

// Pushover delivers via the Pushover Message API. The user key and the user's own application token come
// from the Recipient; Token is only the optional operator fallback application token. None of them is ever
// logged or included in errors.
type Pushover struct {
	URL    string // overridable for tests; defaults to the public API
	Token  string
	Client *http.Client
}

func (p *Pushover) Name() string { return "pushover" }
func (p *Pushover) Send(ctx context.Context, r Recipient, m Message) error {
	if r.PushoverKey == "" {
		return &PermanentError{errors.New("pushover user key missing")}
	}
	token := r.PushoverToken
	if token == "" {
		token = p.Token
	}
	if token == "" {
		return &PermanentError{errors.New("pushover application token missing")}
	}
	endpoint := p.URL
	if endpoint == "" {
		endpoint = defaultPushoverURL
	}
	// Pushover priority 1 is "high"; priority 2 (emergency) is never used. The ntfy-scale priority
	// the notifier sets (4 = high) maps to it.
	priority := "0"
	if m.Priority >= 4 {
		priority = "1"
	}
	message := m.Body
	if message == "" {
		message = m.Title // Pushover rejects an empty message
	}
	form := url.Values{
		"token":    {token},
		"user":     {r.PushoverKey},
		"message":  {truncate(message, pushoverMessageMax)},
		"priority": {priority},
	}
	if m.Title != "" {
		form.Set("title", truncate(m.Title, pushoverTitleMax))
	}
	if m.ClickURL != "" {
		if !httpURL(m.ClickURL) || len(m.ClickURL) > pushoverURLMax {
			return &PermanentError{errors.New("invalid pushover link")}
		}
		form.Set("url", m.ClickURL)
		form.Set("url_title", "Open in app")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return &PermanentError{errors.New("invalid pushover URL")}
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	client := p.Client
	if client == nil {
		client = &http.Client{
			Timeout:       10 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		}
	}
	resp, err := client.Do(req)
	if err != nil {
		return &DeliveryError{Msg: "pushover request failed", Stage: "request", Host: "api.pushover.net"} // transient; the cause may embed the URL
	}
	defer func() { _ = resp.Body.Close() }()
	var body struct {
		Status int `json:"status"`
	}
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	_ = json.Unmarshal(raw, &body)
	if resp.StatusCode >= 200 && resp.StatusCode < 300 && body.Status == 1 {
		return nil
	}
	err = &DeliveryError{Msg: fmt.Sprintf("pushover returned HTTP %d", resp.StatusCode), Stage: "response", Code: resp.StatusCode, Host: "api.pushover.net", Reason: pushoverReason(raw)}
	// 5xx and 429 are retried; any other failure (including a 2xx without status 1) is a bad request.
	if resp.StatusCode >= 500 || resp.StatusCode == http.StatusTooManyRequests {
		return err
	}
	return &PermanentError{err}
}

func truncate(s string, max int) string {
	if r := []rune(s); len(r) > max {
		return string(r[:max-1]) + "…"
	}
	return s
}

// pushoverReason extracts Pushover's error list ({"errors":["application token is invalid"]}); those messages
// never contain the credentials themselves.
func pushoverReason(raw []byte) string {
	var body struct {
		Errors []string `json:"errors"`
	}
	if json.Unmarshal(raw, &body) != nil {
		return ""
	}
	return shortReason([]byte(strings.Join(body.Errors, "; ")))
}
