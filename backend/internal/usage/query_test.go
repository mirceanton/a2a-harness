package usage

import (
	"context"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

// fakeDB answers by a distinctive substring of the statement, in order.
type fakeDB struct {
	responses []struct{ match, body string }
	calls     []struct {
		sql    string
		params map[string]string
	}
}

func (f *fakeDB) Query(_ context.Context, sql string, params map[string]string) (io.ReadCloser, error) {
	f.calls = append(f.calls, struct {
		sql    string
		params map[string]string
	}{sql, params})
	for _, r := range f.responses {
		if strings.Contains(sql, r.match) {
			return io.NopCloser(strings.NewReader(r.body)), nil
		}
	}
	return io.NopCloser(strings.NewReader("")), nil
}

func TestMergeRangeAvoidsDoubleCounting(t *testing.T) {
	harness := []Group{
		{Dimension: "total", Totals: Totals{Input: 10, Output: 20, Requests: 3, Chats: 2, AgentRuns: 1, Cost: 0.5}},
		{Dimension: "model", ID: "m", Totals: Totals{Input: 10, Output: 20, Requests: 3, Cost: 0.5}},
		{Dimension: "agent", ID: "team", Totals: Totals{Requests: 3, AgentRuns: 1}},
		{Dimension: "source", ID: "chat", Totals: Totals{Requests: 2, Chats: 2}},
		{Dimension: "source", ID: "automation", Totals: Totals{Requests: 1, AgentRuns: 1}},
	}
	callers := []Group{
		{Dimension: "total", Totals: Totals{Input: 100, Output: 200, Requests: 4, Cost: 1.5}},
		{Dimension: "model", ID: "m", Totals: Totals{Input: 100, Output: 200, Requests: 4, Cost: 1.5}},
		{Dimension: "client", ID: "opencode", Totals: Totals{Input: 100, Output: 200, Requests: 4}},
	}
	found := map[string]Totals{}
	for _, g := range mergeRange(harness, callers) {
		found[g.Dimension+"/"+g.ID] = g.Totals
	}
	total := found["total/"]
	if total.Input != 110 || total.Output != 220 || total.Requests != 7 || total.Chats != 2 || total.AgentRuns != 1 || total.Cost != 2 {
		t.Fatalf("merged totals: %+v", total)
	}
	if model := found["model/m"]; model.Input != 110 || model.Requests != 7 {
		t.Fatalf("merged model: %+v", model)
	}
	if other := found["source/other"]; other.Input != 100 || other.Requests != 4 {
		t.Fatalf("other source: %+v", other)
	}
	if found["source/chat"].Requests != 2 || found["source/automation"].Requests != 1 ||
		found["client/opencode"].Requests != 4 || found["agent/team"].AgentRuns != 1 {
		t.Fatalf("pass-through rows: %+v", found)
	}
}

func TestQuerierActivityMergesCallers(t *testing.T) {
	db := &fakeDB{responses: []struct{ match, body string }{
		{"daily_callers", `{"date":"2026-09-02","input_tokens":"100","output_tokens":"50","cost":0.25,"requests":"3","chats":"0","agent_runs":"0"}`},
		{"harness_usage.daily AS", `{"date":"2026-09-01","input_tokens":"10","output_tokens":"20","cost":0.5,"requests":"2","chats":"1","agent_runs":"1"}
{"date":"2026-09-02","input_tokens":"30","output_tokens":"40","cost":0.75,"requests":"4","chats":"2","agent_runs":"2"}`},
	}}
	q := newQuerier(db, nil)
	days, err := q.Activity(t.Context(), uuid.New(), 2026)
	if err != nil {
		t.Fatal(err)
	}
	if len(days) != 2 || days[0].Date != "2026-09-01" || days[1].Date != "2026-09-02" {
		t.Fatalf("merged days: %+v", days)
	}
	if days[1].Requests != 7 || days[1].Input != 130 || days[1].Output != 90 || days[1].Cost != 1 ||
		days[1].Chats != 2 || days[1].AgentRuns != 2 {
		t.Fatalf("caller activity must add to the harness day: %+v", days[1])
	}
}

func TestQuerierSubjectIsServerOwnedInsert(t *testing.T) {
	db := &fakeDB{}
	q := newQuerier(db, nil)
	owner := uuid.New()
	if err := q.Subject(t.Context(), "kc-sub", owner); err != nil {
		t.Fatal(err)
	}
	if len(db.calls) != 1 || !strings.Contains(db.calls[0].sql, "INSERT INTO harness_usage.user_subjects") {
		t.Fatalf("unexpected subject write: %+v", db.calls)
	}
	params := db.calls[0].params
	if params["subject"] != "kc-sub" || params["owner"] != owner.String() {
		t.Fatalf("subject write must bind values, got %+v", params)
	}
}

func TestQuerierRangeQueriesBothPipelines(t *testing.T) {
	db := &fakeDB{responses: []struct{ match, body string }{
		{"caller_facts", `{"dimension":"total","id":"","input_tokens":"100","output_tokens":"0","cost":0,"requests":"1","chats":"0","agent_runs":"0"}`},
		{"trace_sources", `{"dimension":"total","id":"","input_tokens":"10","output_tokens":"0","cost":0,"requests":"1","chats":"1","agent_runs":"0"}`},
	}}
	q := newQuerier(db, nil)
	groups, err := q.Range(t.Context(), uuid.New(), time.Now().Add(-time.Hour), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if len(db.calls) != 2 {
		t.Fatalf("range must read both pipelines: %+v", db.calls)
	}
	for _, g := range groups {
		if g.Dimension == "total" && (g.Input != 110 || g.Requests != 2 || g.Chats != 1) {
			t.Fatalf("merged range total: %+v", g)
		}
	}
}
