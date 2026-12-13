package voice

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func testProxy(server *httptest.Server) *proxy {
	return newProxy(Config{
		BaseURL: server.URL + "/v1", STTModel: "whisper-local", TTSModel: "kokoro-local",
		Languages: []string{"en", "ro"}, Voices: []string{"af_heart", "af_bella"}, DefaultVoice: "af_heart",
		MaxUploadBytes: 64 << 10, MaxRecordSeconds: 1,
	}, func(context.Context) (string, error) { return "alice-access-token", nil })
}

func recording(frames int) []byte {
	raw := make([]byte, 44+frames*2)
	copy(raw, "RIFF")
	copy(raw[8:], "WAVEfmt ")
	copy(raw[36:], "data")
	for offset, value := range map[int]int{4: len(raw) - 8, 16: 16, 24: 8000, 28: 16000, 40: frames * 2} {
		binary.LittleEndian.PutUint32(raw[offset:], uint32(value))
	}
	for offset, value := range map[int]uint16{20: 1, 22: 1, 32: 2, 34: 16} {
		binary.LittleEndian.PutUint16(raw[offset:], value)
	}
	return raw
}

func TestTranscriptionMultipart(t *testing.T) {
	raw := recording(4000)
	for _, language := range []string{"", "ro"} {
		t.Run("language="+language, func(t *testing.T) {
			up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "POST" || r.URL.Path != "/v1/audio/transcriptions" ||
					r.Header.Get("Authorization") != "Bearer alice-access-token" {
					t.Errorf("unexpected upstream request: %s %s, auth %q", r.Method, r.URL, r.Header.Get("Authorization"))
				}
				if err := r.ParseMultipartForm(1 << 20); err != nil {
					t.Error(err)
					w.WriteHeader(400)
					return
				}
				defer func() { _ = r.MultipartForm.RemoveAll() }()
				if r.FormValue("model") != "whisper-local" || r.FormValue("language") != language {
					t.Errorf("wrong multipart fields: %v", r.MultipartForm.Value)
				}
				if language == "" && len(r.MultipartForm.Value["language"]) != 0 {
					t.Error("auto-detect should omit language")
				}
				f, h, err := r.FormFile("file")
				if err != nil {
					t.Error(err)
					w.WriteHeader(400)
					return
				}
				defer func() { _ = f.Close() }()
				got, _ := io.ReadAll(f)
				if h.Filename != "recording.wav" || h.Header.Get("Content-Type") != "audio/wav" || !bytes.Equal(raw, got) {
					t.Error("recording was not forwarded intact as WAV")
				}
				_, _ = io.WriteString(w, `{"text":"Salut!"}`)
			}))
			defer up.Close()
			req := httptest.NewRequest("POST", "/api/voice/transcriptions?language="+language, bytes.NewReader(raw))
			req.Header.Set("Content-Type", "audio/wav")
			res := httptest.NewRecorder()
			testProxy(up).transcribe(res, req)
			if res.Code != http.StatusOK || strings.TrimSpace(res.Body.String()) != `{"text":"Salut!"}` || res.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("unexpected transcription response: %d %s", res.Code, res.Body)
			}
		})
	}
}

func TestUploadRejectedBeforeGateway(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Error("an invalid upload reached the gateway")
		w.WriteHeader(500)
	}))
	defer up.Close()
	malformed := recording(1)
	binary.LittleEndian.PutUint32(malformed[40:], 0) // inconsistent declared size
	for _, tc := range []struct {
		name        string
		contentType string
		body        []byte
		code        int
	}{
		{"wrong MIME", "audio/webm", recording(8000), 415},
		{"not WAV", "audio/wav", []byte("hello"), 400},
		{"forged duration", "audio/wav", malformed, 400},
		{"too long", "audio/wav", recording(8001), 413},
		{"too large", "audio/wav", recording(32768), 413},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest("POST", "/api/voice/transcriptions", bytes.NewReader(tc.body))
			req.Header.Set("Content-Type", tc.contentType)
			res := httptest.NewRecorder()
			testProxy(up).transcribe(res, req)
			if res.Code != tc.code {
				t.Fatalf("response: %d %s", res.Code, res.Body)
			}
		})
	}
}

