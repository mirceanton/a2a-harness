package notify

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"net/smtp"
	"net/textproto"
	"strings"
	"time"
)

type SMTP struct {
	Host, Port, TLSMode, Username, Password, From string
}

func (*SMTP) Name() string { return "email" }

func (s *SMTP) Send(ctx context.Context, r Recipient, m Message) error {
	if !mailbox(r.Email) {
		return &PermanentError{errors.New("email address missing or invalid")}
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	deadline, _ := ctx.Deadline()
	dialer := &net.Dialer{}
	addr := net.JoinHostPort(s.Host, s.Port)
	tlsConfig := &tls.Config{ServerName: s.Host, MinVersion: tls.VersionTLS12}
	var conn net.Conn
	var err error
	if s.TLSMode == "implicit" {
		conn, err = (&tls.Dialer{NetDialer: dialer, Config: tlsConfig}).DialContext(ctx, "tcp", addr)
	} else {
		conn, err = dialer.DialContext(ctx, "tcp", addr)
	}
	if err != nil {
		return errors.New("SMTP connection failed")
	}
	defer func() { _ = conn.Close() }()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	if err := conn.SetDeadline(deadline); err != nil {
		return errors.New("SMTP connection failed")
	}
	client, err := smtp.NewClient(conn, s.Host)
	if err != nil {
		return smtpFailure("greeting", err)
	}
	if s.TLSMode == "starttls" {
		if ok, _ := client.Extension("STARTTLS"); !ok {
			return &PermanentError{errors.New("SMTP server does not offer STARTTLS")}
		}
		if err := client.StartTLS(tlsConfig); err != nil {
			return smtpFailure("STARTTLS", err)
		}
	}
	if s.Username != "" {
		if err := client.Auth(smtp.PlainAuth("", s.Username, s.Password, s.Host)); err != nil {
			return smtpFailure("authentication", err)
		}
	}
	if err := client.Mail(s.From); err != nil {
		return smtpFailure("sender", err)
	}
	if err := client.Rcpt(r.Email); err != nil {
		return smtpFailure("recipient", err)
	}
	data, err := client.Data()
	if err != nil {
		return smtpFailure("data", err)
	}
	if _, err := data.Write([]byte(s.message(r.Email, m))); err != nil {
		return smtpFailure("write", err)
	}
	if err := data.Close(); err != nil {
		return smtpFailure("acceptance", err)
	}
	// DATA was accepted. A failed QUIT must not trigger duplicate delivery.
	_ = client.Quit()
	return nil
}

func (s *SMTP) message(to string, m Message) string {
	subject := strings.Map(func(r rune) rune {
		if r < 32 || r == 127 {
			return ' '
		}
		return r
	}, truncate(m.Title, 160))
	var out strings.Builder
	fmt.Fprintf(&out, "From: <%s>\r\nTo: <%s>\r\nSubject: %s\r\nDate: %s\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=UTF-8\r\nContent-Transfer-Encoding: quoted-printable\r\n\r\n",
		s.From, to, mime.QEncoding.Encode("UTF-8", subject), time.Now().Format(time.RFC1123Z))
	body := quotedprintable.NewWriter(&out)
	_, _ = body.Write([]byte(m.Body))
	if httpURL(m.ClickURL) {
		_, _ = body.Write([]byte("\r\n\r\nOpen in Harness: " + m.ClickURL))
	}
	_ = body.Close()
	return out.String()
}

func mailbox(value string) bool {
	a, err := mail.ParseAddress(value)
	return err == nil && a.Address == value && !hasControl(value) && !strings.ContainsAny(value, "<>")
}

func smtpFailure(stage string, err error) error {
	// SMTP replies can contain mailbox addresses, credentials or message contents.
	var reply *textproto.Error
	if errors.As(err, &reply) {
		safe := fmt.Errorf("SMTP %s failed (%d)", stage, reply.Code)
		if reply.Code >= 500 {
			return &PermanentError{safe}
		}
		return safe
	}
	return fmt.Errorf("SMTP %s failed", stage)
}
