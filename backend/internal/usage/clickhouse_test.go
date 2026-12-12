package usage

import (
	"context"
	"io"
	"math"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/mirceanton/a2a-harness/backend/clickhouse"
	"github.com/mirceanton/a2a-harness/backend/internal/config"
)

func TestClickHouseUsage(t *testing.T) {
	endpoint := os.Getenv("HARNESS_TEST_CLICKHOUSE_URL")
	if endpoint == "" {
		t.Skip("set HARNESS_TEST_CLICKHOUSE_URL to run with a disposable ClickHouse")
	}
	u, err := url.Parse(endpoint)
	if err != nil || (u.Hostname() != "localhost" && u.Hostname() != "127.0.0.1" && u.Hostname() != "::1") {
		t.Fatal("ClickHouse usage fixtures require a loopback test server")
	}
	client, err := clickhouse.New(endpoint, os.Getenv("HARNESS_TEST_CLICKHOUSE_USER"), os.Getenv("HARNESS_TEST_CLICKHOUSE_PASSWORD"))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	exec := func(statement string, params map[string]string) {
		t.Helper()
		body, err := client.Query(ctx, statement, params)
		if err != nil {
			t.Fatalf("test ClickHouse query: %v", err)
		}
		_, readErr := io.Copy(io.Discard, body)
		if closeErr := body.Close(); readErr != nil || closeErr != nil {
			t.Fatalf("test ClickHouse response: read %v, close %v", readErr, closeErr)
		}
	}
	exec(`CREATE DATABASE IF NOT EXISTS telemetry`, nil)
	exec(`CREATE TABLE IF NOT EXISTS telemetry.otel_traces (
		Timestamp DateTime64(9), TraceId String, SpanId String, SpanName LowCardinality(String),
		SpanKind LowCardinality(String), ServiceName LowCardinality(String),
		SpanAttributes Map(LowCardinality(String), String)
	) ENGINE=MergeTree ORDER BY (ServiceName, Timestamp)`, nil)
	for range 2 {
		if err := client.Migrate(ctx); err != nil {
			t.Fatal(err)
		}
	}

	at := time.Now().UTC().Truncate(time.Minute).Add(-time.Minute)
	end := at.Add(15 * time.Second)
	user, other := uuid.New(), uuid.New()
	trace, generic, unrelated := uuid.NewString(), uuid.NewString(), uuid.NewString()
	marker := func(id string, user uuid.UUID, model string) {
		exec(`INSERT INTO telemetry.otel_traces SELECT now64(9), {trace:String}, 'root', 'harness.a2a',
			'Client', 'harness-worker', map('harness.owner_id', {owner:String}, 'harness.chat_id', {chat:String},
			'harness.model', {model:String}, 'harness.agent', 'team')`,
			map[string]string{"trace": id, "owner": user.String(), "chat": uuid.NewString(), "model": model})
	}
	llm := func(id, span, model, kind string, stamp time.Time) {
		exec(`INSERT INTO telemetry.otel_traces SELECT {at:DateTime64(9)}, {trace:String}, {span:String},
			'POST /v1/chat/completions', {kind:String}, 'agentgateway', map(
			'agw.ai.original_model', {model:String}, 'gen_ai.request.model', 'upstream',
			'gen_ai.usage.input_tokens', '11', 'gen_ai.usage.output_tokens', '35',
			'http.response.status_code', '200', 'harness.actor', 'kagent-member')`,
			map[string]string{"trace": id, "span": span, "model": model, "kind": kind, "at": stamp.Format(time.DateTime)})
	}
	// Member call arrives first and is retried by the exporter. Gateway client
	// spans, unattributed traffic and another user's chat do not count.
	llm(trace, "member-call", "fixture-price", "Server", at)
	llm(trace, "member-call", "fixture-price", "Server", at)
	llm(trace, "other-model", "fixture-local", "Server", at)
	llm(trace, "upstream", "fixture-price", "Client", at)
	llm(trace, "end-boundary", "fixture-local", "Server", end)
	llm(uuid.NewString(), "no-owner", "fixture-local", "Server", at)
	llm(generic, "generic", "fixture-local", "Server", at)
	llm(unrelated, "other-user", "fixture-local", "Server", at)
	marker(trace, user, "")
	marker(generic, user, "fixture-local")
	marker(unrelated, other, "fixture-local")
	exec("SYSTEM REFRESH VIEW harness_usage.daily", nil)
	exec("SYSTEM WAIT VIEW harness_usage.daily", nil)

	q := newQuerier(client, map[string]config.ModelPrice{"fixture-price": {Input: 1, Output: 2}})
	groups, err := q.Range(ctx, user, at, end)
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]Totals{}
	for _, g := range groups {
		found[g.Dimension+"/"+g.ID] = g.Totals
	}
	total, team := found["total/"], found["agent/team"]
	if total.Input != 33 || total.Output != 105 || total.Requests != 3 || total.Chats != 2 ||
		total.AgentRuns != 1 || math.Abs(total.Cost-81e-6) > 1e-12 ||
		team.Requests != 2 || team.AgentRuns != 1 || found["model/fixture-price"].Requests != 1 {
		t.Fatalf("unexpected grouped usage: %+v", found)
	}
	days, err := q.Activity(ctx, user, at.Year())
	if err != nil || len(days) != 1 || days[0].Date != at.Format(time.DateOnly) ||
		days[0].Requests != 4 || days[0].Chats != 2 || days[0].AgentRuns != 1 ||
		math.Abs(days[0].Cost-81e-6) > 1e-12 {
		t.Fatalf("unexpected rolled up activity: %+v, %v", days, err)
	}
}