func TestSpeechStreams(t *testing.T) {
	next := make(chan struct{})
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var got map[string]string
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil ||
			got["input"] != "Salut" || got["model"] != "kokoro-local" || got["voice"] != "af_bella" || got["response_format"] != "mp3" {
			t.Errorf("unexpected speech json: %v (%v)", got, err)
		}
		if r.Method != "POST" || r.URL.Path != "/v1/audio/speech" || r.Header.Get("Authorization") != "Bearer alice-access-token" {
			t.Error("incorrect route or missing user bearer")
		}
		w.Header().Set("Content-Type", "audio/mpeg")
		_, _ = io.WriteString(w, "first")
		w.(http.Flusher).Flush()
		select {
		case <-next:
			_, _ = io.WriteString(w, "second")
		case <-r.Context().Done():
		}
	}))
	defer up.Close()
	h := testProxy(up)
	backend := httptest.NewServer(http.HandlerFunc(h.speak))
	defer backend.Close()
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Post(backend.URL, "application/json", strings.NewReader(`{"input":"Salut","voice":"af_bella"}`))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	part := make([]byte, 5)
	if _, err := io.ReadFull(resp.Body, part); err != nil || string(part) != "first" {
		t.Fatalf("first chunk wasn't flushed: %q, %v", part, err)
	}
	close(next)
	rest, err := io.ReadAll(resp.Body)
	if err != nil || string(rest) != "second" || resp.StatusCode != 200 ||
		resp.Header.Get("Content-Type") != "audio/mpeg" || resp.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("unexpected speech response: %d %v %q (%v)", resp.StatusCode, resp.Header, rest, err)
	}
}

func TestGatewayErrors(t *testing.T) {
	for _, tc := range []struct {
		status, wantStatus    int
		body, remaining, code string
	}{
		{401, 401, "", "", "session_expired"},
		{403, 403, "", "", "not_allowed"},
		{429, 429, `{"error":{"code":"budget_reached"}}`, "", "budget_reached"},
		{429, 429, "", "0", "budget_reached"},
		{429, 429, `{"error":{"message":"provider throttle"}}`, "0", "rate_limited"},
		{429, 429, "", "18", "rate_limited"},
		{500, 502, "private provider detail", "", "upstream"},
	} {
		t.Run(tc.code+"/"+tc.remaining, func(t *testing.T) {
			up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("X-RateLimit-Remaining", tc.remaining)
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			}))
			defer up.Close()
			req := httptest.NewRequest("POST", "/api/voice/speech", strings.NewReader(`{"input":"Salut"}`))
			req.Header.Set("Content-Type", "application/json")
			res := httptest.NewRecorder()
			testProxy(up).speak(res, req)
			body := map[string]string{}
			if err := json.Unmarshal(res.Body.Bytes(), &body); err != nil ||
				res.Code != tc.wantStatus || body["code"] != tc.code || strings.Contains(res.Body.String(), "private provider detail") {
				t.Fatalf("bad error: %d %s", res.Code, res.Body)
			}
		})
	}
}

// With only the URL configured, requests use the discovered models and voices, and an unreachable gateway
// answers 503 with the reason instead of failing the server.
func TestProxyUsesDiscoveredModelsAndReportsUnavailable(t *testing.T) {
	var upstream struct{ model, voice string }
	g := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			_, _ = w.Write([]byte(speachesModels))
		case "/v1/audio/speech":
			var body map[string]string
			_ = json.NewDecoder(r.Body).Decode(&body)
			upstream.model, upstream.voice = body["model"], body["voice"]
			w.Header().Set("Content-Type", "audio/mpeg")
			_, _ = w.Write([]byte("mp3"))
		default:
			http.NotFound(w, r)
		}
	}))
	p := newProxy(Config{BaseURL: g.URL + "/v1", MaxUploadBytes: 1 << 20, MaxRecordSeconds: 60},
		func(context.Context) (string, error) { return "t", nil })
	rec := httptest.NewRecorder()
	req0 := httptest.NewRequest("POST", "/api/voice/speech", strings.NewReader(`{"input":"hi","voice":"bf_emma"}`))
	req0.Header.Set("Content-Type", "application/json")
	p.speak(rec, req0)
	if rec.Code != 200 || upstream.model != "speaches-ai/Kokoro-82M-v1.0-ONNX" || upstream.voice != "bf_emma" {
		t.Fatalf("%d %+v", rec.Code, upstream)
	}
	g.Close()
	down := newProxy(Config{BaseURL: g.URL + "/v1", MaxUploadBytes: 1 << 20, MaxRecordSeconds: 60},
		func(context.Context) (string, error) { return "t", nil })
	req := httptest.NewRequest("POST", "/api/voice/speech", strings.NewReader(`{"input":"hi"}`))
	req.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	down.speak(rec, req)
	if rec.Code != 503 || !strings.Contains(rec.Body.String(), "unavailable") {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
}
