// Package settings stores and validates a user's appearance, voice and notification settings (ProfileService
// GetSettings and UpdateSettings). Notification channels, the event matrix and quiet hours live in
// notification_settings, the same rows the notifier reads, so a saved change applies to the next delivery;
// everything else is in users.preferences.
package settings

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/mail"
	"regexp"
	"slices"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	harnessv1 "github.com/mirceanton/a2a-harness/backend/gen/harness/v1"
	"github.com/mirceanton/a2a-harness/backend/internal/db"
	"github.com/mirceanton/a2a-harness/backend/internal/notify"
	"github.com/mirceanton/a2a-harness/backend/internal/voice"
)

var (
	themes         = []string{"dark", "light", "system"}
	densities      = []string{"comfortable", "compact"}
	interfaceFonts = []string{"system", "humanist", "serif", "mono"}
	uiScales       = []string{"90", "100", "110", "125"}

	accentPattern    = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)
	languagePattern  = regexp.MustCompile(`^[a-z]{2}(-[A-Z]{2})?$`)
	voicePattern     = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)
	pushoverKeyShape = regexp.MustCompile(`^[A-Za-z0-9]{30}$`) // user keys and application tokens alike
	topicShape       = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
)

// Defaults apply until the user saves.
const (
	defaultTheme         = "dark"
	defaultDensity       = "comfortable"
	defaultInterfaceFont = "system"
	defaultUIScale       = "100"
)

var channelOrder = []harnessv1.NotificationChannel{
	harnessv1.NotificationChannel_NOTIFICATION_CHANNEL_NTFY,
	harnessv1.NotificationChannel_NOTIFICATION_CHANNEL_PUSHOVER,
	harnessv1.NotificationChannel_NOTIFICATION_CHANNEL_EMAIL,
	harnessv1.NotificationChannel_NOTIFICATION_CHANNEL_WEB_PUSH,
}

var channelNames = map[harnessv1.NotificationChannel]string{
	harnessv1.NotificationChannel_NOTIFICATION_CHANNEL_NTFY:     "ntfy",
	harnessv1.NotificationChannel_NOTIFICATION_CHANNEL_PUSHOVER: "pushover",
	harnessv1.NotificationChannel_NOTIFICATION_CHANNEL_EMAIL:    "email",
	harnessv1.NotificationChannel_NOTIFICATION_CHANNEL_WEB_PUSH: "web_push",
}

var eventNames = map[harnessv1.NotificationEvent]notify.Event{
	harnessv1.NotificationEvent_NOTIFICATION_EVENT_APPROVAL_NEEDED: notify.ApprovalNeededEvent,
	harnessv1.NotificationEvent_NOTIFICATION_EVENT_RUN_FAILED:      notify.RunFailedEvent,
	harnessv1.NotificationEvent_NOTIFICATION_EVENT_RUN_FINISHED:    notify.RunFinishedEvent,
	harnessv1.NotificationEvent_NOTIFICATION_EVENT_PR_MERGED:       notify.PRMergedEvent,
	harnessv1.NotificationEvent_NOTIFICATION_EVENT_WEEKLY_USAGE:    notify.WeeklySummaryEvent,
}

// Service reads and writes a user's settings.
type Service struct {
	pool      *pgxpool.Pool
	queries   *db.Queries
	models    func(context.Context) []*harnessv1.Model
	connected func(context.Context, uuid.UUID) ([]string, error)
	voice     func(context.Context) voice.Capabilities
}

// prefs is the users.preferences keys this package owns; any other key is kept.
type prefs struct {
	Theme         string `json:"theme"`
	Accent        string `json:"accent_color"`
	Density       string `json:"density"`
	InterfaceFont string `json:"interface_font"`
	UIScale       string `json:"ui_scale"`
	DefaultModel  string `json:"default_model_id"`
	Language      string `json:"dictation_language"`
	Voice         string `json:"voice"`
	ReadAloud     bool   `json:"read_aloud"`
}

