package usage

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"strconv"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/mirceanton/a2a-harness/backend/clickhouse"
	"github.com/mirceanton/a2a-harness/backend/internal/config"
)

// Querier returns range aggregates and independent daily activity for one owner.
type Querier interface {
	Range(context.Context, uuid.UUID, time.Time, time.Time) ([]Group, error)
	Activity(context.Context, uuid.UUID, int) ([]Day, error)
}

type Totals struct {
	Input     int64   `json:"input_tokens,string"`
	Output    int64   `json:"output_tokens,string"`
	Cost      float64 `json:"cost"`
	Requests  int64   `json:"requests,string"`
	Chats     int64   `json:"chats,string"`
	AgentRuns int64   `json:"agent_runs,string"`
}

type Group struct {
	Dimension string `json:"dimension"`
	ID        string `json:"id"`
	Totals
}

type Day struct {
	Date string `json:"date"`
	Totals
}

type queryDB interface {
	Query(context.Context, string, map[string]string) (io.ReadCloser, error)
}

type querier struct {
	db     queryDB
	prices string
}

const rates = `WITH JSONExtract({prices:String}, 'Map(String, Tuple(Float64, Float64))') AS rates`

const cost = `sum((source.input_tokens * tupleElement(rates[model], 1) + source.output_tokens * tupleElement(rates[model], 2)) / 1000000) AS cost`

// Grouping sets preserve distinct chat and run counts across models.
const rangeSQL = rates + `
SELECT
    multiIf(GROUPING(model) = 0, 'model', GROUPING(agent) = 0, 'agent', 'total') AS dimension,
    multiIf(GROUPING(model) = 0, model, GROUPING(agent) = 0, agent, '') AS id,
    sum(input_tokens) AS input_tokens,
    sum(output_tokens) AS output_tokens,
    count() AS requests,
    uniqExact(chat) AS chats,
    uniqExactIf(trace_id, agent != '') AS agent_runs,
    ` + cost + `
FROM harness_usage.facts AS source
WHERE owner = {owner:UUID}
  AND called_at >= {start:DateTime64(9, 'UTC')} AND called_at < {end:DateTime64(9, 'UTC')}
GROUP BY GROUPING SETS ((), (model), (agent))
SETTINGS output_format_json_quote_64bit_integers = 1
FORMAT JSONEachRow`

const activitySQL = rates + `
SELECT
    toString(day) AS date,
    sum(input_tokens) AS input_tokens,
    sum(output_tokens) AS output_tokens,
    sum(requests) AS requests,
    uniqExactMerge(chats) AS chats,
    uniqExactIfMerge(agent_runs) AS agent_runs,
    ` + cost + `
FROM harness_usage.daily AS source
WHERE owner = {owner:UUID} AND day >= {start:Date} AND day < {end:Date}
GROUP BY day
ORDER BY day
SETTINGS output_format_json_quote_64bit_integers = 1
FORMAT JSONEachRow`

func newQuerier(db queryDB, prices map[string]config.ModelPrice) *querier {
	table := make(map[string][2]float64, len(prices))
	for model, price := range prices {
		table[model] = [2]float64{price.Input, price.Output}
	}
	// Config.Load has already rejected non-finite prices.
	data, _ := json.Marshal(table)
	return &querier{db: db, prices: string(data)}
}

func (q *querier) Range(ctx context.Context, owner uuid.UUID, start, end time.Time) ([]Group, error) {
	const precision = "2006-01-02 15:04:05.000000000"
	return queryRows[Group](ctx, q.db, rangeSQL, map[string]string{
		"owner": owner.String(), "prices": q.prices,
		"start": start.UTC().Format(precision), "end": end.UTC().Format(precision),
	})
}

func (q *querier) Activity(ctx context.Context, owner uuid.UUID, year int) ([]Day, error) {
	return queryRows[Day](ctx, q.db, activitySQL, map[string]string{
		"owner": owner.String(), "prices": q.prices,
		"start": strconv.Itoa(year) + "-01-01", "end": strconv.Itoa(year+1) + "-01-01",
	})
}

func queryRows[T any](ctx context.Context, db queryDB, sql string, params map[string]string) ([]T, error) {
	body, err := db.Query(ctx, sql, params)
	if err != nil {
		return nil, err
	}
	defer func() { _ = body.Close() }()
	var rows []T
	// The output is bounded by the number of dates/models/agents. A response
	// that exceeds the limit must fail, not silently return partial results.
	reader := &io.LimitedReader{R: body, N: 8 << 20}
	decoder := json.NewDecoder(reader)
	for {
		var row T
		err = decoder.Decode(&row)
		switch {
		case reader.N == 0:
			return nil, errors.New("ClickHouse usage response too large")
		case errors.Is(err, io.EOF):
			return rows, nil
		case err != nil:
			return nil, errors.New("invalid ClickHouse usage response")
		}
		rows = append(rows, row)
	}
}

// Configured returns nil if usage is disabled. The schema is applied on first use with the same "auto migrate"
// setting as Postgres.
func Configured(ctx context.Context, conf *config.Config) (*Service, error) {
	endpoint, err := config.String("CLICKHOUSE_URL")
	if err != nil || endpoint == "" {
		return nil, err
	}
	user, err := config.String("CLICKHOUSE_USER")
	if err != nil {
		return nil, err
	}
	password, err := config.String("CLICKHOUSE_PASSWORD")
	if err != nil {
		return nil, err
	}
	client, err := clickhouse.New(endpoint, user, password)
	if err != nil {
		return nil, err
	}
	q := Querier(newQuerier(client, conf.UsageModelPrices))
	if conf.MigrateOnStart("api") {
		// The schema reads telemetry.otel_traces, which the collector creates on its first export, and ClickHouse
		// may be down at start: applying it lazily keeps usage's availability from gating the whole API.
		q = &migrating{Querier: q, migrate: client.Migrate}
	}
	return New(q), nil
}

// migrating applies the schema before the first query that succeeds in doing so, retrying after a failure.
type migrating struct {
	Querier
	migrate func(context.Context) error
	mu      sync.Mutex
	done    bool
}

func (m *migrating) prepare(ctx context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.done {
		return nil
	}
	if err := m.migrate(ctx); err != nil {
		slog.Warn("usage schema is not applied yet", "error", err)
		return err
	}
	m.done = true
	return nil
}

func (m *migrating) Range(ctx context.Context, owner uuid.UUID, start, end time.Time) ([]Group, error) {
	if err := m.prepare(ctx); err != nil {
		return nil, err
	}
	return m.Querier.Range(ctx, owner, start, end)
}

func (m *migrating) Activity(ctx context.Context, owner uuid.UUID, year int) ([]Day, error) {
	if err := m.prepare(ctx); err != nil {
		return nil, err
	}
	return m.Querier.Activity(ctx, owner, year)
}
