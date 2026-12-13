package notify

import (
	"bytes"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/textproto"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/mirceanton/a2a-harness/backend/internal/db"
)

func captureLogs() (*slog.Logger, *bytes.Buffer) {
	var buf bytes.Buffer
	return slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})), &buf
}

// rejectingSMTP accepts everything except MAIL FROM, which it answers like Migadu does for an alias.
func rejectingSMTP(t *testing.T, mailReply string) (string, string) {
	t.Helper()
	listener, err := new(net.ListenConfig).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				defer func() { _ = conn.Close() }()
				_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
				lines := textproto.NewConn(conn)
				_ = lines.PrintfLine("220 harness.test")
				for {
					line, err := lines.ReadLine()
					if err != nil {
						return
					}
					switch command, _, _ := strings.Cut(line, " "); command {
					case "EHLO":
						_ = lines.PrintfLine("250 harness.test")
					case "MAIL":
						_ = lines.PrintfLine("%s", mailReply)
					case "QUIT":
						_ = lines.PrintfLine("221 bye")
						return
					default:
						_ = lines.PrintfLine("500 unsupported")
					}
				}
			}()
		}
	}()
	host, port, _ := net.SplitHostPort(listener.Addr().String())
	return host, port
}

func TestSMTPSenderRejectionIsClassifiedLoggedAndExplained(t *testing.T) {
	_, q := newNotifyDB(t)
	ctx := t.Context()
	user, err := q.CreateUser(ctx, db.CreateUserParams{KeycloakSubject: "mail-fail", Email: "owner@example.test"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = q.UpsertNotificationSettings(ctx, db.UpsertNotificationSettingsParams{
		UserID: user.ID, Channels: []byte(`{"email":{"enabled":true}}`), EventMatrix: []byte(`{}`), QuietHours: []byte(`{}`),
	}); err != nil {
		t.Fatal(err)
	}
	host, port := rejectingSMTP(t, "550 5.7.1 sender address rejected: not allowed")
	logger, logs := captureLogs()
	s := &Service{queries: q, logger: logger, channels: map[string]Channel{
		"email": &SMTP{Host: host, Port: port, TLSMode: "none", From: "agents@example.test"},
	}}
	err = s.Test(ctx, uuid.UUID(user.ID.Bytes), "email")
	var de *DeliveryError
	var permanent *PermanentError
	if !errors.As(err, &de) || !errors.As(err, &permanent) || de.Stage != "mail_from" || de.Code != 550 || de.Enhanced != "5.7.1" {
		t.Fatalf("classification: %#v %v", de, err)
	}
	if got := UserMessage(err); got != "The mail server rejected the sender address." {
		t.Fatalf("user message: %q", got)
	}
	out := logs.String()
	for _, want := range []string{"level=WARN", "channel=email", "stage=mail_from", "status=550", "enhanced_status=5.7.1", "permanent=true"} {
		if !strings.Contains(out, want) {
			t.Errorf("log lacks %q:\n%s", want, out)
		}
	}
	for _, leak := range []string{"owner@example.test", "agents@example.test", "not allowed", "Notifications are working"} {
		if strings.Contains(out, leak) || strings.Contains(UserMessage(err), leak) {
			t.Errorf("log or message leaks %q:\n%s", leak, out)
		}
	}
}

func TestUserMessages(t *testing.T) {
	for _, tt := range []struct {
		err  error
		want string
	}{
		{&DeliveryError{Stage: "auth"}, "The mail server rejected the login."},
		{&DeliveryError{Stage: "rcpt", Code: 550}, "The mail server rejected the recipient address."},
		{&DeliveryError{Stage: "dial"}, "Could not connect to the notification server."},
		{&DeliveryError{Stage: "response", Code: 401}, "The notification service rejected the credentials."},
		{&DeliveryError{Stage: "push", Code: 403}, "The push service rejected this server's identity."},
		{errChannelNotConfigured, "That channel is not set up for your account yet."},
		{errors.New("whatever 10.0.0.1"), "Notification delivery failed."},
	} {
		if got := UserMessage(tt.err); got != tt.want {
			t.Errorf("%v: %q want %q", tt.err, got, tt.want)
		}
	}
}

func TestWebPushFailuresAreLoggedWithoutTheEndpoint(t *testing.T) {
	_, q := newNotifyDB(t)
	ctx := t.Context()
	owner, err := q.CreateUser(ctx, db.CreateUserParams{KeycloakSubject: "push-fail"})
	if err != nil {
		t.Fatal(err)
	}
	ownerID := uuid.UUID(owner.ID.Bytes)
	_, p256dh, auth := newTestSubscription(t)
	w := newTestVAPID(t)
	mockPushServer(t, w, func(rw http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/gone":
			rw.WriteHeader(http.StatusGone)
		default:
			rw.WriteHeader(http.StatusForbidden)
			_, _ = rw.Write([]byte(`{"error":{"message":"the VAPID credentials do not match the subscription key https://fcm.googleapis.com/secret-token-path"}}`))
		}
	})
	logger, logs := captureLogs()
	s := &Service{queries: q, push: w, logger: logger}
	if _, err = q.UpsertNotificationSettings(ctx, db.UpsertNotificationSettingsParams{
		UserID: owner.ID, Channels: []byte(`{"web_push":{"enabled":true}}`), EventMatrix: []byte(`{}`), QuietHours: []byte(`{}`),
	}); err != nil {
		t.Fatal(err)
	}
	const provider = "https://fcm.googleapis.com"
	// A rejected VAPID identity: WARN with host, status and the short reason; the endpoint path is not logged.
	if err = s.RegisterPushDevice(ctx, ownerID, provider+"/secret-token-path", p256dh, auth, w.publicKey); err != nil {
		t.Fatal(err)
	}
	err = s.Test(ctx, ownerID, "web_push")
	if got := UserMessage(err); got != "The push service rejected this server's identity." {
		t.Fatalf("%q %v", got, err)
	}
	out := logs.String()
	for _, want := range []string{"level=WARN", "channel=web_push", "stage=push", "status=403", "host=fcm.googleapis.com", "VAPID credentials do not match"} {
		if !strings.Contains(out, want) {
			t.Errorf("log lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "secret-token-path") || strings.Contains(out, p256dh) || strings.Contains(out, auth) {
		t.Errorf("log leaks the endpoint or keys:\n%s", out)
	}
	// An expired subscription: pruned (INFO with host and status) and the test says so.
	if err = s.RemovePushDevice(ctx, ownerID, provider+"/secret-token-path"); err != nil {
		t.Fatal(err)
	}
	logs.Reset()
	if err = s.RegisterPushDevice(ctx, ownerID, provider+"/gone", p256dh, auth, w.publicKey); err != nil {
		t.Fatal(err)
	}
	err = s.Test(ctx, ownerID, "web_push")
	if got := UserMessage(err); got != "This device's push subscription has expired. Subscribe again." {
		t.Fatalf("%q %v", got, err)
	}
	out = logs.String()
	for _, want := range []string{"level=INFO", "push device pruned", "status=410", "host=fcm.googleapis.com"} {
		if !strings.Contains(out, want) {
			t.Errorf("log lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "/gone") {
		t.Errorf("log leaks the endpoint path:\n%s", out)
	}
	if devices, err := q.ListPushDevices(ctx, db.ListPushDevicesParams{UserID: owner.ID, VapidPublicKey: w.publicKey}); err != nil || len(devices) != 0 {
		t.Fatalf("expired device was not pruned: %d %v", len(devices), err)
	}
}

func TestVAPIDSubjectBecomesASingleMailtoInTheJWT(t *testing.T) {
	for _, tt := range []struct{ subject, want string }{
		{"mailto:agents@example.test", "mailto:agents@example.test"},
		{"agents@example.test", "mailto:agents@example.test"},
		{"MAILTO:agents@example.test", "mailto:agents@example.test"},
		{"https://example.test/contact", "https://example.test/contact"},
	} {
		w := newTestVAPID(t)
		w.subject = tt.subject
		_, p256dh, auth := newTestSubscription(t)
		var authorization string
		mockPushServer(t, w, func(rw http.ResponseWriter, r *http.Request) {
			authorization = r.Header.Get("Authorization")
			rw.WriteHeader(http.StatusCreated)
		})
		if err := w.send(t.Context(), db.PushDevice{Endpoint: "https://fcm.googleapis.com/push/x", P256dh: p256dh, Auth: auth}, pushPayload{Title: "t"}); err != nil {
			t.Fatal(err)
		}
		signed, _, _ := strings.Cut(strings.TrimPrefix(authorization, "vapid t="), ", k=")
		claims := jwt.MapClaims{}
		if _, _, err := jwt.NewParser().ParseUnverified(signed, claims); err != nil {
			t.Fatal(err)
		}
		if claims["sub"] != tt.want {
			t.Errorf("subject %q: JWT sub = %v, want %q", tt.subject, claims["sub"], tt.want)
		}
	}
}
