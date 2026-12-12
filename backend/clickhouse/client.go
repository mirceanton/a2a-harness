// Package clickhouse owns the usage schema and its HTTP transport.
package clickhouse

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"strings"
	"time"
)

//go:embed *.sql
var migrations embed.FS

type Client struct {
	endpoint url.URL
	user     string
	password string
	client   *http.Client
}

func New(endpoint, user, password string) (*Client, error) {
	u, err := url.Parse(endpoint)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") ||
		u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("invalid ClickHouse HTTP endpoint")
	}
	if user == "" || password == "" {
		return nil, errors.New("ClickHouse user and password are required")
	}
	return &Client{
		endpoint: *u, user: user, password: password,
		client: &http.Client{Timeout: 45 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		}},
	}, nil
}

// Query sends one SQL statement. Parameter values are bound by ClickHouse, not
// interpolated into SQL; the caller must close the response body.
func (c *Client) Query(ctx context.Context, sql string, params map[string]string) (io.ReadCloser, error) {
	u := c.endpoint
	values := make(url.Values, len(params)+1)
	values.Set("wait_end_of_query", "1")
	for key, value := range params {
		values.Set("param_"+key, value)
	}
	u.RawQuery = values.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), strings.NewReader(sql))
	if err != nil {
		return nil, errors.New("build ClickHouse request")
	}
	req.SetBasicAuth(c.user, c.password)
	req.Header.Set("Content-Type", "text/plain; charset=utf-8")
	resp, err := c.client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		// http.Client errors include the URL and its parameters.
		return nil, errors.New("ClickHouse request failed")
	}
	if resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close()
		return nil, fmt.Errorf("ClickHouse HTTP status %d (exception %s)", resp.StatusCode,
			resp.Header.Get("X-ClickHouse-Exception-Code"))
	}
	return resp.Body, nil
}

// Migrate applies the embedded, idempotent DDL in version order. Never edit
// a released migration; add a new statement instead.
func (c *Client) Migrate(ctx context.Context) error {
	paths, err := fs.Glob(migrations, "*.sql")
	if err != nil {
		return err
	}
	for _, path := range paths {
		sql, err := migrations.ReadFile(path)
		if err != nil {
			return err
		}
		body, err := c.Query(ctx, string(sql), nil)
		if err != nil {
			return fmt.Errorf("usage migration %s: %w", path, err)
		}
		if err := body.Close(); err != nil {
			return fmt.Errorf("usage migration %s: %w", path, err)
		}
	}
	return nil
}
