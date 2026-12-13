package voice

import (
	"context"
	"fmt"
	"slices"
	"strings"
)

// resolved is the effective speech setup for one moment: the capabilities served to the browser and the model
// names the proxy sends upstream.
type resolved struct {
	Capabilities
	sttModel, ttsModel string
}

// resolver combines the operator's configuration with what the gateway offers.
//
// Selection rules (documented in docs/operations.md section 13):
//   - A configured HARNESS_VOICE_STT_MODEL / HARNESS_VOICE_TTS_MODEL is used as is.
//   - Otherwise the speech-to-text model is the first, by model ID, with task automatic-speech-recognition.
//   - Otherwise the text-to-speech model is the first, by model ID, containing "kokoro"; else the first with
//     voices; else the first.
//   - Voices come from the chosen text-to-speech model; HARNESS_VOICE_VOICES restricts them (and is used
//     alone when the server lists none).
//   - The default voice is HARNESS_VOICE_DEFAULT_VOICE if offered, else af_heart if offered, else the first.
//   - Languages are HARNESS_VOICE_LANGUAGES if set, else the two-letter codes the speech-to-text model reports;
//     none means auto-detect only.
type resolver struct {
	cfg   Config
	disc  *discovery // nil when voice is off or everything is configured
	token func(context.Context) (string, error)
}

func newResolver(cfg Config, token func(context.Context) (string, error)) *resolver {
	r := &resolver{cfg: cfg, token: token}
	if cfg.BaseURL != "" && (cfg.STTModel == "" || cfg.TTSModel == "" || len(cfg.Voices) == 0) {
		ttl := cfg.DiscoveryTTL
		if ttl <= 0 {
			ttl = defaultDiscoveryTTL
		}
		r.disc = newDiscovery(cfg.BaseURL, ttl)
	}
	return r
}

func (r *resolver) resolve(ctx context.Context) resolved {
	c := r.cfg
	out := resolved{Capabilities: Capabilities{
		Languages: []string{}, Voices: []string{}, MaxUploadBytes: c.MaxUploadBytes, MaxRecordSeconds: c.MaxRecordSeconds,
	}}
	if c.BaseURL == "" {
		out.TranscriptionReason = "Speech is not configured on this server."
		out.SpeechReason = out.TranscriptionReason
		return out
	}
	var found *discovered
	var failure error
	if r.disc != nil {
		found, failure = r.disc.get(ctx, r.token)
	}
	missing := func(what string) string {
		switch {
		case found == nil && failure != nil:
			return fmt.Sprintf("Speech is unavailable right now (%s). It will be retried shortly.", strings.TrimSuffix(failure.Error(), "."))
		case found != nil:
			return what
		default:
			return "Speech is not configured on this server."
		}
	}

	// Speech to text.
	out.sttModel = c.STTModel
	var stt *discoveredModel
	if found != nil {
		for i, m := range found.stt {
			if c.STTModel == "" || m.ID == c.STTModel {
				stt = &found.stt[i]
				break
			}
		}
	}
	if out.sttModel == "" && stt != nil {
		out.sttModel = stt.ID
	}
	if out.sttModel != "" {
		out.Transcription = true
		switch {
		case len(c.Languages) > 0:
			out.Languages = slices.Clone(c.Languages)
		case stt != nil:
			out.Languages = slices.Clone(stt.Languages)
		}
	} else {
		out.TranscriptionReason = missing("The speech server has no speech-to-text model installed.")
	}

	// Text to speech.
	out.ttsModel = c.TTSModel
	var tts *discoveredModel
	if found != nil {
		tts = chooseTTS(found.tts, c.TTSModel)
	}
	if out.ttsModel == "" && tts != nil {
		out.ttsModel = tts.ID
	}
	var offered []string
	if tts != nil {
		offered = tts.Voices
	}
	voices := offered
	if len(c.Voices) > 0 {
		voices = c.Voices
		if len(offered) > 0 {
			voices = slices.DeleteFunc(slices.Clone(c.Voices), func(v string) bool { return !slices.Contains(offered, v) })
		}
	}
	switch {
	case out.ttsModel == "":
		out.SpeechReason = missing("The speech server has no text-to-speech model installed.")
	case len(voices) == 0:
		out.SpeechReason = missing("The speech server offers no voices for the speech model.")
		if len(c.Voices) > 0 && len(offered) > 0 {
			out.SpeechReason = "None of the configured voices is offered by the speech server."
		}
		out.ttsModel = ""
	default:
		out.Speech = true
		out.Voices = slices.Clone(voices)
		switch {
		case slices.Contains(voices, c.DefaultVoice):
			out.DefaultVoice = c.DefaultVoice
		case slices.Contains(voices, "af_heart"):
			out.DefaultVoice = "af_heart"
		default:
			out.DefaultVoice = voices[0]
		}
	}
	return out
}

func chooseTTS(models []discoveredModel, pinned string) *discoveredModel {
	if pinned != "" {
		for i, m := range models {
			if m.ID == pinned {
				return &models[i]
			}
		}
		return nil
	}
	for _, match := range []func(discoveredModel) bool{
		func(m discoveredModel) bool {
			return strings.Contains(strings.ToLower(m.ID), "kokoro") && len(m.Voices) > 0
		},
		func(m discoveredModel) bool { return len(m.Voices) > 0 },
		func(discoveredModel) bool { return true },
	} {
		if i := slices.IndexFunc(models, match); i >= 0 {
			return &models[i]
		}
	}
	return nil
}
