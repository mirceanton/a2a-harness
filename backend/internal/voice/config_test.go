package voice

import "testing"

func setVoiceEnv(t *testing.T, env map[string]string) {
	t.Helper()
	for _, name := range []string{"GATEWAY_AUDIO_URL", "VOICE_STT_MODEL", "VOICE_TTS_MODEL", "VOICE_LANGUAGES",
		"VOICE_VOICES", "VOICE_DEFAULT_VOICE", "VOICE_MAX_UPLOAD_BYTES", "VOICE_MAX_RECORD_SECONDS", "VOICE_DISCOVERY_TTL"} {
		t.Setenv("HARNESS_"+name, env[name])
	}
}

func TestUnconfiguredVoiceIsOff(t *testing.T) {
	setVoiceEnv(t, nil)
	c, err := LoadConfig()
	if err != nil || c.BaseURL != "" {
		t.Fatalf("%+v %v", c, err)
	}
	caps := newResolver(c, nil).resolve(t.Context())
	if caps.Transcription || caps.Speech || caps.TranscriptionReason == "" || caps.SpeechReason == "" {
		t.Fatalf("%+v", caps)
	}
}

func TestOnlyTheURLIsRequired(t *testing.T) {
	setVoiceEnv(t, map[string]string{"GATEWAY_AUDIO_URL": "https://audio-gw.test/v1/"})
	c, err := LoadConfig()
	if err != nil || c.BaseURL != "https://audio-gw.test/v1" || c.MaxRecordSeconds != 60 || c.DiscoveryTTL.Minutes() != 10 {
		t.Fatalf("%+v %v", c, err)
	}
}

func TestPinnedModelsNeedAURLAndValuesAreValidated(t *testing.T) {
	for name, env := range map[string]map[string]string{
		"model without URL":    {"VOICE_STT_MODEL": "whisper"},
		"bad URL":              {"GATEWAY_AUDIO_URL": "ftp://x/v1"},
		"duplicate voice":      {"GATEWAY_AUDIO_URL": "https://a.test/v1", "VOICE_VOICES": "a,a"},
		"default not in list":  {"GATEWAY_AUDIO_URL": "https://a.test/v1", "VOICE_VOICES": "a,b", "VOICE_DEFAULT_VOICE": "c"},
		"bad language":         {"GATEWAY_AUDIO_URL": "https://a.test/v1", "VOICE_LANGUAGES": "english"},
		"ttl out of range":     {"GATEWAY_AUDIO_URL": "https://a.test/v1", "VOICE_DISCOVERY_TTL": "1s"},
		"record limit too big": {"GATEWAY_AUDIO_URL": "https://a.test/v1", "VOICE_MAX_RECORD_SECONDS": "999"},
	} {
		setVoiceEnv(t, env)
		if _, err := LoadConfig(); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	setVoiceEnv(t, map[string]string{"GATEWAY_AUDIO_URL": "https://a.test/v1", "VOICE_DEFAULT_VOICE": "x"})
	if _, err := LoadConfig(); err != nil {
		t.Fatalf("default voice without a list must wait for discovery: %v", err)
	}
}

func TestConfiguredVoiceListNeedsNoDiscovery(t *testing.T) {
	cfg := Config{BaseURL: "https://audio-gw.test/v1", STTModel: "whisper", TTSModel: "kokoro", Voices: []string{"bf_emma", "af_heart"}, Languages: []string{"en", "ro"}}
	r := newResolver(cfg, nil)
	if r.disc != nil {
		t.Fatal("a fully pinned configuration must not call the gateway")
	}
	caps := r.resolve(t.Context())
	if !caps.Transcription || !caps.Speech || caps.DefaultVoice != "af_heart" || len(caps.Voices) != 2 {
		t.Fatalf("%+v", caps)
	}
	// A saved voice outside the list (an old OpenAI preset) and a locale variant resolve gracefully.
	if caps.Voice("alloy") != "af_heart" || caps.Voice("bf_emma") != "bf_emma" || caps.Language("ro-RO") != "ro" || caps.Language("xx") != "" {
		t.Fatal("voice/language fallback")
	}
}
