// Package voice proxies OpenAI-compatible audio requests through AgentGateway.
package voice

import (
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/mirceanton/a2a-harness/backend/internal/config"
)

// Config is the operator's configuration. Only BaseURL is required: speech models and voices are discovered
// from the gateway. STTModel and TTSModel pin a model, Voices restricts the offered voices, and Languages and
// DefaultVoice override what discovery would pick.
type Config struct {
	BaseURL      string // the audio gateway API base URL; empty means voice is off
	STTModel     string
	TTSModel     string
	Voices       []string
	Languages    []string
	DefaultVoice string

	MaxUploadBytes   int
	MaxRecordSeconds int
	DiscoveryTTL     time.Duration
}

// Capabilities is what the deployment can do right now, served to the browser.
type Capabilities struct {
	Transcription    bool     `json:"transcription"`
	Speech           bool     `json:"speech"`
	Languages        []string `json:"languages"`
	Voices           []string `json:"voices"`
	DefaultVoice     string   `json:"defaultVoice"`
	MaxUploadBytes   int      `json:"maxUploadBytes"`
	MaxRecordSeconds int      `json:"maxRecordSeconds"`
	// Why a feature is off, for the UI. Empty when it is on.
	TranscriptionReason string `json:"transcriptionReason,omitempty"`
	SpeechReason        string `json:"speechReason,omitempty"`
}

const defaultDiscoveryTTL = 10 * time.Minute

var languageCode = regexp.MustCompile(`^[a-z]{2}$`)
var voiceID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)

// Language maps previously saved locale variants (e.g. en-US) to the base code
// used by the speech provider. An unavailable language falls back to auto.
func (c Capabilities) Language(value string) string {
	code, _, _ := strings.Cut(value, "-")
	if slices.Contains(c.Languages, code) {
		return code
	}
	return ""
}

func (c Capabilities) Voice(value string) string {
	if slices.Contains(c.Voices, value) {
		return value
	}
	return c.DefaultVoice
}

func LoadConfig() (Config, error) {
	values := map[string]string{}
	for _, name := range []string{"GATEWAY_AUDIO_URL", "VOICE_STT_MODEL", "VOICE_TTS_MODEL",
		"VOICE_LANGUAGES", "VOICE_VOICES", "VOICE_DEFAULT_VOICE", "VOICE_MAX_UPLOAD_BYTES", "VOICE_MAX_RECORD_SECONDS",
		"VOICE_DISCOVERY_TTL"} {
		value, err := config.String(name)
		if err != nil {
			return Config{}, err
		}
		values[name] = strings.TrimSpace(value)
	}
	c := Config{
		BaseURL:      strings.TrimRight(values["GATEWAY_AUDIO_URL"], "/"),
		STTModel:     values["VOICE_STT_MODEL"],
		TTSModel:     values["VOICE_TTS_MODEL"],
		DefaultVoice: values["VOICE_DEFAULT_VOICE"],
	}
	if c.BaseURL == "" {
		if c.STTModel != "" || c.TTSModel != "" {
			return c, fmt.Errorf("HARNESS_GATEWAY_AUDIO_URL must be set when a speech model is configured")
		}
	} else if u, err := url.Parse(c.BaseURL); err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" ||
		u.User != nil || u.ForceQuery || u.RawQuery != "" || u.Fragment != "" {
		return c, fmt.Errorf("HARNESS_GATEWAY_AUDIO_URL must be an HTTP(S) API base URL")
	}
	var err error
	if c.Languages, err = list(values["VOICE_LANGUAGES"], languageCode); err != nil {
		return c, fmt.Errorf("HARNESS_VOICE_LANGUAGES: %w", err)
	}
	if c.Voices, err = list(values["VOICE_VOICES"], voiceID); err != nil {
		return c, fmt.Errorf("HARNESS_VOICE_VOICES: %w", err)
	}
	if c.DefaultVoice != "" {
		if !voiceID.MatchString(c.DefaultVoice) {
			return c, fmt.Errorf("HARNESS_VOICE_DEFAULT_VOICE is not a valid voice ID")
		}
		if len(c.Voices) > 0 && !slices.Contains(c.Voices, c.DefaultVoice) {
			return c, fmt.Errorf("HARNESS_VOICE_DEFAULT_VOICE must be in HARNESS_VOICE_VOICES")
		}
	}
	if c.MaxUploadBytes, err = limit(values, "VOICE_MAX_UPLOAD_BYTES", 12<<20, 64<<10, 32<<20); err != nil {
		return c, err
	}
	if c.MaxRecordSeconds, err = limit(values, "VOICE_MAX_RECORD_SECONDS", 60, 1, 120); err != nil {
		return c, err
	}
	c.DiscoveryTTL = defaultDiscoveryTTL
	if raw := values["VOICE_DISCOVERY_TTL"]; raw != "" {
		if c.DiscoveryTTL, err = time.ParseDuration(raw); err != nil || c.DiscoveryTTL < 10*time.Second || c.DiscoveryTTL > 24*time.Hour {
			return c, fmt.Errorf("HARNESS_VOICE_DISCOVERY_TTL must be a duration from 10s to 24h")
		}
	}
	return c, nil
}

func list(raw string, shape *regexp.Regexp) ([]string, error) {
	out := []string{}
	if raw == "" {
		return out, nil
	}
	for _, item := range strings.Split(raw, ",") {
		item = strings.TrimSpace(item)
		if !shape.MatchString(item) || slices.Contains(out, item) {
			return nil, fmt.Errorf("invalid or duplicate entry %q", item)
		}
		out = append(out, item)
	}
	return out, nil
}

func limit(values map[string]string, name string, fallback, min, max int) (int, error) {
	if values[name] == "" {
		return fallback, nil
	}
	n, err := strconv.Atoi(values[name])
	if err != nil || n < min || n > max {
		return 0, fmt.Errorf("HARNESS_%s must be an integer from %d to %d", name, min, max)
	}
	return n, nil
}
