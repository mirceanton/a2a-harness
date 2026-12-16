// Package usage implements the authenticated profile usage report.
package usage

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	harnessv1 "github.com/mirceanton/a2a-harness/backend/gen/harness/v1"
)

type Service struct {
	query Querier
	now   func() time.Time
}

func New(query Querier) *Service {
	return &Service{query: query, now: time.Now}
}

// TotalsForAdmin returns the same 30-day usage totals as the profile report,
// without writing an identity mapping or loading the annual activity grid.
func (s *Service) TotalsForAdmin(ctx context.Context, owner uuid.UUID) (*harnessv1.UsageTotals, error) {
	if s == nil {
		return nil, unavailable()
	}
	end := s.now().UTC()
	groups, err := s.query.Range(ctx, owner, end.AddDate(0, 0, -30), end)
	if err != nil {
		return nil, unavailable()
	}
	for _, row := range groups {
		if row.Dimension == "total" {
			return row.Totals.proto(), nil
		}
	}
	return &harnessv1.UsageTotals{}, nil
}

func (s *Service) Get(ctx context.Context, owner uuid.UUID, subject string, req *harnessv1.GetUsageRequest) (*harnessv1.GetUsageResponse, error) {
	if s == nil {
		return nil, unavailable()
	}
	now := s.now().UTC()
	start, end, year, err := window(now, req)
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err.Error()).WithCause(err)
	}
	// Record the session's Keycloak subject so gateway calls from other clients
	// under the same identity can join this owner. Reporting does not depend on
	// budget status: metered and llm.unmetered users are attributed alike.
	if subject != "" {
		if err := s.query.Subject(ctx, subject, owner); err != nil {
			return nil, unavailable()
		}
	}
	groups, err := s.query.Range(ctx, owner, start, end)
	if err != nil {
		return nil, unavailable()
	}
	days, err := s.query.Activity(ctx, owner, year)
	if err != nil {
		return nil, unavailable()
	}

	res := &harnessv1.GetUsageResponse{
		Totals:   &harnessv1.UsageTotals{},
		Activity: activity(year, days),
		Sources: &harnessv1.UsageSources{
			Chats:        &harnessv1.UsageTotals{},
			Automations:  &harnessv1.UsageTotals{},
			OtherClients: &harnessv1.UsageTotals{},
		},
	}
	for _, row := range groups {
		switch row.Dimension {
		case "total":
			res.Totals = row.Totals.proto()
		case "model":
			res.ByModel = append(res.ByModel, row.proto())
		case "agent":
			if row.ID != "" {
				res.ByAgent = append(res.ByAgent, row.proto())
			}
		case "client":
			if row.ID != "" {
				res.ByClient = append(res.ByClient, row.proto())
			}
		case "source":
			switch row.ID {
			case "automation":
				res.Sources.Automations = row.Totals.proto()
			case "other":
				res.Sources.OtherClients = row.Totals.proto()
			default:
				res.Sources.Chats = row.Totals.proto()
			}
		}
	}
	slices.SortFunc(res.ByModel, func(a, b *harnessv1.UsageBreakdown) int {
		return cmp.Or(cmp.Compare(b.Totals.InputTokens+b.Totals.OutputTokens, a.Totals.InputTokens+a.Totals.OutputTokens),
			cmp.Compare(a.Id, b.Id))
	})
	slices.SortFunc(res.ByAgent, func(a, b *harnessv1.UsageBreakdown) int {
		return cmp.Or(cmp.Compare(b.Totals.AgentRuns, a.Totals.AgentRuns), cmp.Compare(a.Id, b.Id))
	})
	slices.SortFunc(res.ByClient, func(a, b *harnessv1.UsageBreakdown) int {
		return cmp.Or(cmp.Compare(b.Totals.InputTokens+b.Totals.OutputTokens, a.Totals.InputTokens+a.Totals.OutputTokens),
			cmp.Compare(a.Id, b.Id))
	})
	if len(res.ByAgent) > 0 {
		res.MostUsedAgent = res.ByAgent[0]
	}
	return res, nil
}

func unavailable() error {
	return connect.NewError(connect.CodeUnavailable, "usage data is unavailable")
}

func window(now time.Time, req *harnessv1.GetUsageRequest) (time.Time, time.Time, int, error) {
	year := int(req.GetActivityYear())
	if year == 0 {
		year = now.Year()
	}
	if year < 1970 || year > 2148 {
		return time.Time{}, time.Time{}, 0, errors.New("activity_year must be between 1970 and 2148")
	}
	end := now
	if stamp := req.GetEndTime(); stamp != nil {
		if err := stamp.CheckValid(); err != nil {
			return time.Time{}, time.Time{}, 0, errors.New("invalid end_time")
		}
		end = stamp.AsTime()
	}
	start := end.AddDate(0, 0, -30)
	if stamp := req.GetStartTime(); stamp != nil {
		if err := stamp.CheckValid(); err != nil {
			return time.Time{}, time.Time{}, 0, errors.New("invalid start_time")
		}
		start = stamp.AsTime()
	}
	if !start.Before(end) || start.Year() < 1900 || end.Year() > 2261 {
		return time.Time{}, time.Time{}, 0, errors.New("usage interval must be increasing and within years 1900–2261")
	}
	return start, end, year, nil
}

func activity(year int, days []Day) []*harnessv1.UsageDay {
	byDate := make(map[string]Totals, len(days))
	for _, day := range days {
		byDate[day.Date] = day.Totals
	}
	grid := make([]*harnessv1.UsageDay, 0, 366)
	for day := time.Date(year, 1, 1, 0, 0, 0, 0, time.UTC); day.Year() == year; day = day.AddDate(0, 0, 1) {
		date := day.Format(time.DateOnly)
		grid = append(grid, &harnessv1.UsageDay{Date: date, Totals: byDate[date].proto()})
	}
	return grid
}

func (t Totals) proto() *harnessv1.UsageTotals {
	return &harnessv1.UsageTotals{
		InputTokens: t.Input, OutputTokens: t.Output, Cost: t.Cost,
		Requests: t.Requests, Chats: t.Chats, AgentRuns: t.AgentRuns,
	}
}

func (g Group) proto() *harnessv1.UsageBreakdown {
	return &harnessv1.UsageBreakdown{Id: g.ID, DisplayName: g.ID, Totals: g.Totals.proto()}
}
