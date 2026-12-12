package notify

import (
	"encoding/json"
	"errors"
	"regexp"
	"time"
)

// Events lists every event a user can route, in display order.
var Events = []Event{ApprovalNeededEvent, RunFailedEvent, RunFinishedEvent, PRMergedEvent, WeeklySummaryEvent}

// DecodeSettings reads the notification_settings JSON columns (used by the settings API).
func DecodeSettings(channels, matrix, quiet []byte) (Settings, error) {
	return decodeSettings(channels, matrix, quiet)
}

// Encode writes the notification_settings JSON columns.
func (s Settings) Encode() (channels, matrix, quiet []byte, err error) {
	if channels, err = json.Marshal(s.Channels); err != nil {
		return nil, nil, nil, err
	}
	if matrix, err = json.Marshal(s.Matrix); err != nil {
		return nil, nil, nil, err
	}
	quiet, err = json.Marshal(s.Quiet)
	return channels, matrix, quiet, err
}

var clock = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)

// Validate checks an enabled interval: HH:MM bounds that differ and an IANA zone. A disabled interval is not
// checked, so a user can keep half-edited values.
func (q QuietHours) Validate() error {
	if !q.Enabled {
		return nil
	}
	if !clock.MatchString(q.Start) || !clock.MatchString(q.End) {
		return errors.New("quiet hours start and end must be HH:MM")
	}
	if q.Start == q.End {
		return errors.New("quiet hours start and end must differ")
	}
	if q.TimeZone == "" || q.TimeZone == "Local" {
		return errors.New("quiet hours need an IANA time zone")
	}
	if _, err := time.LoadLocation(q.TimeZone); err != nil {
		return errors.New("unknown quiet hours time zone")
	}
	return nil
}