// Get returns the user's settings, with defaults for what was never saved.
func (s *Service) Get(ctx context.Context, userID uuid.UUID) (*harnessv1.Settings, error) {
	id := pgtype.UUID{Bytes: userID, Valid: true}
	user, err := s.queries.GetUser(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("load user: %w", err)
	}
	p := prefs{Theme: defaultTheme, Density: defaultDensity, InterfaceFont: defaultInterfaceFont, UIScale: defaultUIScale}
	if len(user.Preferences) > 0 {
		if err := json.Unmarshal(user.Preferences, &p); err != nil {
			return nil, fmt.Errorf("decode preferences: %w", err)
		}
	}
	// Keep stored preferences while a route is disabled. When enabled with a
	// different provider, surface the effective values; the next save stores them.
	audio := s.voice(ctx)
	if audio.Speech {
		p.Voice = audio.Voice(p.Voice)
	}
	if audio.Transcription {
		p.Language = audio.Language(p.Language)
	}
	var n notify.Settings
	row, err := s.queries.GetNotificationSettings(ctx, id)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
	case err != nil:
		return nil, fmt.Errorf("load notification settings: %w", err)
	default:
		if n, err = notify.DecodeSettings(row.Channels, row.EventMatrix, row.QuietHours); err != nil {
			return nil, err
		}
	}
	connected, _ := s.connected(ctx, userID) // status only; a failure must not hide the settings
	return toProto(p, n, connected), nil
}

// Update validates and replaces the user's settings (full replace, the proto has no field mask) and returns what
// was stored. Invalid input is a CodeInvalidArgument error and nothing is saved.
func (s *Service) Update(ctx context.Context, userID uuid.UUID, in *harnessv1.Settings) (*harnessv1.Settings, error) {
	if in == nil {
		return nil, invalid("settings are required")
	}
	p, err := s.validatePrefs(ctx, in)
	if err != nil {
		return nil, err
	}
	n, err := validateNotifications(in)
	if err != nil {
		return nil, err
	}
	id := pgtype.UUID{Bytes: userID, Valid: true}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := s.queries.WithTx(tx)
	user, err := q.GetUser(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("load user: %w", err)
	}
	merged := map[string]json.RawMessage{}
	if len(user.Preferences) > 0 {
		if err = json.Unmarshal(user.Preferences, &merged); err != nil {
			return nil, fmt.Errorf("decode preferences: %w", err)
		}
	}
	owned, err := json.Marshal(p)
	if err != nil {
		return nil, err
	}
	if err = json.Unmarshal(owned, &merged); err != nil {
		return nil, err
	}
	raw, err := json.Marshal(merged)
	if err != nil {
		return nil, err
	}
	if err = q.SetUserPreferences(ctx, db.SetUserPreferencesParams{ID: id, Preferences: raw}); err != nil {
		return nil, err
	}
	// SetUserPreferences locks the user row. Preserve the write-only Pushover user key and application token
	// from the latest committed settings unless the caller supplied a replacement or cleared them.
	push := n.Channels["pushover"]
	if (push.Destination == "" || push.Token == "") && !slices.ContainsFunc(in.Channels, func(c *harnessv1.ChannelSettings) bool {
		return c.GetChannel() == harnessv1.NotificationChannel_NOTIFICATION_CHANNEL_PUSHOVER && c.GetClearPushoverKey()
	}) {
		row, err := q.GetNotificationSettings(ctx, id)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return nil, err
		}
		previous, err := notify.DecodeSettings(row.Channels, nil, nil)
		if err != nil {
			return nil, err
		}
		if push.Destination == "" {
			push.Destination = previous.Channels["pushover"].Destination
		}
		if push.Token == "" {
			push.Token = previous.Channels["pushover"].Token
		}
		n.Channels["pushover"] = push
	}
	channels, matrix, quiet, err := n.Encode()
	if err != nil {
		return nil, err
	}
	if _, err = q.UpsertNotificationSettings(ctx, db.UpsertNotificationSettingsParams{UserID: id, Channels: channels, EventMatrix: matrix, QuietHours: quiet}); err != nil {
		return nil, err
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	connected, _ := s.connected(ctx, userID)
	return toProto(p, n, connected), nil
}

