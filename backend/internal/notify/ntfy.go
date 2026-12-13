package notify

import (
	"context"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

var topicPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

type Ntfy struct {
	Server, Token, Username, Password string
	Client                            *http.Client
}

func (n *Ntfy) Name() string { return "ntfy" }
func (n *Ntfy) Send(ctx context.Context, r Recipient, m Message) error {
	if !topicPattern.MatchString(r.Topic) {
		return errors.New("invalid ntfy topic")
	}
	u, err := url.Parse(n.Server)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		return errors.New("invalid ntfy server URL")
	}
	u.Path = strings.TrimRight(u.Path, "/") + "/" + r.Topic
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), strings.NewReader(m.Body))
	if err != nil {
		return err
	}
	req.Header.Set("Title", headerValue(m.Title))
	if m.Priority != 0 {
		req.Header.Set("Priority", strconv.Itoa(m.Priority))
	}
	if len(m.Tags) > 0 {
		tags := make([]string, len(m.Tags))
		for i, tag := range m.Tags {
			tags[i] = headerValue(tag)
		}
		req.Header.Set("Tags", strings.Join(tags, ","))
	}
	if m.ClickURL != "" {
		if !httpURL(m.ClickURL) {
			return errors.New("invalid ntfy click URL")
		}
		req.Header.Set("Click", m.ClickURL)
	}
	var actions []string
	for _, a := range m.Actions {
		if a.Label == "" || strings.ContainsAny(a.Label, ",;") || strings.ContainsAny(a.URL, ",;") || hasControl(a.Label) || !httpURL(a.URL) {
			return errors.New("invalid ntfy action")
		}
		actions = append(actions, "view, "+a.Label+", "+a.URL)
	}
	if len(actions) > 0 {
		req.Header.Set("Actions", strings.Join(actions, "; "))
	}
	if n.Token != "" {
		req.Header.Set("Authorization", "Bearer "+n.Token)
	} else if n.Username != "" {
		req.SetBasicAuth(n.Username, n.Password)
	}
	client := n.Client
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return &DeliveryError{Msg: "ntfy request failed", Stage: "request"}
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return &DeliveryError{Msg: fmt.Sprintf("ntfy returned HTTP %d", resp.StatusCode), Stage: "response", Code: resp.StatusCode}
	}
	return nil
}

// headerValue makes a value safe for an ntfy header: control characters are stripped (net/http would
// reject the request outright), and non-ASCII is encoded as RFC 2047, which ntfy decodes.
func headerValue(s string) string {
	s = strings.ReplaceAll(s, "\r\n", " ")
	s = strings.Map(func(r rune) rune {
		if r == '\r' || r == '\n' {
			return ' '
		}
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, s)
	if utf8.RuneCountInString(s) != len(s) {
		return mime.BEncoding.Encode("utf-8", s)
	}
	return s
}

func hasControl(s string) bool {
	return strings.ContainsFunc(s, func(r rune) bool { return r < 0x20 || r == 0x7f })
}

// httpURL reports whether s is an http(s) URL without credentials or control characters
// (url.Parse rejects the latter).
func httpURL(s string) bool {
	u, err := url.Parse(s)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" && u.User == nil
}
