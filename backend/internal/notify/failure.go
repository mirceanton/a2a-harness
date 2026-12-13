package notify

import (
	"context"
	"errors"
	"log/slog"
	"net/textproto"
	"regexp"
	"strings"
	"unicode"
)

// DeliveryError describes a failed delivery attempt in terms that are safe to log and to summarize for the user:
// the stage that failed, the protocol status (SMTP reply code or HTTP status), the SMTP enhanced status
// ("5.7.1"), the remote host and a short reason class. It never carries credentials, recipient addresses,
// push endpoints (capability URLs) or message text; Error() returns the same short text as before.
type DeliveryError struct {
	Msg      string
	Stage    string // dial, greeting, tls, auth, mail_from, rcpt, data, request, response, push
	Code     int
	Enhanced string
	Host     string
	Reason   string
	Cause    error
}

func (e *DeliveryError) Error() string { return e.Msg }
func (e *DeliveryError) Unwrap() error { return e.Cause }

var enhancedStatus = regexp.MustCompile(`^[245]\.\d{1,3}\.\d{1,3}\b`)

// smtpStages maps the net/smtp command being run to the stage names used in logs.
var smtpStages = map[string]string{
	"greeting": "greeting", "STARTTLS": "tls", "authentication": "auth", "sender": "mail_from",
	"recipient": "rcpt", "data": "data", "write": "data", "acceptance": "data",
}

func smtpFailure(stage string, err error) error {
	// SMTP replies can contain mailbox addresses, credentials or message contents: keep only the code and the
	// enhanced status.
	de := &DeliveryError{Stage: smtpStages[stage], Cause: err}
	var reply *textproto.Error
	if errors.As(err, &reply) {
		de.Code = reply.Code
		de.Enhanced = enhancedStatus.FindString(strings.TrimSpace(reply.Msg))
		de.Msg = "SMTP " + stage + " failed (" + itoa(reply.Code) + ")"
		if reply.Code >= 500 {
			return &PermanentError{de}
		}
		return de
	}
	de.Msg = "SMTP " + stage + " failed"
	return de
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [12]byte
	i := len(b)
	for ; n > 0; n /= 10 {
		i--
		b[i] = byte('0' + n%10)
	}
	return string(b[i:])
}

// UserMessage turns a delivery failure into a sentence for the person who pressed Send test, without leaking
// internals (hosts, codes beyond the class, addresses).
func UserMessage(err error) string {
	if errors.Is(err, errChannelNotConfigured) {
		return "That channel is not set up for your account yet."
	}
	var de *DeliveryError
	if !errors.As(err, &de) {
		return "Notification delivery failed."
	}
	switch de.Stage {
	case "dial":
		return "Could not connect to the notification server."
	case "tls":
		return "The secure connection to the mail server failed."
	case "auth":
		return "The mail server rejected the login."
	case "mail_from":
		if de.Enhanced == "5.7.1" || de.Code == 550 || de.Code == 553 {
			return "The mail server rejected the sender address."
		}
		return "The mail server refused to send mail from this account."
	case "rcpt":
		return "The mail server rejected the recipient address."
	case "push":
		switch {
		case errors.Is(de, errPushDeviceGone):
			return "This device's push subscription has expired. Subscribe again."
		case de.Code == 401 || de.Code == 403:
			return "The push service rejected this server's identity."
		case de.Code == 400:
			return "The push service rejected the request."
		}
	case "response":
		if de.Code == 401 || de.Code == 403 {
			return "The notification service rejected the credentials."
		}
		if de.Code >= 400 && de.Code < 500 {
			return "The notification service rejected the request."
		}
	}
	return "Notification delivery failed."
}

// logFailure records a failed delivery at WARN: channel, stage, status and a short reason, never secrets,
// recipients, endpoints or message text.
func logFailure(ctx context.Context, logger *slog.Logger, channel string, err error) {
	attrs := []any{"channel", channel}
	var de *DeliveryError
	if errors.As(err, &de) {
		attrs = append(attrs, "stage", de.Stage)
		if de.Code != 0 {
			attrs = append(attrs, "status", de.Code)
		}
		if de.Enhanced != "" {
			attrs = append(attrs, "enhanced_status", de.Enhanced)
		}
		if de.Host != "" {
			attrs = append(attrs, "host", de.Host)
		}
		if de.Reason != "" {
			attrs = append(attrs, "reason", de.Reason)
		}
	} else {
		attrs = append(attrs, "error", err.Error())
	}
	var p *PermanentError
	attrs = append(attrs, "permanent", errors.As(err, &p))
	logger.WarnContext(ctx, "notification delivery failed", attrs...)
}

// shortReason cleans a remote error body for logging: printable text only, the push endpoint and key material
// removed, truncated.
func shortReason(body []byte, redact ...string) string {
	s := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, string(body))
	for _, secret := range redact {
		if secret != "" {
			s = strings.ReplaceAll(s, secret, "[redacted]")
		}
	}
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > 200 {
		s = s[:200] + "…"
	}
	return s
}