func (s *Service) validatePrefs(ctx context.Context, in *harnessv1.Settings) (prefs, error) {
	p := prefs{
		Theme: in.Theme, Accent: in.AccentColor, Density: in.Density, DefaultModel: in.DefaultModelId,
		InterfaceFont: in.InterfaceFont, UIScale: in.UiScale,
		Language: in.DictationLanguage, Voice: in.Voice, ReadAloud: in.ReadAloud,
	}
	if p.Theme == "" {
		p.Theme = defaultTheme
	}
	if p.Density == "" {
		p.Density = defaultDensity
	}
	if p.InterfaceFont == "" {
		p.InterfaceFont = defaultInterfaceFont
	}
	if p.UIScale == "" {
		p.UIScale = defaultUIScale
	}
	if !slices.Contains(themes, p.Theme) {
		return p, invalid("theme must be one of %v", themes)
	}
	if !slices.Contains(densities, p.Density) {
		return p, invalid("density must be one of %v", densities)
	}
	if !slices.Contains(interfaceFonts, p.InterfaceFont) {
		return p, invalid("interface font must be one of %v", interfaceFonts)
	}
	if !slices.Contains(uiScales, p.UIScale) {
		return p, invalid("UI scale must be one of %v", uiScales)
	}
	if p.Accent != "" && !accentPattern.MatchString(p.Accent) {
		return p, invalid("accent color must be #RRGGBB")
	}
	audio := s.voice(ctx)
	if p.Voice != "" && (!voicePattern.MatchString(p.Voice) || (audio.Speech && !slices.Contains(audio.Voices, p.Voice))) {
		return p, invalid("voice %q is not available", p.Voice)
	}
	if audio.Speech && p.Voice == "" {
		p.Voice = audio.DefaultVoice
	}
	if p.Language != "" && (!languagePattern.MatchString(p.Language) || (audio.Transcription && audio.Language(p.Language) == "")) {
		return p, invalid("unknown dictation language %q", p.Language)
	}
	if audio.Transcription {
		p.Language = audio.Language(p.Language)
	}
	if p.DefaultModel != "" {
		var ok bool
		for _, m := range s.models(ctx) {
			if m.GetId() == p.DefaultModel {
				ok = true
				break
			}
		}
		if !ok {
			return p, invalid("model %q is not available", p.DefaultModel)
		}
	}
	return p, nil
}

func validateNotifications(in *harnessv1.Settings) (notify.Settings, error) {
	n := notify.Settings{Channels: map[string]notify.ChannelSettings{}, Matrix: map[notify.Event][]string{}}
	seen := map[harnessv1.NotificationChannel]bool{}
	for _, c := range in.Channels {
		name, ok := channelNames[c.GetChannel()]
		if !ok {
			return n, invalid("unknown notification channel")
		}
		if seen[c.Channel] {
			return n, invalid("channel %s is listed twice", name)
		}
		seen[c.Channel] = true
		if err := validateDestination(name, c); err != nil {
			return n, err
		}
		n.Channels[name] = notify.ChannelSettings{Enabled: c.Enabled, Destination: c.Destination, Token: c.PushoverToken}
	}
	// A channel the client left out keeps its default, stored explicitly so later deployment changes do not move it.
	for _, ch := range channelOrder {
		if name := channelNames[ch]; !seen[ch] {
			n.Channels[name] = notify.ChannelSettings{Enabled: ch == harnessv1.NotificationChannel_NOTIFICATION_CHANNEL_NTFY}
		}
	}
	routed := map[harnessv1.NotificationEvent]bool{}
	for _, r := range in.NotificationRoutes {
		event, ok := eventNames[r.GetEvent()]
		if !ok {
			return n, invalid("unknown notification event")
		}
		if routed[r.Event] {
			return n, invalid("event %s is listed twice", event)
		}
		routed[r.Event] = true
		var names []string
		for _, ch := range r.Channels {
			name, ok := channelNames[ch]
			if !ok {
				return n, invalid("unknown notification channel for %s", event)
			}
			if slices.Contains(names, name) {
				return n, invalid("channel %s is listed twice for %s", name, event)
			}
			names = append(names, name)
		}
		n.Matrix[event] = names
	}
	// Every event gets an entry: an empty matrix means "defaults" to the notifier, and a user who switched
	// everything off must stay switched off.
	for _, event := range notify.Events {
		if _, ok := n.Matrix[event]; !ok {
			n.Matrix[event] = []string{}
		}
	}
	if q := in.QuietHours; q != nil {
		n.Quiet = notify.QuietHours{Enabled: q.Enabled, Start: q.Start, End: q.End, TimeZone: q.TimeZone}
	}
	if err := n.Quiet.Validate(); err != nil {
		return n, invalid("%s", err)
	}
	return n, nil
}

