package automations

import (
	"testing"
	"time"
)

func at(sec int) time.Time { return time.Date(2026, 12, 11, 12, 0, sec, 0, time.UTC) }

func iv(from, to int) waitInterval { return waitInterval{start: at(from), end: at(to)} }

func TestMergeWaitsFoldsOverlaps(t *testing.T) {
	for _, tc := range []struct {
		name string
		in   []waitInterval
		want []waitInterval
	}{
		{"none", nil, nil},
		{"one", []waitInterval{iv(10, 40)}, []waitInterval{iv(10, 40)}},
		{"disjoint stay apart", []waitInterval{iv(50, 60), iv(10, 20)}, []waitInterval{iv(10, 20), iv(50, 60)}},
		{"overlap merges", []waitInterval{iv(20, 50), iv(10, 40)}, []waitInterval{iv(10, 50)}},
		{"contained merges", []waitInterval{iv(10, 50), iv(20, 30)}, []waitInterval{iv(10, 50)}},
		{"touching merges", []waitInterval{iv(20, 30), iv(10, 20)}, []waitInterval{iv(10, 30)}},
		{"chain merges", []waitInterval{iv(30, 40), iv(10, 20), iv(15, 35)}, []waitInterval{iv(10, 40)}},
	} {
		got := mergeWaits(tc.in)
		if len(got) != len(tc.want) {
			t.Errorf("%s: got %v want %v", tc.name, got, tc.want)
			continue
		}
		for i := range got {
			if !got[i].start.Equal(tc.want[i].start) || !got[i].end.Equal(tc.want[i].end) {
				t.Errorf("%s: got %v want %v", tc.name, got, tc.want)
				break
			}
		}
	}
}

func TestActiveSecondsSubtractsWaits(t *testing.T) {
	for _, tc := range []struct {
		name  string
		waits []waitInterval
		want  int64
	}{
		{"no waits", nil, 120},
		{"one wait inside", []waitInterval{iv(10, 40)}, 90},
		{"overlapping waits count once", []waitInterval{iv(10, 40), iv(20, 50)}, 80},
		{"two waits", []waitInterval{iv(10, 40), iv(70, 90)}, 70},
		{"wait starts before the run", []waitInterval{iv(-30, 30)}, 90},
		{"wait ends after the run", []waitInterval{iv(100, 300)}, 100},
		{"wait covers the whole run", []waitInterval{iv(-10, 300)}, 0},
		{"wait outside the run", []waitInterval{iv(200, 300)}, 120},
	} {
		if got := activeSeconds(at(0), at(120), tc.waits); got != tc.want {
			t.Errorf("%s: activeSeconds = %d want %d", tc.name, got, tc.want)
		}
	}
}
