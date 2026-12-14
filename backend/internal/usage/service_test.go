package usage

import (
	"context"
	"errors"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	harnessv1 "github.com/mirceanton/a2a-harness/backend/gen/harness/v1"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type fakeQuerier struct {
	rangeQuery    func(uuid.UUID, time.Time, time.Time) ([]Group, error)
	activityQuery func(uuid.UUID, int) ([]Day, error)
	subjectQuery  func(string, uuid.UUID) error
}

func (f fakeQuerier) Range(_ context.Context, owner uuid.UUID, start, end time.Time) ([]Group, error) {
	return f.rangeQuery(owner, start, end)
}

func (f fakeQuerier) Activity(_ context.Context, owner uuid.UUID, year int) ([]Day, error) {
	return f.activityQuery(owner, year)
}

func (f fakeQuerier) Subject(_ context.Context, subject string, owner uuid.UUID) error {
	if f.subjectQuery == nil {
		return nil
	}
	return f.subjectQuery(subject, owner)
}

func TestUsageReport(t *testing.T) {
	now := time.Date(2026, 9, 3, 10, 0, 0, 0, time.UTC)
	user := uuid.New()
	service := New(fakeQuerier{
		rangeQuery: func(owner uuid.UUID, start, end time.Time) ([]Group, error) {
			if owner != user || !start.Equal(now.AddDate(0, 0, -30)) || !end.Equal(now) {
				t.Fatalf("unexpected range: %v %v %v", owner, start, end)
			}
			return []Group{
				{Dimension: "agent", ID: "zulu", Totals: Totals{Requests: 60, AgentRuns: 1}},
				{Dimension: "agent", ID: "alpha", Totals: Totals{Requests: 10, AgentRuns: 3}},
				{Dimension: "agent", ID: "", Totals: Totals{Requests: 2}},
				{Dimension: "model", ID: "model-b", Totals: Totals{Input: 2}},
				{Dimension: "model", ID: "model-a", Totals: Totals{Output: 15}},
				{Dimension: "source", ID: "chat", Totals: Totals{Input: 2, Output: 15, Requests: 70, Chats: 5, AgentRuns: 4}},
				{Dimension: "source", ID: "automation", Totals: Totals{Requests: 2}},
				{Dimension: "source", ID: "other", Totals: Totals{Input: 100, Output: 50, Requests: 3}},
				{Dimension: "client", ID: "opencode", Totals: Totals{Input: 60, Output: 30, Requests: 2}},
				{Dimension: "client", ID: "agentgateway-cli", Totals: Totals{Input: 40, Output: 20, Requests: 1}},
				{Dimension: "total", Totals: Totals{Input: 102, Output: 65, Requests: 75, Chats: 5, AgentRuns: 4}},
			}, nil
		},
		activityQuery: func(owner uuid.UUID, year int) ([]Day, error) {
			if owner != user || year != 2024 {
				t.Fatalf("unexpected activity query: %v %d", owner, year)
			}
			return []Day{{Date: "2024-02-29", Totals: Totals{Requests: 7}}}, nil
		},
		subjectQuery: func(subject string, owner uuid.UUID) error {
			if subject != "kc-sub" || owner != user {
				t.Fatalf("unexpected subject mapping: %q %v", subject, owner)
			}
			return nil
		},
	})
	service.now = func() time.Time { return now }
	got, err := service.Get(t.Context(), user, "kc-sub", &harnessv1.GetUsageRequest{ActivityYear: 2024})
	if err != nil {
		t.Fatal(err)
	}
	if got.Totals.Requests != 75 || got.Totals.Chats != 5 || got.Totals.AgentRuns != 4 ||
		got.ByModel[0].Id != "model-a" || len(got.ByAgent) != 2 || got.MostUsedAgent.Id != "alpha" {
		t.Fatalf("unexpected usage aggregates: %s %v %v", got.Totals, got.ByAgent, got.ByModel)
	}
	if got.Sources.Chats.Requests != 70 || got.Sources.Automations.Requests != 2 ||
		got.Sources.OtherClients.InputTokens != 100 || got.Sources.OtherClients.Requests != 3 {
		t.Fatalf("unexpected source split: %v", got.Sources)
	}
	if len(got.ByClient) != 2 || got.ByClient[0].Id != "opencode" || got.ByClient[1].Id != "agentgateway-cli" {
		t.Fatalf("unexpected client breakdown: %v", got.ByClient)
	}
	if len(got.Activity) != 366 || got.Activity[0].Totals.Requests != 0 ||
		got.Activity[59].Date != "2024-02-29" || got.Activity[59].Totals.Requests != 7 {
		t.Fatal("activity grid must include zero days and the leap day")
	}
}

func TestUsageErrors(t *testing.T) {
	service := New(fakeQuerier{rangeQuery: func(uuid.UUID, time.Time, time.Time) ([]Group, error) {
		return nil, errors.New("private upstream error")
	}})
	now := timestamppb.Now()
	for _, req := range []*harnessv1.GetUsageRequest{
		{StartTime: now, EndTime: now},
		{ActivityYear: -1},
		{EndTime: &timestamppb.Timestamp{Nanos: -1}},
	} {
		if _, err := service.Get(t.Context(), uuid.New(), "", req); connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Fatalf("expected invalid interval: %v", err)
		}
	}
	if _, err := service.Get(t.Context(), uuid.New(), "", nil); connect.CodeOf(err) != connect.CodeUnavailable ||
		err.Error() != "unavailable: usage data is unavailable" {
		t.Fatalf("upstream errors must stay private: %v", err)
	}
}