func validateDestination(name string, c *harnessv1.ChannelSettings) error {
	d := c.Destination
	if c.ClearPushoverKey && (name != "pushover" || d != "" || c.PushoverToken != "") {
		return invalid("clear Pushover credentials cannot be combined with a replacement")
	}
	if c.PushoverToken != "" && name != "pushover" {
		return invalid("only Pushover has an application token")
	}
	if c.PushoverToken != "" && !pushoverKeyShape.MatchString(c.PushoverToken) {
		return invalid("pushover application token must be 30 letters or digits")
	}
	switch {
	case d == "":
	case name == "ntfy" && !topicShape.MatchString(d):
		return invalid("ntfy topic may only contain letters, digits, - and _ (up to 64)")
	case name == "pushover" && !pushoverKeyShape.MatchString(d):
		return invalid("pushover user key must be 30 letters or digits")
	case name == "email":
		if a, err := mail.ParseAddress(d); err != nil || a.Address != d {
			return invalid("email address is not valid")
		}
	case name == "web_push":
		return invalid("web push devices are registered by the browser, not entered here")
	}
	return nil
}

func toProto(p prefs, n notify.Settings, connected []string) *harnessv1.Settings {
	out := &harnessv1.Settings{
		Theme: p.Theme, AccentColor: p.Accent, Density: p.Density, DefaultModelId: p.DefaultModel,
		InterfaceFont: p.InterfaceFont, UiScale: p.UIScale,
		DictationLanguage: p.Language, Voice: p.Voice, ReadAloud: p.ReadAloud,
		QuietHours: &harnessv1.QuietHours{Enabled: n.Quiet.Enabled, Start: n.Quiet.Start, End: n.Quiet.End, TimeZone: n.Quiet.TimeZone},
	}
	for _, ch := range channelOrder {
		name := channelNames[ch]
		c, stored := n.Channels[name]
		if !stored {
			c.Enabled = ch == harnessv1.NotificationChannel_NOTIFICATION_CHANNEL_NTFY
		}
		hasKey := name == "pushover" && c.Destination != ""
		hasToken := name == "pushover" && c.Token != ""
		if name == "pushover" {
			c.Destination = ""
		}
		out.Channels = append(out.Channels, &harnessv1.ChannelSettings{
			Channel: ch, Enabled: c.Enabled, Destination: c.Destination, Connected: slices.Contains(connected, name),
			HasPushoverKey: hasKey, HasPushoverToken: hasToken,
		})
	}
	for _, event := range []harnessv1.NotificationEvent{
		harnessv1.NotificationEvent_NOTIFICATION_EVENT_APPROVAL_NEEDED,
		harnessv1.NotificationEvent_NOTIFICATION_EVENT_RUN_FAILED,
		harnessv1.NotificationEvent_NOTIFICATION_EVENT_RUN_FINISHED,
		harnessv1.NotificationEvent_NOTIFICATION_EVENT_PR_MERGED,
		harnessv1.NotificationEvent_NOTIFICATION_EVENT_WEEKLY_USAGE,
	} {
		names, set := n.Matrix[eventNames[event]]
		if len(n.Matrix) == 0 && (event == harnessv1.NotificationEvent_NOTIFICATION_EVENT_APPROVAL_NEEDED || event == harnessv1.NotificationEvent_NOTIFICATION_EVENT_RUN_FAILED) {
			names, set = []string{"ntfy"}, true // what the notifier does for a user who never saved a matrix
		}
		route := &harnessv1.NotificationRoute{Event: event}
		if set {
			for _, ch := range channelOrder {
				if slices.Contains(names, channelNames[ch]) {
					route.Channels = append(route.Channels, ch)
				}
			}
		}
		out.NotificationRoutes = append(out.NotificationRoutes, route)
	}
	return out
}

func invalid(format string, args ...any) error {
	return connect.NewError(connect.CodeInvalidArgument, fmt.Errorf(format, args...).Error())
}
