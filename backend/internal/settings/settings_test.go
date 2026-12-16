package settings

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"testing"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	harnessv1 "github.com/mirceanton/a2a-harness/backend/gen/harness/v1"
	"github.com/mirceanton/a2a-harness/backend/internal/database"
	"github.com/mirceanton/a2a-harness/backend/internal/db"
	"github.com/mirceanton/a2a-harness/backend/internal/notify"
	"github.com/mirceanton/a2a-harness/backend/internal/voice"
)

func newService(t *testing.T) (*Service, uuid.UUID, *db.Queries) {
	t.Helper()
	dsn := os.Getenv("HARNESS_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set HARNESS_TEST_DATABASE_URL for PostgreSQL integration tests")
	}
	ctx := context.Background()
	admin, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := "settings_" + uuid.NewString()[:8]
	if _, err = admin.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = admin.Exec(ctx, "DROP SCHEMA "+schema+" CASCADE"); admin.Close() })
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	if err = database.Migrate(ctx, u.String(), "up"); err != nil {
		t.Fatal(err)
	}
	pool, err := pgxpool.New(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	queries := db.New(pool)
	user, err := queries.CreateUser(ctx, db.CreateUserParams{KeycloakSubject: uuid.NewString(), DisplayName: "t", Email: "t@example.com"})
	if err != nil {
		t.Fatal(err)
	}
	svc := &Service{
		pool: pool, queries: queries,
		models:    func(context.Context) []*harnessv1.Model { return []*harnessv1.Model{{Id: "gpt-a"}, {Id: "claude-b"}} },
		connected: func(context.Context, uuid.UUID) ([]string, error) { return []string{"ntfy"}, nil },
		voice: func(context.Context) voice.Capabilities {
			return voice.Capabilities{Speech: true, Transcription: true, Voices: []string{"af_heart", "af_bella"}, DefaultVoice: "af_heart", Languages: []string{"en", "ro"}}
		},
	}
	return svc, uuid.UUID(user.ID.Bytes), queries
}

func full() *harnessv1.Settings {
	return &harnessv1.Settings{
		Theme: "light", AccentColor: "#ff8800", Density: "compact", DefaultModelId: "claude-b",
		InterfaceFont: "serif", UiScale: "110",
		DictationLanguage: "ro", Voice: "af_bella", ReadAloud: true,
		Channels: []*harnessv1.ChannelSettings{
			{Channel: harnessv1.NotificationChannel_NOTIFICATION_CHANNEL_NTFY, Enabled: true, Destination: "my-topic"},
			{Channel: harnessv1.NotificationChannel_NOTIFICATION_CHANNEL_PUSHOVER, Enabled: true, Destination: "abcdefghijklmnopqrstuvwxyz0123", PushoverToken: "zyxwvutsrqponmlkjihgfedcba9876"},
			{Channel: harnessv1.NotificationChannel_NOTIFICATION_CHANNEL_EMAIL, Enabled: true, Destination: "me@example.com"},
		},
		NotificationRoutes: []*harnessv1.NotificationRoute{
			{Event: harnessv1.NotificationEvent_NOTIFICATION_EVENT_APPROVAL_NEEDED, Channels: []harnessv1.NotificationChannel{harnessv1.NotificationChannel_NOTIFICATION_CHANNEL_PUSHOVER, harnessv1.NotificationChannel_NOTIFICATION_CHANNEL_NTFY}},
			{Event: harnessv1.NotificationEvent_NOTIFICATION_EVENT_RUN_FINISHED, Channels: []harnessv1.NotificationChannel{harnessv1.NotificationChannel_NOTIFICATION_CHANNEL_EMAIL}},
		},
		QuietHours: &harnessv1.QuietHours{Enabled: true, Start: "22:00", End: "07:30", TimeZone: "Europe/Bucharest"},
	}
}

