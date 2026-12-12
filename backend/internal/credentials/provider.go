package credentials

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

const (
	providerTimeout = 10 * time.Second
	maxBody         = 1 << 20
	userAgent       = "a2a-harness-credentials"
)

// newHTTPClient never follows redirects: a provider answering a token request with a redirect is not one we
// send credentials to.
func newHTTPClient() *http.Client {
	return &http.Client{Timeout: providerTimeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

// probeResult is what a Test request learned.
type probeResult struct {
	status   int
	account  string
	scopes   []string
	rejected bool // the provider answered 401: the token is dead
	ok       bool
}

// probe calls the app's test URL with the token. A transport error is returned as err; the token is only ever
// in a request header, and the URL error carries the catalog's URL, not the token.
func (s *Service) probe(ctx context.Context, app App, token string) (probeResult, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, app.Test.URL, nil)
	if err != nil {
		return probeResult{}, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", userAgent)
	for k, v := range app.Test.Headers {
		req.Header.Set(k, v)
	}
	req.Header.Set("Authorization", app.Header(token))
	resp, err := s.http.Do(req)
	if err != nil {
		return probeResult{}, errors.New("the provider could not be reached")
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	res := probeResult{status: resp.StatusCode, rejected: resp.StatusCode == http.StatusUnauthorized, ok: resp.StatusCode/100 == 2}
	if !res.ok {
		return res, nil
	}
	if f := app.Test.AccountField; f != "" {
		var fields map[string]any
		if json.Unmarshal(body, &fields) == nil {
			if v, ok := fields[f].(string); ok {
				res.account = v
			}
		}
	}
	if h := app.Test.ScopesHeader; h != "" {
		res.scopes = splitScopes(resp.Header.Get(h))
	}
	return res, nil
}

// splitScopes accepts the comma form (GitHub's headers) and the space form (RFC 6749).
func splitScopes(s string) []string {
	out := []string{}
	for _, f := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' }) {
		out = append(out, f)
	}
	return out
}

// oauthError is a provider's refusal. Only the RFC 6749 error code is kept: the provider's description and
// body are not echoed, so nothing a provider sends back reaches logs or users.
type oauthError struct{ code string }

func (e *oauthError) Error() string { return "oauth provider refused the request: " + e.code }

// grant is the token endpoint's answer.
type grant struct {
	AccessToken  string
	RefreshToken string
	ExpiresAt    *time.Time
	Scopes       []string
}

// tokenRequest posts a grant to the app's token endpoint (code exchange or refresh).
func (s *Service) tokenRequest(ctx context.Context, app App, form url.Values) (grant, error) {
	form.Set("client_id", app.clientID)
	form.Set("client_secret", app.clientSecret)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, app.OAuth.TokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return grant{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", userAgent)
	resp, err := s.http.Do(req)
	if err != nil {
		return grant{}, errors.New("the provider could not be reached")
	}
	defer func() { _ = resp.Body.Close() }()
	var out struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		ExpiresIn    int64  `json:"expires_in"`
		Scope        string `json:"scope"`
		Error        string `json:"error"`
	}
	// GitHub answers errors with HTTP 200 and an error field; other providers use 400. Both are handled.
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxBody)).Decode(&out); err != nil {
		return grant{}, fmt.Errorf("the provider answered %d without a usable body", resp.StatusCode)
	}
	if out.Error != "" {
		return grant{}, &oauthError{code: safeCode(out.Error)}
	}
	if resp.StatusCode/100 != 2 || out.AccessToken == "" {
		return grant{}, fmt.Errorf("the provider answered %d without a token", resp.StatusCode)
	}
	g := grant{AccessToken: out.AccessToken, RefreshToken: out.RefreshToken, Scopes: splitScopes(out.Scope)}
	if out.ExpiresIn > 0 {
		at := s.now().Add(time.Duration(out.ExpiresIn) * time.Second)
		g.ExpiresAt = &at
	}
	return g, nil
}

// safeCode keeps RFC 6749 error codes (lowercase words) and drops anything else a provider sends.
func safeCode(s string) string {
	if len(s) > 40 || strings.Trim(s, "abcdefghijklmnopqrstuvwxyz_") != "" {
		return "unknown"
	}
	return s
}
