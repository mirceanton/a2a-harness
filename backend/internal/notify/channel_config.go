package notify

import (
	"bytes"
	"crypto/ecdh"
	"encoding/base64"
	"errors"
	"net/url"
	"strconv"
)

func smtpConfig(get func(string) (string, error)) (*SMTP, error) {
	s := &SMTP{}
	for name, dst := range map[string]*string{
		"SMTP_HOST": &s.Host, "SMTP_PORT": &s.Port, "SMTP_TLS_MODE": &s.TLSMode,
		"SMTP_USERNAME": &s.Username, "SMTP_PASSWORD": &s.Password, "SMTP_FROM": &s.From,
	} {
		value, err := get(name)
		if err != nil {
			return nil, err
		}
		*dst = value
	}
	if s.Host == "" || s.From == "" {
		return nil, nil
	}
	if !mailbox(s.From) {
		return nil, errors.New("HARNESS_SMTP_FROM must be a mailbox address")
	}
	if s.TLSMode == "" {
		s.TLSMode = "starttls"
	}
	defaultPorts := map[string]string{"starttls": "587", "implicit": "465", "none": "25"}
	port, ok := defaultPorts[s.TLSMode]
	if !ok {
		return nil, errors.New("HARNESS_SMTP_TLS_MODE must be starttls, implicit or none")
	}
	if s.Port == "" {
		s.Port = port
	}
	if n, err := strconv.Atoi(s.Port); err != nil || n < 1 || n > 65535 {
		return nil, errors.New("HARNESS_SMTP_PORT must be a valid port")
	}
	if s.Username != "" && s.TLSMode == "none" {
		return nil, errors.New("SMTP authentication requires TLS")
	}
	if (s.Username == "") != (s.Password == "") {
		return nil, errors.New("SMTP authentication requires both username and password")
	}
	return s, nil
}

func pushConfig(get func(string) (string, error)) (*WebPush, error) {
	public, err := get("VAPID_PUBLIC_KEY")
	if err != nil {
		return nil, err
	}
	private, err := get("VAPID_PRIVATE_KEY")
	if err != nil {
		return nil, err
	}
	if public == "" || private == "" {
		return nil, nil
	}
	pub, err := base64.RawURLEncoding.DecodeString(public)
	if err != nil {
		return nil, errors.New("invalid HARNESS_VAPID_PUBLIC_KEY")
	}
	raw, err := base64.RawURLEncoding.DecodeString(private)
	if err != nil {
		return nil, errors.New("invalid HARNESS_VAPID_PRIVATE_KEY")
	}
	key, err := ecdh.P256().NewPrivateKey(raw)
	if err != nil || !bytes.Equal(key.PublicKey().Bytes(), pub) {
		return nil, errors.New("HARNESS_VAPID keys must be a matching P-256 key pair")
	}
	subject, err := get("VAPID_SUBJECT")
	if err != nil {
		return nil, err
	}
	if subject == "" {
		// Push services may reject VAPID requests without a contact; silently disabling the channel hid this.
		return nil, errors.New("HARNESS_VAPID_SUBJECT is required when the VAPID keys are set")
	}
	u, err := url.Parse(subject)
	if err != nil || !vapidContact(u) {
		return nil, errors.New("HARNESS_VAPID_SUBJECT must be a mailto or HTTPS contact URI")
	}
	if u.Scheme == "mailto" {
		subject = u.Opaque // the Web Push library prepends mailto: for addresses
	}
	return &WebPush{publicKey: public, privateKey: private, subject: subject}, nil
}

func vapidContact(u *url.URL) bool {
	if u.Fragment != "" {
		return false
	}
	switch u.Scheme {
	case "mailto":
		return mailbox(u.Opaque) && u.RawQuery == ""
	case "https":
		return u.Hostname() != "" && u.User == nil
	default:
		return false
	}
}