func TestUsageSubjectMapping(t *testing.T) {
	var mapped string
	service := New(fakeQuerier{
		rangeQuery:    func(uuid.UUID, time.Time, time.Time) ([]Group, error) { return nil, nil },
		activityQuery: func(uuid.UUID, int) ([]Day, error) { return nil, nil },
		subjectQuery: func(subject string, _ uuid.UUID) error {
			mapped = subject
			return errors.New("clickhouse down")
		},
	})
	// A failed mapping write must surface as unavailable, not a partial report.
	if _, err := service.Get(t.Context(), uuid.New(), "kc-sub", nil); connect.CodeOf(err) != connect.CodeUnavailable {
		t.Fatalf("mapping failure got %v", err)
	}
	if mapped != "kc-sub" {
		t.Fatalf("mapping recorded %q", mapped)
	}
	// An empty subject (no Keycloak subject on the session) skips the write.
	mapped = ""
	if _, err := service.Get(t.Context(), uuid.New(), "", nil); err != nil {
		t.Fatal(err)
	}
	if mapped != "" {
		t.Fatalf("empty subject must not be recorded, got %q", mapped)
	}
}

func TestMigratingRetriesUntilTheSchemaIsApplied(t *testing.T) {
	var attempts int
	inner := fakeQuerier{
		rangeQuery:    func(uuid.UUID, time.Time, time.Time) ([]Group, error) { return nil, nil },
		activityQuery: func(uuid.UUID, int) ([]Day, error) { return nil, nil },
	}
	m := &migrating{Querier: inner, migrate: func(context.Context) error {
		attempts++
		if attempts == 1 {
			return errors.New("otel_traces does not exist yet")
		}
		return nil
	}}
	svc := New(m)
	if _, err := svc.Get(t.Context(), uuid.New(), "", &harnessv1.GetUsageRequest{}); connect.CodeOf(err) != connect.CodeUnavailable {
		t.Fatalf("first request must be unavailable while the schema is missing, got %v", err)
	}
	for range 2 {
		if _, err := svc.Get(t.Context(), uuid.New(), "", &harnessv1.GetUsageRequest{}); err != nil {
			t.Fatal(err)
		}
	}
	if attempts != 2 {
		t.Fatalf("migration ran %d times, want 2 (one failure, one success, then never again)", attempts)
	}
}
