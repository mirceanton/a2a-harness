package automations

import (
	"context"
	"math"
	"sort"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
)

// waitInterval is one approval pause of a run's chat: created_at to decided_at (now while still pending).
type waitInterval struct {
	start, end time.Time
}

// approvalWaits loads the approval wait intervals of the given chats, grouped per chat.
func (s *Service) approvalWaits(ctx context.Context, threads []pgtype.UUID) (map[uuid.UUID][]waitInterval, error) {
	rows, err := s.q.ListApprovalWaits(ctx, threads)
	if err != nil {
		return nil, err
	}
	out := make(map[uuid.UUID][]waitInterval)
	for _, r := range rows {
		id := fromPG(r.ThreadID)
		out[id] = append(out[id], waitInterval{start: r.CreatedAt.Time, end: r.DecidedAt.Time})
	}
	return out, nil
}

// mergeWaits sorts intervals by start and folds overlaps into one.
func mergeWaits(intervals []waitInterval) []waitInterval {
	sort.Slice(intervals, func(i, j int) bool { return intervals[i].start.Before(intervals[j].start) })
	merged := intervals[:0]
	for _, iv := range intervals {
		if n := len(merged); n > 0 && !iv.start.After(merged[n-1].end) {
			if iv.end.After(merged[n-1].end) {
				merged[n-1].end = iv.end
			}
			continue
		}
		merged = append(merged, iv)
	}
	return merged
}

// activeSeconds is the run's elapsed time minus the approval waits inside its window, never negative.
// Overlapping waits are merged first, so concurrent approvals are not counted twice.
func activeSeconds(start, end time.Time, waits []waitInterval) int64 {
	waited := 0.0
	for _, iv := range mergeWaits(waits) {
		lo, hi := iv.start, iv.end
		if lo.Before(start) {
			lo = start
		}
		if hi.After(end) {
			hi = end
		}
		if hi.After(lo) {
			waited += hi.Sub(lo).Seconds()
		}
	}
	return int64(math.Max(0, math.Round(end.Sub(start).Seconds()-waited)))
}