func TestDefaultsBeforeAnySave(t *testing.T) {
	svc, id, _ := newService(t)
	got, err := svc.Get(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	if got.Theme != "dark" || got.Density != "comfortable" || got.Voice != "af_heart" || got.ReadAloud || got.DefaultModelId != "" {
		t.Fatalf("defaults: %+v", got)
	}
	if got.InterfaceFont != "system" || got.UiScale != "100" {
		t.Fatalf("appearance defaults: %+v", got)
	}
	if len(got.Channels) != 4 || !got.Channels[0].Enabled || !got.Channels[0].Connected || got.Channels[1].Enabled {
		t.Fatalf("channels: %v", got.Channels)
	}
	if len(got.NotificationRoutes) != 5 || len(got.NotificationRoutes[0].Channels) != 1 || len(got.NotificationRoutes[1].Channels) != 1 || len(got.NotificationRoutes[2].Channels) != 0 {
		t.Fatalf("routes: %v", got.NotificationRoutes)
	}
	if got.QuietHours.Enabled {
		t.Fatal("quiet hours must default off")
	}
}

func TestLegacyVoicePreferencesFollowProvider(t *testing.T) {
	svc, id, q := newService(t)
	ctx := t.Context()
	if err := q.SetUserPreferences(ctx, db.SetUserPreferencesParams{
		ID:          pgtype.UUID{Bytes: id, Valid: true},
		Preferences: []byte(`{"voice":"alloy","dictation_language":"en-US","read_aloud":true}`),
	}); err != nil {
		t.Fatal(err)
	}
	got, err := svc.Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if got.Voice != "af_heart" || got.DictationLanguage != "en" || !got.ReadAloud {
		t.Fatalf("legacy preferences: %+v", got)
	}
	if _, err := svc.Update(ctx, id, got); err != nil {
		t.Fatal(err)
	}
	user, err := q.GetUser(ctx, pgtype.UUID{Bytes: id, Valid: true})
	if err != nil {
		t.Fatal(err)
	}
	var stored prefs
	if err := json.Unmarshal(user.Preferences, &stored); err != nil || stored.Voice != "af_heart" || stored.Language != "en" {
		t.Fatalf("migrated preferences: %s (%v)", user.Preferences, err)
	}
}

func TestSaveAndLoadEverySetting(t *testing.T) {
	svc, id, queries := newService(t)
	ctx := context.Background()
	in := full()
	saved, err := svc.Update(ctx, id, in)
	if err != nil {
		t.Fatal(err)
	}
	loaded, err := svc.Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	for name, got := range map[string]*harnessv1.Settings{"update": saved, "get": loaded} {
		if got.Theme != "light" || got.AccentColor != "#ff8800" || got.Density != "compact" {
			t.Errorf("%s appearance: %+v", name, got)
		}
		if got.InterfaceFont != "serif" || got.UiScale != "110" {
			t.Errorf("%s font/scale: %+v", name, got)
		}
		if got.DefaultModelId != "claude-b" || got.DictationLanguage != "ro" || got.Voice != "af_bella" || !got.ReadAloud {
			t.Errorf("%s model/voice: %+v", name, got)
		}
		byChannel := map[harnessv1.NotificationChannel]*harnessv1.ChannelSettings{}
		for _, c := range got.Channels {
			byChannel[c.Channel] = c
		}
		if c := byChannel[harnessv1.NotificationChannel_NOTIFICATION_CHANNEL_PUSHOVER]; !c.Enabled || c.Destination != "" || c.PushoverToken != "" || !c.HasPushoverKey || !c.HasPushoverToken {
			t.Errorf("%s pushover: %v", name, c)
		}
		if c := byChannel[harnessv1.NotificationChannel_NOTIFICATION_CHANNEL_EMAIL]; !c.Enabled || c.Destination != "me@example.com" || c.Connected {
			t.Errorf("%s email: %v", name, c)
		}
		if c := byChannel[harnessv1.NotificationChannel_NOTIFICATION_CHANNEL_NTFY]; !c.Connected || c.Destination != "my-topic" {
			t.Errorf("%s ntfy: %v", name, c)
		}
		if got.NotificationRoutes[0].Event != harnessv1.NotificationEvent_NOTIFICATION_EVENT_APPROVAL_NEEDED || len(got.NotificationRoutes[0].Channels) != 2 ||
			got.NotificationRoutes[0].Channels[0] != harnessv1.NotificationChannel_NOTIFICATION_CHANNEL_NTFY {
			t.Errorf("%s approval route (canonical order): %v", name, got.NotificationRoutes[0])
		}
		if len(got.NotificationRoutes[1].Channels) != 0 { // run failed was not routed: saved as "nowhere", not defaults
			t.Errorf("%s run_failed: %v", name, got.NotificationRoutes[1])
		}
		if q := got.QuietHours; !q.Enabled || q.Start != "22:00" || q.End != "07:30" || q.TimeZone != "Europe/Bucharest" {
			t.Errorf("%s quiet hours: %v", name, q)
		}
	}
	// The notifier reads the same row.
	row, err := queries.GetNotificationSettings(ctx, pgtype.UUID{Bytes: id, Valid: true})
	if err != nil {
		t.Fatal(err)
	}
	n, err := notify.DecodeSettings(row.Channels, row.EventMatrix, row.QuietHours)
	if err != nil {
		t.Fatal(err)
	}
	if len(n.Matrix[notify.ApprovalNeededEvent]) != 2 || len(n.Matrix) != 5 || n.Quiet.TimeZone != "Europe/Bucharest" || n.Channels["ntfy"].Destination != "my-topic" {
		t.Fatalf("notifier view: %+v", n)
	}
	// A second save replaces, it does not merge.
	in.Theme, in.ReadAloud, in.NotificationRoutes, in.QuietHours = "system", false, nil, nil
	again, err := svc.Update(ctx, id, in)
	if err != nil {
		t.Fatal(err)
	}
	if again.Theme != "system" || again.ReadAloud || again.QuietHours.Enabled {
		t.Fatalf("replace: %+v", again)
	}
	for _, r := range again.NotificationRoutes {
		if len(r.Channels) != 0 {
			t.Fatalf("switched-off matrix must stay off: %v", r)
		}
	}
}

func TestUpdateKeepsOtherPreferences(t *testing.T) {
	svc, id, queries := newService(t)
	ctx := context.Background()
	if err := queries.SetUserPreferences(ctx, db.SetUserPreferencesParams{ID: pgtype.UUID{Bytes: id, Valid: true}, Preferences: []byte(`{"sidebar":"collapsed"}`)}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Update(ctx, id, full()); err != nil {
		t.Fatal(err)
	}
	user, err := queries.GetUser(ctx, pgtype.UUID{Bytes: id, Valid: true})
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err = json.Unmarshal(user.Preferences, &got); err != nil {
		t.Fatal(err)
	}
	if got["sidebar"] != "collapsed" || got["theme"] != "light" {
		t.Fatalf("preferences: %s", user.Preferences)
	}
}

func TestInvalidUpdatesAreRejectedAndNothingIsSaved(t *testing.T) {
	svc, id, _ := newService(t)
	ctx := context.Background()
	if _, err := svc.Update(ctx, id, full()); err != nil {
		t.Fatal(err)
	}
	ntfy := harnessv1.NotificationChannel_NOTIFICATION_CHANNEL_NTFY
	for name, mutate := range map[string]func(*harnessv1.Settings){
		"theme":                 func(s *harnessv1.Settings) { s.Theme = "neon" },
		"density":               func(s *harnessv1.Settings) { s.Density = "tiny" },
		"interface font":        func(s *harnessv1.Settings) { s.InterfaceFont = "comic-sans" },
		"ui scale":              func(s *harnessv1.Settings) { s.UiScale = "150" },
		"accent":                func(s *harnessv1.Settings) { s.AccentColor = "teal" },
		"model":                 func(s *harnessv1.Settings) { s.DefaultModelId = "not-allowed" },
		"language":              func(s *harnessv1.Settings) { s.DictationLanguage = "xx" },
		"language region":       func(s *harnessv1.Settings) { s.DictationLanguage = "en_US" },
		"voice":                 func(s *harnessv1.Settings) { s.Voice = "darth" },
		"ntfy topic":            func(s *harnessv1.Settings) { s.Channels[0].Destination = "a b/c" },
		"pushover key":          func(s *harnessv1.Settings) { s.Channels[1].Destination = "short" },
		"email":                 func(s *harnessv1.Settings) { s.Channels[2].Destination = "not-an-address" },
		"pushover token":        func(s *harnessv1.Settings) { s.Channels[1].PushoverToken = "short" },
		"token on other":        func(s *harnessv1.Settings) { s.Channels[0].PushoverToken = "zyxwvutsrqponmlkjihgfedcba9876" },
		"clear key and replace": func(s *harnessv1.Settings) { s.Channels[1].ClearPushoverKey = true },
		"clear and new token": func(s *harnessv1.Settings) {
			s.Channels[1].Destination = ""
			s.Channels[1].ClearPushoverKey = true
		},
		"duplicate chan": func(s *harnessv1.Settings) {
			s.Channels = append(s.Channels, &harnessv1.ChannelSettings{Channel: ntfy})
		},
		"unknown channel": func(s *harnessv1.Settings) { s.Channels = append(s.Channels, &harnessv1.ChannelSettings{}) },
		"unknown event": func(s *harnessv1.Settings) {
			s.NotificationRoutes[0].Event = harnessv1.NotificationEvent_NOTIFICATION_EVENT_UNSPECIFIED
		},
		"duplicate event": func(s *harnessv1.Settings) {
			s.NotificationRoutes = append(s.NotificationRoutes, s.NotificationRoutes[0])
		},
		"route channel": func(s *harnessv1.Settings) { s.NotificationRoutes[0].Channels = []harnessv1.NotificationChannel{99} },
		"duplicate route": func(s *harnessv1.Settings) {
			s.NotificationRoutes[0].Channels = []harnessv1.NotificationChannel{ntfy, ntfy}
		},
		"quiet zone":       func(s *harnessv1.Settings) { s.QuietHours.TimeZone = "Mars/Olympus" },
		"quiet zone empty": func(s *harnessv1.Settings) { s.QuietHours.TimeZone = "" },
		"quiet format":     func(s *harnessv1.Settings) { s.QuietHours.Start = "10pm" },
		"quiet range":      func(s *harnessv1.Settings) { s.QuietHours.End = "24:00" },
		"quiet same":       func(s *harnessv1.Settings) { s.QuietHours.End = s.QuietHours.Start },
	} {
		in := full()
		mutate(in)
		_, err := svc.Update(ctx, id, in)
		var ce *connect.Error
		if !errors.As(err, &ce) || ce.Code() != connect.CodeInvalidArgument {
			t.Errorf("%s: want invalid argument, got %v", name, err)
		}
	}
	if _, err := svc.Update(ctx, id, nil); err == nil {
		t.Error("nil settings accepted")
	}
	got, err := svc.Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if got.Theme != "light" || got.DefaultModelId != "claude-b" {
		t.Fatalf("a rejected update changed the stored settings: %+v", got)
	}
}

func TestPushoverKeyIsWriteOnlyAndExplicitlyClearable(t *testing.T) {
	svc, id, q := newService(t)
	ctx := t.Context()
	in := full()
	key := in.Channels[1].Destination
	token := in.Channels[1].PushoverToken
	check := func(settings *harnessv1.Settings, wantStored string) {
		t.Helper()
		wantToken := ""
		if wantStored != "" {
			wantToken = token
		}
		if c := settings.Channels[1]; c.Destination != "" || c.PushoverToken != "" || c.HasPushoverKey != (wantStored != "") || c.HasPushoverToken != (wantToken != "") {
			t.Fatal("settings did not redact the key and token or report their presence")
		}
		row, err := q.GetNotificationSettings(ctx, pgtype.UUID{Bytes: id, Valid: true})
		if err != nil {
			t.Fatal(err)
		}
		got, err := notify.DecodeSettings(row.Channels, row.EventMatrix, row.QuietHours)
		if err != nil || got.Channels["pushover"].Destination != wantStored || got.Channels["pushover"].Token != wantToken {
			t.Fatal("stored Pushover key or token is incorrect")
		}
	}
	saved, err := svc.Update(ctx, id, in)
	if err != nil {
		t.Fatal(err)
	}
	check(saved, key)
	saved, err = svc.Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	check(saved, key)
	saved.Theme = "dark"
	saved.Channels[2].Destination = "" // clearing the email override falls back to sign-in email
	saved, err = svc.Update(ctx, id, saved)
	if err != nil {
		t.Fatal(err)
	}
	check(saved, key)
	saved.Channels[1].ClearPushoverKey = true
	saved, err = svc.Update(ctx, id, saved)
	if err != nil {
		t.Fatal(err)
	}
	check(saved, "")
}

func TestPushoverTokenAndKeyAreKeptIndependently(t *testing.T) {
	svc, id, q := newService(t)
	ctx := t.Context()
	stored := func() (key, token string) {
		t.Helper()
		row, err := q.GetNotificationSettings(ctx, pgtype.UUID{Bytes: id, Valid: true})
		if err != nil {
			t.Fatal(err)
		}
		got, err := notify.DecodeSettings(row.Channels, row.EventMatrix, row.QuietHours)
		if err != nil {
			t.Fatal(err)
		}
		return got.Channels["pushover"].Destination, got.Channels["pushover"].Token
	}
	in := full()
	in.Channels[1].PushoverToken = ""
	saved, err := svc.Update(ctx, id, in)
	if err != nil {
		t.Fatal(err)
	}
	if c := saved.Channels[1]; !c.HasPushoverKey || c.HasPushoverToken {
		t.Fatalf("key only: %v", c)
	}
	// Supplying only a token keeps the stored key; supplying only a key keeps the stored token.
	in = full()
	in.Channels[1].Destination = ""
	if _, err = svc.Update(ctx, id, in); err != nil {
		t.Fatal(err)
	}
	if k, tk := stored(); k != "abcdefghijklmnopqrstuvwxyz0123" || tk != "zyxwvutsrqponmlkjihgfedcba9876" {
		t.Fatalf("token-only update: %q %q", k, tk)
	}
	in = full()
	in.Channels[1].Destination, in.Channels[1].PushoverToken = "0123456789abcdefghijklmnopqrst", ""
	if _, err = svc.Update(ctx, id, in); err != nil {
		t.Fatal(err)
	}
	if k, tk := stored(); k != "0123456789abcdefghijklmnopqrst" || tk != "zyxwvutsrqponmlkjihgfedcba9876" {
		t.Fatalf("key-only update: %q %q", k, tk)
	}
	// Clearing removes both.
	in = full()
	in.Channels[1].Destination, in.Channels[1].PushoverToken, in.Channels[1].ClearPushoverKey = "", "", true
	if _, err = svc.Update(ctx, id, in); err != nil {
		t.Fatal(err)
	}
	if k, tk := stored(); k != "" || tk != "" {
		t.Fatalf("clear: %q %q", k, tk)
	}
}

func TestDisabledQuietHoursAreNotValidatedAndNoModelMeansNone(t *testing.T) {
	svc, id, _ := newService(t)
	in := full()
	in.DefaultModelId = ""
	in.QuietHours = &harnessv1.QuietHours{Enabled: false, Start: "junk"}
	got, err := svc.Update(context.Background(), id, in)
	if err != nil {
		t.Fatal(err)
	}
	if got.DefaultModelId != "" || got.QuietHours.Enabled {
		t.Fatalf("%+v", got)
	}
}
