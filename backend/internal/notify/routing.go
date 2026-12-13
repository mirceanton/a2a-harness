package notify

import (
	"encoding/json"
	"fmt"
	"time"
)

// Settings are stored in notification_settings JSON columns. Missing matrix entries
// use defaults only when the entire matrix is empty.
type ChannelSettings struct {
	Enabled     bool   `json:"enabled"`
	Destination string `json:"destination"`
	// Token is the user's own Pushover application token (write-only; never returned by the API).
	Token string `json:"token,omitempty"`
}
type QuietHours struct {
	Enabled  bool   `json:"enabled"`
	Start    string `json:"start"`
	End      string `json:"end"`
	TimeZone string `json:"time_zone"`
}
type Settings struct {
	Channels map[string]ChannelSettings
	Matrix   map[Event][]string
	Quiet    QuietHours
}

func decodeSettings(channels, matrix, quiet []byte) (Settings, error) {
	s := Settings{}
	for _, item := range []struct {
		b   []byte
		dst any
	}{{channels, &s.Channels}, {matrix, &s.Matrix}, {quiet, &s.Quiet}} {
		if len(item.b) > 0 {
			if err := json.Unmarshal(item.b, item.dst); err != nil {
				return s, fmt.Errorf("invalid notification settings: %w", err)
			}
		}
	}
	return s, nil
}
func (s Settings) topic(fallback string) string {
	if c, ok := s.Channels["ntfy"]; ok {
		if !c.Enabled {
			return ""
		}
		if c.Destination != "" {
			return c.Destination
		}
	}
	return fallback
}

// pushoverCredentials resolves the Pushover user key and application token. A user's own key wins, with
// their own application token; a user key without a token uses the operator's fallback application token
// (appToken, possibly empty). Without a user key, the deployment's default key (the owner's) applies only
// when the operator also provided a fallback token, and only to admins, or to everyone when defaultForAll is
// set. An explicitly disabled channel yields nothing. Callers treat an empty key or token as "not available".
func (s Settings) pushoverCredentials(appToken, defaultKey string, admin, defaultForAll bool) (key, token string) {
	c, ok := s.Channels["pushover"]
	if ok && !c.Enabled {
		return "", ""
	}
	if ok && c.Destination != "" {
		if c.Token != "" {
			return c.Destination, c.Token
		}
		return c.Destination, appToken
	}
	if appToken != "" && (admin || defaultForAll) {
		return defaultKey, appToken
	}
	return "", ""
}

// routes returns the channels for an event. available names the channels that have a destination for
// this user; with an empty matrix, approvals and failed runs go to all of them.
func (s Settings) routes(event Event, available []string) []string {
	if len(s.Matrix) == 0 {
		if event == ApprovalNeededEvent || event == RunFailedEvent {
			return available
		}
		return nil
	}
	var out []string
	for _, name := range s.Matrix[event] {
		if c, ok := s.Channels[name]; ok && c.Enabled {
			out = append(out, name)
		}
	}
	return out
}

// quietUntil returns the end of the current quiet period in absolute time.
func (q QuietHours) quietUntil(now time.Time) (time.Time, error) {
	if !q.Enabled {
		return time.Time{}, nil
	}
	loc, err := time.LoadLocation(q.TimeZone)
	if err != nil {
		return time.Time{}, err
	}
	start, err := time.Parse("15:04", q.Start)
	if err != nil {
		return time.Time{}, err
	}
	end, err := time.Parse("15:04", q.End)
	if err != nil {
		return time.Time{}, err
	}
	local := now.In(loc)
	minutes := local.Hour()*60 + local.Minute()
	a := start.Hour()*60 + start.Minute()
	b := end.Hour()*60 + end.Minute()
	if a == b {
		return time.Time{}, nil
	}
	inside := false
	day := 0
	if a < b {
		inside = minutes >= a && minutes < b
	} else {
		inside = minutes >= a || minutes < b
		if minutes >= a {
			day = 1
		}
	}
	if !inside {
		return time.Time{}, nil
	}
	until := time.Date(local.Year(), local.Month(), local.Day()+day, end.Hour(), end.Minute(), 0, 0, loc)
	if !until.After(now) || until.Hour() != end.Hour() || until.Minute() != end.Minute() {
		// DST: the end time can be ambiguous (fall back, time.Date picks the first occurrence) or
		// nonexistent (spring forward, time.Date shifts the wall clock). Anchor to the offset at now.
		name, offset := local.Zone()
		until = time.Date(local.Year(), local.Month(), local.Day()+day, end.Hour(), end.Minute(), 0, 0, time.FixedZone(name, offset))
	}
	return until, nil
}
