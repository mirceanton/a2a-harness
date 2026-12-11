package notify

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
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
	req.Header.Set("Title", m.Title)
	if m.Priority != 0 {
		req.Header.Set("Priority", strconv.Itoa(m.Priority))
	}
	if len(m.Tags) > 0 {
		req.Header.Set("Tags", strings.Join(m.Tags, ","))
	}
	if m.ClickURL != "" {
		req.Header.Set("Click", m.ClickURL)
	}
	var actions []string
	for _, a := range m.Actions {
		if strings.ContainsAny(a.Label, ",;\r\n") || strings.ContainsAny(a.URL, ",;\r\n") {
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
		return errors.New("ntfy request failed")
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("ntfy returned HTTP %d", resp.StatusCode)
	}
	return nil
}
