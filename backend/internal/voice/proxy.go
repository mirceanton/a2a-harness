package voice

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/mirceanton/a2a-harness/backend/internal/a2a"
)

type proxy struct {
	cfg      Config
	token    func(context.Context) (string, error)
	client   *http.Client
	resolver *resolver
}

func newProxy(cfg Config, token func(context.Context) (string, error)) *proxy {
	return &proxy{
		cfg: cfg, token: token, resolver: newResolver(cfg, token),
		client: &http.Client{Timeout: 5 * time.Minute, CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		}},
	}
}

func (p *proxy) capabilities(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, p.resolver.resolve(r.Context()).Capabilities)
}

func (p *proxy) transcribe(w http.ResponseWriter, r *http.Request) {
	caps := p.resolver.resolve(r.Context())
	if !caps.Transcription {
		failure(w, http.StatusServiceUnavailable, "unavailable", caps.TranscriptionReason)
		return
	}
	language := r.URL.Query().Get("language")
	if language != "" && !slices.Contains(caps.Languages, language) {
		failure(w, http.StatusBadRequest, "language", "That dictation language is not available.")
		return
	}
	if !hasType(r, "audio/wav") {
		failure(w, http.StatusUnsupportedMediaType, "format", "Upload mono PCM WAV audio.")
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, int64(caps.MaxUploadBytes)))
	if err != nil {
		badBody(w, err)
		return
	}
	rate, valid := pcmWAV(raw)
	if !valid {
		failure(w, http.StatusBadRequest, "format", "Invalid mono PCM WAV recording.")
		return
	}
	if len(raw)-44 > rate*2*caps.MaxRecordSeconds {
		failure(w, http.StatusRequestEntityTooLarge, "duration", "The recording exceeds the duration limit.")
		return
	}
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	// All writes go to a bytes.Buffer; fixed headers and fields cannot fail.
	_ = form.WriteField("model", caps.sttModel)
	if language != "" {
		_ = form.WriteField("language", language)
	}
	file, _ := form.CreatePart(textproto.MIMEHeader{
		"Content-Disposition": {`form-data; name="file"; filename="recording.wav"`},
		"Content-Type":        {"audio/wav"},
	})
	_, _ = file.Write(raw)
	_ = form.Close()
	start := time.Now()
	resp := p.upstream(w, r, "/audio/transcriptions", form.FormDataContentType(), &body)
	if resp == nil {
		return
	}
	defer func() { _ = resp.Body.Close() }()
	var result struct {
		Text *string `json:"text"`
	}
	if err := decode(io.LimitReader(resp.Body, 256<<10), &result); err != nil || result.Text == nil {
		failure(w, http.StatusBadGateway, "upstream", "The transcription service returned an invalid response.")
		return
	}
	// Safe diagnostics for empty-transcript reports: sizes and lengths only,
	// never the audio or the transcript text.
	slog.Info("voice transcription",
		"model", caps.sttModel,
		"language", language,
		"upload_bytes", len(raw),
		"audio_seconds", float64(len(raw)-44)/(2*float64(rate)),
		"upstream_ms", time.Since(start).Milliseconds(),
		"text_chars", utf8.RuneCountInString(*result.Text),
	)
	writeJSON(w, http.StatusOK, result)
}

// pcmWAV accepts the browser's canonical 44-byte WAV layout. Derive duration
// from the actual byte count and validated PCM format, not a metadata field.
func pcmWAV(raw []byte) (rate int, valid bool) {
	if len(raw) <= 44 || len(raw)%2 != 0 || string(raw[:4]) != "RIFF" ||
		string(raw[8:16]) != "WAVEfmt " || string(raw[36:40]) != "data" {
		return 0, false
	}
	u32 := func(offset int) int { return int(binary.LittleEndian.Uint32(raw[offset:])) }
	u16 := func(offset int) int { return int(binary.LittleEndian.Uint16(raw[offset:])) }
	rate = u32(24)
	return rate, u32(4) == len(raw)-8 && u32(16) == 16 && u16(20) == 1 && u16(22) == 1 &&
		rate >= 8000 && rate <= 96000 && u32(28) == rate*2 && u16(32) == 2 && u16(34) == 16 && u32(40) == len(raw)-44
}

type speechRequest struct {
	Input string `json:"input"`
	Voice string `json:"voice"`
}

