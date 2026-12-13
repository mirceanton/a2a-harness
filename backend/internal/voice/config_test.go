package voice

import (
	"strings"
	"testing"
)

func setVoiceEnv(t *testing.T, env map[string]string) {
	t.Helper()
	for _, name := range []string{"GATEWAY_AUDIO_URL", "VOICE_STT_MODEL", "VOICE_TTS_MODEL", "VOICE_LANGUAGES",
		"VOICE_VOICES", "VOICE_DEFAULT_VOICE", "VOICE_MAX_UPLOAD_BYTES", "VOICE_MAX_RECORD_SECONDS"} {
		t.Setenv("HARNESS_"+name, env[name])
	}
}

func TestUnconfiguredVoiceIsOffAndNeedsNoURL(t *testing.T) {
	setVoiceEnv(t, nil)
	c, err := LoadConfig()
	if err != nil || c.Transcription || c.Speech || len(c.Voices) != 0 || c.DefaultVoice != "" {
		t.Fatalf("%+v %v", c, err)
	}
}

func TestVoiceNeedsAnAudioURLAndVoices(t *testing.T) {
	setVoiceEnv(t, map[string]string{"VOICE_STT_MODEL": "whisper"})
	if _, err := LoadConfig(); err == nil || !strings.Contains(err.Error(), "GATEWAY_AUDIO_URL") {
		t.Fatalf("missing URL accepted: %v", err)
	}
	setVoiceEnv(t, map[string]string{"GATEWAY_AUDIO_URL": "https://audio-gw.test/v1", "VOICE_TTS_MODEL": "kokoro"})
	if _, err := LoadConfig(); err == nil {
		t.Fatal("TTS without a voice list accepted")
	}
}

func TestVoiceListAndDefaults(t *testing.T) {
	setVoiceEnv(t, map[string]string{
		"GATEWAY_AUDIO_URL": "https://audio-gw.test/v1/", "VOICE_STT_MODEL": "whisper", "VOICE_TTS_MODEL": "kokoro",
		"VOICE_LANGUAGES": "en, ro", "VOICE_VOICES": "bf_emma,af_heart",
	})
	c, err := LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if c.BaseURL != "https://audio-gw.test/v1" || c.DefaultVoice != "af_heart" || len(c.Voices) != 2 || c.MaxRecordSeconds != 60 {
		t.Fatalf("%+v", c)
	}
	// A saved voice outside the list (an old OpenAI preset) and a locale variant resolve gracefully.
	if c.Voice("alloy") != "af_heart" || c.Voice("bf_emma") != "bf_emma" || c.Language("ro-RO") != "ro" || c.Language("xx") != "" {
		t.Fatal("voice/language fallback")
	}
	setVoiceEnv(t, map[string]string{
		"GATEWAY_AUDIO_URL": "https://audio-gw.test/v1", "VOICE_TTS_MODEL": "kokoro", "VOICE_VOICES": "a,b", "VOICE_DEFAULT_VOICE": "c",
	})
	if _, err = LoadConfig(); err == nil {
		t.Fatal("default voice outside the list accepted")
	}
}
