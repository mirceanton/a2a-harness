package notify

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"net/textproto"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/mirceanton/a2a-harness/backend/internal/db"
)

func TestSMTPDelivery(t *testing.T) {
	host, port, received := smtpTestServer(t)
	msg := Message{Title: "Résumé\r\nBcc: injected", Body: "A successful run.\n.Second line",
		ClickURL: "https://app.example.test/chat/123"}
	email := &SMTP{Host: host, Port: port, TLSMode: "none", From: "harness@example.test"}
	if err := email.Send(t.Context(), Recipient{Email: "owner@example.test"}, msg); err != nil {
		t.Fatal(err)
	}
	m := readSMTP(t, received, "owner@example.test")
	subject, err := new(mime.WordDecoder).DecodeHeader(m.Header.Get("Subject"))
	if err != nil || subject != "Résumé  Bcc: injected" || m.Header.Get("Bcc") != "" {
		t.Fatalf("unexpected subject or headers: %q, %v", subject, err)
	}
	body, err := io.ReadAll(quotedprintable.NewReader(m.Body))
	if err != nil || !strings.Contains(string(body), "A successful run.") ||
		!strings.Contains(string(body), ".Second line") || !strings.Contains(string(body), msg.ClickURL) {
		t.Fatal("email body did not round-trip")
	}
	email.TLSMode = "starttls"
	var permanent *PermanentError
	if err := email.Send(t.Context(), Recipient{Email: "owner@example.test"}, msg); !errors.As(err, &permanent) {
		t.Fatalf("server without STARTTLS should be rejected: %v", err)
	}
}

func TestEmailUsesIdentityOrOverride(t *testing.T) {
	_, q := newNotifyDB(t)
	ctx := t.Context()
	user, err := q.CreateUser(ctx, db.CreateUserParams{KeycloakSubject: "email-owner", Email: "identity@example.test"})
	if err != nil {
		t.Fatal(err)
	}
	host, port, received := smtpTestServer(t)
	s := &Service{queries: q, channels: map[string]Channel{
		"email": &SMTP{Host: host, Port: port, TLSMode: "none", From: "harness@example.test"},
	}}
	for _, tt := range []struct{ override, want string }{
		{"", "identity@example.test"}, {"override@example.test", "override@example.test"},
	} {
		_, err := q.UpsertNotificationSettings(ctx, db.UpsertNotificationSettingsParams{
			UserID: user.ID, Channels: []byte(fmt.Sprintf(`{"email":{"enabled":true,"destination":%q}}`, tt.override)),
			EventMatrix: []byte(`{"run_finished":["email"]}`), QuietHours: []byte(`{}`),
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := s.deliver(ctx, JobArgs{UserID: uuid.UUID(user.ID.Bytes), Event: RunFinishedEvent, Message: Message{Title: "Finished"}}, nil); err != nil {
			t.Fatal(err)
		}
		readSMTP(t, received, tt.want)
	}
}

type smtpDelivery struct{ from, to, data string }

func smtpTestServer(t *testing.T) (string, string, <-chan smtpDelivery) {
	t.Helper()
	listener, err := new(net.ListenConfig).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	received := make(chan smtpDelivery, 8)
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			serveSMTP(conn, received)
		}
	}()
	host, port, err := net.SplitHostPort(listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	return host, port, received
}

func serveSMTP(conn net.Conn, received chan<- smtpDelivery) {
	defer func() { _ = conn.Close() }()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	lines := textproto.NewConn(conn)
	_ = lines.PrintfLine("220 harness.test")
	var msg smtpDelivery
	for {
		line, err := lines.ReadLine()
		if err != nil {
			return
		}
		command, arg, _ := strings.Cut(line, " ")
		switch command {
		case "EHLO":
			_ = lines.PrintfLine("250 harness.test")
		case "MAIL":
			msg.from = arg
			_ = lines.PrintfLine("250 OK")
		case "RCPT":
			msg.to = arg
			_ = lines.PrintfLine("250 OK")
		case "DATA":
			_ = lines.PrintfLine("354 send message")
			data, err := lines.ReadDotBytes()
			if err != nil {
				return
			}
			msg.data = string(data)
			received <- msg
			_ = lines.PrintfLine("250 accepted")
		case "QUIT":
			_ = lines.PrintfLine("221 goodbye")
			return
		default:
			_ = lines.PrintfLine("500 unsupported")
		}
	}
}

func readSMTP(t *testing.T, messages <-chan smtpDelivery, to string) *mail.Message {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	select {
	case got := <-messages:
		if got.from != "FROM:<harness@example.test>" || got.to != "TO:<"+to+">" {
			t.Fatal("SMTP envelope mismatch")
		}
		m, err := mail.ReadMessage(strings.NewReader(got.data))
		if err != nil || m.Header.Get("To") != "<"+to+">" {
			t.Fatal("SMTP message did not match recipient")
		}
		return m
	case <-ctx.Done():
		t.Fatal("no SMTP delivery")
		return nil
	}
}