func (p *proxy) speak(w http.ResponseWriter, r *http.Request) {
	caps := p.resolver.resolve(r.Context())
	if !caps.Speech {
		failure(w, http.StatusServiceUnavailable, "unavailable", caps.SpeechReason)
		return
	}
	if !hasType(r, "application/json") {
		failure(w, http.StatusUnsupportedMediaType, "format", "Send speech input as JSON.")
		return
	}
	var input speechRequest
	if err := decode(http.MaxBytesReader(w, r.Body, 32<<10), &input); err != nil {
		badBody(w, err)
		return
	}
	if strings.TrimSpace(input.Input) == "" || utf8.RuneCountInString(input.Input) > 4000 {
		failure(w, http.StatusBadRequest, "input", "Speech input must contain 1–4000 characters.")
		return
	}
	if input.Voice == "" {
		input.Voice = caps.DefaultVoice
	}
	if !slices.Contains(caps.Voices, input.Voice) {
		failure(w, http.StatusBadRequest, "voice", "That voice is not available.")
		return
	}
	body, _ := json.Marshal(struct {
		speechRequest
		Model          string `json:"model"`
		ResponseFormat string `json:"response_format"`
	}{input, caps.ttsModel, "mp3"})
	resp := p.upstream(w, r, "/audio/speech", "application/json", bytes.NewReader(body))
	if resp == nil {
		return
	}
	defer func() { _ = resp.Body.Close() }()
	mediaType, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	switch mediaType {
	case "audio/mpeg", "audio/mp3", "application/octet-stream":
	default:
		failure(w, http.StatusBadGateway, "upstream", "The speech service returned an invalid audio format.")
		return
	}
	w.Header().Set("Content-Type", "audio/mpeg")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	controller := http.NewResponseController(w)
	_ = controller.Flush()
	if _, err := io.Copy(flushingWriter{w, controller}, resp.Body); err != nil {
		// Once audio has started, terminate the response so the client sees the
		// failed transfer instead of treating a truncated reply as complete.
		panic(http.ErrAbortHandler)
	}
}

type flushingWriter struct {
	io.Writer
	controller *http.ResponseController
}

func (w flushingWriter) Write(b []byte) (int, error) {
	n, err := w.Writer.Write(b)
	if err == nil {
		_ = w.controller.Flush()
	}
	return n, err
}

func (p *proxy) upstream(w http.ResponseWriter, r *http.Request, path, contentType string, body io.Reader) *http.Response {
	token, err := p.token(r.Context())
	if err != nil || token == "" {
		failure(w, http.StatusUnauthorized, "session_expired", "Your session expired. Sign in again.")
		return nil
	}
	req, err := http.NewRequestWithContext(r.Context(), http.MethodPost, p.cfg.BaseURL+path, body)
	if err != nil {
		failure(w, http.StatusBadGateway, "upstream", "Could not reach the speech service.")
		return nil
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", contentType)
	resp, err := p.client.Do(req)
	if err != nil {
		failure(w, http.StatusBadGateway, "upstream", "Could not reach the speech service.")
		return nil
	}
	if resp.StatusCode == http.StatusOK {
		return resp
	}
	defer func() { _ = resp.Body.Close() }()
	switch resp.StatusCode {
	case http.StatusUnauthorized:
		failure(w, http.StatusUnauthorized, "session_expired", "The gateway refused your session. Sign in again.")
	case http.StatusForbidden:
		failure(w, http.StatusForbidden, "not_allowed", "You don't have access to this speech service.")
	case http.StatusTooManyRequests:
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
		if value := resp.Header.Get("Retry-After"); value != "" {
			w.Header().Set("Retry-After", value)
		}
		if a2a.IsBudgetLimit(resp.Header, string(raw)) {
			failure(w, resp.StatusCode, "budget_reached", "Budget reached.")
		} else {
			failure(w, resp.StatusCode, "rate_limited", "The speech service is rate limited. Try again in a moment.")
		}
	default:
		failure(w, http.StatusBadGateway, "upstream", "The speech service could not complete the request.")
	}
	return nil
}

func hasType(r *http.Request, want string) bool {
	got, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	return got == want
}

func decode(body io.Reader, dst any) error {
	d := json.NewDecoder(body)
	if err := d.Decode(dst); err != nil {
		return err
	}
	if err := d.Decode(&struct{}{}); err != io.EOF {
		if err != nil {
			return err
		}
		return errors.New("unexpected trailing JSON")
	}
	return nil
}

func badBody(w http.ResponseWriter, err error) {
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		failure(w, http.StatusRequestEntityTooLarge, "size", "The upload exceeds the size limit.")
	} else {
		failure(w, http.StatusBadRequest, "body", "Invalid request body.")
	}
}

func failure(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, map[string]string{"code": code, "message": message})
}

func writeJSON(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(data)
}
