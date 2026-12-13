// Package voice proxies OpenAI-compatible audio requests through AgentGateway.
package voice

import (
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/mirceanton/a2a-harness/backend/internal/config"
)

type Config struct {
	BaseURL  string
	STTModel string
	TTSModel string
	Capabilities
}

type Capabilities struct {
	Transcription    bool     `json:"transcription"`
	Speech           bool     `json:"speech"`
	Languages        []string `json:"languages"`
	Voices           []string `json:"voices"`
	DefaultVoice     string   `json:"defaultVoice"`
	MaxUploadBytes   int      `json:"maxUploadBytes"`
	MaxRecordSeconds int      `json:"maxRecordSeconds"`
}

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
		"VOICE_LANGUAGES", "VOICE_VOICES", "VOICE_DEFAULT_VOICE", "VOICE_MAX_UPLOAD_BYTES", "VOICE_MAX_RECORD_SECONDS"} {
		value, err := config.String(name)
		if err != nil {
			return Config{}, err
		}
		values[name] = strings.TrimSpace(value)
	}
	c := Config{
		BaseURL:  strings.TrimRight(values["GATEWAY_AUDIO_URL"], "/"),
		STTModel: values["VOICE_STT_MODEL"],
		TTSModel: values["VOICE_TTS_MODEL"],
	}
	c.Transcription, c.Speech = c.STTModel != "", c.TTSModel != ""
	if c.Transcription || c.Speech {
		u, err := url.Parse(c.BaseURL)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" ||
			u.User != nil || u.ForceQuery || u.RawQuery != "" || u.Fragment != "" {
			return c, fmt.Errorf("HARNESS_GATEWAY_AUDIO_URL must be an HTTP(S) API base URL when speech is enabled")
		}
	}
	var err error
	if c.Languages, err = list(values["VOICE_LANGUAGES"], languageCode); err != nil {
		return c, fmt.Errorf("HARNESS_VOICE_LANGUAGES: %w", err)
	}
	if c.Voices, err = list(values["VOICE_VOICES"], voiceID); err != nil {
		return c, fmt.Errorf("HARNESS_VOICE_VOICES: %w", err)
	}
	c.DefaultVoice = values["VOICE_DEFAULT_VOICE"]
	if c.DefaultVoice == "" && len(c.Voices) > 0 {
		c.DefaultVoice = c.Voices[0]
		if slices.Contains(c.Voices, "af_heart") {
			c.DefaultVoice = "af_heart"
		}
	}
	if c.Speech && !slices.Contains(c.Voices, c.DefaultVoice) {
		return c, fmt.Errorf("HARNESS_VOICE_TTS_MODEL requires HARNESS_VOICE_VOICES and the default voice must be in that list")
	}
	if !c.Transcription {
		c.Languages = []string{}
	}
	if !c.Speech {
		c.Voices, c.DefaultVoice = []string{}, ""
	}
	if c.MaxUploadBytes, err = limit(values, "VOICE_MAX_UPLOAD_BYTES", 12<<20, 64<<10, 32<<20); err != nil {
		return c, err
	}
	c.MaxRecordSeconds, err = limit(values, "VOICE_MAX_RECORD_SECONDS", 60, 1, 120)
	return c, err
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
