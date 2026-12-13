package voice

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// The body of GET /v1/models as Speaches (v0.9) serves it: models of every task, with the text-to-speech
// models carrying their voices.
const speachesModels = `{"object":"list","data":[
 {"id":"Systran/faster-whisper-small","created":1,"object":"model","owned_by":"Systran","language":["en","ro","fr","mul"],"task":"automatic-speech-recognition"},
 {"id":"Systran/faster-whisper-base","created":1,"object":"model","owned_by":"Systran","language":["en"],"task":"automatic-speech-recognition"},
 {"id":"speaches-ai/piper-en_US-amy-low","created":1,"object":"model","owned_by":"speaches-ai","language":["en"],"task":"text-to-speech","sample_rate":16000,
  "voices":[{"name":"amy","language":"en_US","id":"amy"}]},
 {"id":"speaches-ai/Kokoro-82M-v1.0-ONNX","created":1,"object":"model","owned_by":"speaches-ai","language":["en"],"task":"text-to-speech","sample_rate":24000,
  "voices":[{"name":"af_heart","language":"en-us","gender":"female","id":"af_heart"},{"name":"bf_emma","language":"en-gb","gender":"female","id":"bf_emma"},{"name":"am_adam","language":"en-us","gender":"male","id":"am_adam"}]},
 {"id":"pyannote/segmentation","created":1,"object":"model","owned_by":"pyannote","task":"voice-activity-detection"}]}`

type fakeGateway struct {
	*httptest.Server
	mu     sync.Mutex
	status int
	body   string
	calls  atomic.Int32
	auth   []string
	delay  time.Duration
}

func newFakeGateway(t *testing.T) *fakeGateway {
	t.Helper()
	g := &fakeGateway{status: 200, body: speachesModels}
	g.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		g.calls.Add(1)
		g.mu.Lock()
		status, body, delay := g.status, g.body, g.delay
		g.auth = append(g.auth, r.Header.Get("Authorization"))
		g.mu.Unlock()
		time.Sleep(delay)
		if r.Method != "GET" || r.URL.Path != "/v1/models" {
			http.NotFound(w, r) // the gateway routes nothing else besides /v1/audio/*
			return
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(g.Close)
	return g
}

func (g *fakeGateway) set(status int, body string) {
	g.mu.Lock()
	g.status, g.body = status, body
	g.mu.Unlock()
}

func user(name string) func(context.Context) (string, error) {
	return func(context.Context) (string, error) { return name + "-token", nil }
}

func testResolver(g *fakeGateway, cfg Config, token func(context.Context) (string, error)) *resolver {
	cfg.BaseURL = g.URL + "/v1"
	cfg.MaxUploadBytes, cfg.MaxRecordSeconds = 1<<20, 60
	return newResolver(cfg, token)
}

func TestDiscoversModelsAndVoicesFromTheGateway(t *testing.T) {
	g := newFakeGateway(t)
	r := testResolver(g, Config{}, user("alice"))
	caps := r.resolve(t.Context())
	if !caps.Transcription || r.resolve(t.Context()).sttModel != "Systran/faster-whisper-base" {
		t.Fatalf("stt: %+v", caps)
	}
	// Kokoro is preferred over the other text-to-speech model; its voices come from /v1/models.
	got := r.resolve(t.Context())
	if !got.Speech || got.ttsModel != "speaches-ai/Kokoro-82M-v1.0-ONNX" || !slices.Equal(got.Voices, []string{"af_heart", "bf_emma", "am_adam"}) || got.DefaultVoice != "af_heart" {
		t.Fatalf("tts: %+v", got)
	}
	// Only two-letter codes are kept (the "mul" marker is not a language).
	if got.Voice("alloy") != "af_heart" || got.Language("en-US") != "en" {
		t.Fatalf("fallbacks: %+v", got)
	}
	if g.calls.Load() != 1 {
		t.Fatalf("expected one gateway call for several resolutions, got %d", g.calls.Load())
	}
	if g.auth[0] != "Bearer alice-token" {
		t.Fatal("discovery must use the calling user's token")
	}
}

func TestLanguagesFollowTheSpeechToTextModel(t *testing.T) {
	g := newFakeGateway(t)
	caps := testResolver(g, Config{STTModel: "Systran/faster-whisper-small"}, user("a")).resolve(t.Context())
	if caps.sttModel != "Systran/faster-whisper-small" || !slices.Equal(caps.Languages, []string{"en", "ro", "fr"}) {
		t.Fatalf("%+v", caps)
	}
	// Configured languages win over what the model reports.
	caps = testResolver(newFakeGateway(t), Config{Languages: []string{"ro"}}, user("a")).resolve(t.Context())
	if !slices.Equal(caps.Languages, []string{"ro"}) {
		t.Fatalf("%+v", caps)
	}
}

func TestOverridesPinAndFilter(t *testing.T) {
	g := newFakeGateway(t)
	cfg := Config{TTSModel: "speaches-ai/piper-en_US-amy-low", STTModel: "custom/whisper"}
	caps := testResolver(g, cfg, user("a")).resolve(t.Context())
	if caps.ttsModel != "speaches-ai/piper-en_US-amy-low" || caps.sttModel != "custom/whisper" || !slices.Equal(caps.Voices, []string{"amy"}) || caps.DefaultVoice != "amy" {
		t.Fatalf("pinned models: %+v", caps)
	}
	// VOICE_VOICES restricts the discovered list; unknown entries are dropped; the default must be offered.
	caps = testResolver(g, Config{Voices: []string{"bf_emma", "nope", "am_adam"}, DefaultVoice: "am_adam"}, user("a")).resolve(t.Context())
	if !slices.Equal(caps.Voices, []string{"bf_emma", "am_adam"}) || caps.DefaultVoice != "am_adam" {
		t.Fatalf("filter: %+v", caps)
	}
	caps = testResolver(g, Config{Voices: []string{"nope"}}, user("a")).resolve(t.Context())
	if caps.Speech || caps.SpeechReason == "" {
		t.Fatalf("a filter that matches nothing must turn speech off with a reason: %+v", caps)
	}
	// af_heart is the default when present, the first voice otherwise.
	caps = testResolver(g, Config{Voices: []string{"bf_emma", "am_adam"}}, user("a")).resolve(t.Context())
	if caps.DefaultVoice != "bf_emma" {
		t.Fatalf("%+v", caps)
	}
}

func TestNothingInstalledExplainsWhy(t *testing.T) {
	g := newFakeGateway(t)
	g.set(200, `{"object":"list","data":[]}`)
	caps := testResolver(g, Config{}, user("a")).resolve(t.Context())
	if caps.Transcription || caps.Speech || caps.TranscriptionReason == "" || caps.SpeechReason == "" {
		t.Fatalf("%+v", caps)
	}
}

func TestDiscoveryTTLSingleFlightAndFailureFallback(t *testing.T) {
	g := newFakeGateway(t)
	now := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	var clock sync.Mutex
	advance := func(d time.Duration) { clock.Lock(); now = now.Add(d); clock.Unlock() }
	r := testResolver(g, Config{DiscoveryTTL: 10 * time.Minute}, user("alice"))
	r.disc.now = func() time.Time { clock.Lock(); defer clock.Unlock(); return now }

	// A burst of concurrent first requests makes one gateway call.
	g.delay = 100 * time.Millisecond
	var wg sync.WaitGroup
	for range 20 {
		wg.Add(1)
		go func() { defer wg.Done(); r.resolve(context.Background()) }()
	}
	wg.Wait()
	if g.calls.Load() != 1 {
		t.Fatalf("single-flight: %d calls", g.calls.Load())
	}
	g.delay = 0

	// Within the TTL nothing is fetched, and another user's request shares the result.
	advance(9 * time.Minute)
	r.token = user("bob")
	r.resolve(context.Background())
	if g.calls.Load() != 1 {
		t.Fatalf("cache: %d calls", g.calls.Load())
	}

	// After the TTL a failing refresh keeps serving the last good result (and records the attempt).
	g.set(503, `unavailable`)
	advance(2 * time.Minute)
	caps := r.resolve(context.Background())
	if g.calls.Load() != 2 || !caps.Speech || !caps.Transcription || caps.SpeechReason != "" {
		t.Fatalf("stale fallback: %d calls, %+v", g.calls.Load(), caps)
	}
	if g.auth[1] != "Bearer bob-token" {
		t.Fatalf("refresh should use the requesting user's token, got %q", g.auth[1])
	}
	// During the backoff no new attempt is made; afterwards it retries and recovers.
	advance(10 * time.Second)
	r.resolve(context.Background())
	if g.calls.Load() != 2 {
		t.Fatalf("backoff: %d calls", g.calls.Load())
	}
	g.set(200, speachesModels)
	advance(discoveryBackoff)
	if caps = r.resolve(context.Background()); g.calls.Load() != 3 || !caps.Speech {
		t.Fatalf("recovery: %d calls, %+v", g.calls.Load(), caps)
	}
}

func TestFailureWithoutAnyGoodResultReportsUnavailableAndRetries(t *testing.T) {
	g := newFakeGateway(t)
	g.set(401, `{"error":"jwt"}`)
	r := testResolver(g, Config{}, user("a"))
	now := time.Now()
	r.disc.now = func() time.Time { return now }
	caps := r.resolve(t.Context())
	if caps.Transcription || caps.Speech || caps.SpeechReason == "" || caps.TranscriptionReason == "" {
		t.Fatalf("%+v", caps)
	}
	if g.calls.Load() != 1 {
		t.Fatal(g.calls.Load())
	}
	r.resolve(t.Context())
	if g.calls.Load() != 1 {
		t.Fatal("must back off after a failure")
	}
	g.set(200, speachesModels)
	now = now.Add(discoveryBackoff + time.Second)
	if caps = r.resolve(t.Context()); !caps.Speech {
		t.Fatalf("did not recover: %+v", caps)
	}
}

func TestPinnedSTTWorksWhileDiscoveryFails(t *testing.T) {
	g := newFakeGateway(t)
	g.set(500, "boom")
	caps := testResolver(g, Config{STTModel: "Systran/faster-whisper-small"}, user("a")).resolve(t.Context())
	if !caps.Transcription || caps.Speech || caps.SpeechReason == "" {
		t.Fatalf("%+v", caps)
	}
}

func TestVoicesEndpointIsTheFallbackForModelsWithoutVoices(t *testing.T) {
	g := newFakeGateway(t)
	g.set(200, `{"object":"list","data":[{"id":"speaches-ai/Kokoro-82M-v1.0-ONNX","task":"text-to-speech","owned_by":"x"}]}`)
	voices := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			_, _ = w.Write([]byte(`{"object":"list","data":[{"id":"speaches-ai/Kokoro-82M-v1.0-ONNX","task":"text-to-speech","owned_by":"x"}]}`))
		case "/v1/audio/voices":
			_, _ = w.Write([]byte(`{"object":"list","voices":[{"name":"af_heart","language":"en-us","gender":"female","id":"af_heart"}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer voices.Close()
	r := newResolver(Config{BaseURL: voices.URL + "/v1", MaxUploadBytes: 1 << 20, MaxRecordSeconds: 60}, user("a"))
	if caps := r.resolve(t.Context()); !caps.Speech || !slices.Equal(caps.Voices, []string{"af_heart"}) {
		t.Fatalf("%+v", caps)
	}
}
