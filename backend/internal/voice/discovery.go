package voice

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"
)

// Speaches (the speech server behind the gateway) lists its installed models on GET /v1/models:
//
//	{"object":"list","data":[{"id":"Systran/faster-whisper-small","object":"model","owned_by":"Systran",
//	  "language":["en","ro"],"task":"automatic-speech-recognition"},
//	 {"id":"speaches-ai/Kokoro-82M-v1.0-ONNX","task":"text-to-speech","sample_rate":24000,
//	  "voices":[{"name":"af_heart","language":"en-us","gender":"female","id":"af_heart"}]}]}
//
// The task field tells speech-to-text from text-to-speech, and text-to-speech models carry their voices.
// (src/speaches/routers/models.py, src/speaches/api_types.py and src/speaches/executors/kokoro.py in
// speaches-ai/speaches v0.9.) GET /v1/audio/voices returns the same voices as {"voices":[...]} and is the
// fallback; /v1/models/{id} is not needed, which matters because the gateway does not route it.
const (
	taskSTT = "automatic-speech-recognition"
	taskTTS = "text-to-speech"

	discoveryBackoff = 30 * time.Second
	discoveryTimeout = 10 * time.Second
)

type discoveredModel struct {
	ID        string
	Languages []string
	Voices    []string
}

// discovered is one successful read of the gateway.
type discovered struct {
	stt, tts []discoveredModel
	at       time.Time
}

// discovery reads the speech models and voices with the calling user's token (the gateway accepts only user
// JWTs). The result is shared by all users: one refresh per TTL, single-flight, last good result kept on failure.
type discovery struct {
	baseURL string
	ttl     time.Duration
	client  *http.Client
	now     func() time.Time

	mu       sync.Mutex
	last     *discovered
	failedAt time.Time
	failure  error
	flight   singleflight.Group
}

func newDiscovery(baseURL string, ttl time.Duration) *discovery {
	return &discovery{
		baseURL: baseURL, ttl: ttl, now: time.Now,
		client: &http.Client{Timeout: discoveryTimeout, CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		}},
	}
}

// get returns the cached result when fresh, otherwise refreshes it with token. A failed refresh returns the
// last good result (stale) together with the error; without one it returns only the error. After a failure no
// new attempt is made for discoveryBackoff.
func (d *discovery) get(ctx context.Context, token func(context.Context) (string, error)) (*discovered, error) {
	d.mu.Lock()
	last, failedAt, failure, now := d.last, d.failedAt, d.failure, d.now()
	d.mu.Unlock()
	if last != nil && now.Sub(last.at) < d.ttl {
		return last, nil
	}
	if failure != nil && now.Sub(failedAt) < discoveryBackoff {
		return last, failure
	}
	bearer, err := token(ctx)
	if err != nil || bearer == "" {
		return last, errors.New("sign in again to use speech")
	}
	res, err, _ := d.flight.Do("discover", func() (any, error) {
		// Detached from the first caller's request: other callers wait on this result too.
		fetchCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), discoveryTimeout)
		defer cancel()
		found, err := d.fetch(fetchCtx, bearer)
		d.mu.Lock()
		defer d.mu.Unlock()
		if err != nil {
			d.failedAt, d.failure = d.now(), err
			return d.last, err
		}
		d.last, d.failure = found, nil
		return found, nil
	})
	got, _ := res.(*discovered)
	return got, err
}

func (d *discovery) fetch(ctx context.Context, token string) (*discovered, error) {
	var models struct {
		Data []struct {
			ID       string   `json:"id"`
			Task     string   `json:"task"`
			Language []string `json:"language"`
			Voices   []struct {
				ID   string `json:"id"`
				Name string `json:"name"`
			} `json:"voices"`
		} `json:"data"`
	}
	if err := d.getJSON(ctx, token, "/models", &models); err != nil {
		return nil, err
	}
	out := &discovered{at: d.now()}
	for _, m := range models.Data {
		if m.ID == "" || len(m.ID) > 200 {
			continue
		}
		dm := discoveredModel{ID: m.ID}
		for _, l := range m.Language {
			if code := strings.ToLower(l); languageCode.MatchString(code) && !slices.Contains(dm.Languages, code) {
				dm.Languages = append(dm.Languages, code)
			}
		}
		for _, v := range m.Voices {
			id := v.ID
			if id == "" {
				id = v.Name
			}
			if voiceID.MatchString(id) && !slices.Contains(dm.Voices, id) {
				dm.Voices = append(dm.Voices, id)
			}
		}
		switch m.Task {
		case taskSTT:
			out.stt = append(out.stt, dm)
		case taskTTS:
			out.tts = append(out.tts, dm)
		}
	}
	slices.SortFunc(out.stt, func(a, b discoveredModel) int { return strings.Compare(a.ID, b.ID) })
	slices.SortFunc(out.tts, func(a, b discoveredModel) int { return strings.Compare(a.ID, b.ID) })
	// Models without an embedded voice list: ask the voices endpoint (only meaningful with one TTS model).
	if len(out.tts) > 0 && !slices.ContainsFunc(out.tts, func(m discoveredModel) bool { return len(m.Voices) > 0 }) {
		var voices struct {
			Voices []struct {
				ID   string `json:"id"`
				Name string `json:"name"`
			} `json:"voices"`
		}
		if err := d.getJSON(ctx, token, "/audio/voices", &voices); err == nil {
			for _, v := range voices.Voices {
				id := v.ID
				if id == "" {
					id = v.Name
				}
				if voiceID.MatchString(id) && !slices.Contains(out.tts[0].Voices, id) {
					out.tts[0].Voices = append(out.tts[0].Voices, id)
				}
			}
		}
	}
	return out, nil
}

func (d *discovery) getJSON(ctx context.Context, token, path string, dst any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, d.baseURL+path, nil)
	if err != nil {
		return errors.New("the speech service address is invalid")
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := d.client.Do(req)
	if err != nil {
		return errors.New("the speech service could not be reached")
	}
	defer func() { _ = resp.Body.Close() }()
	switch {
	case resp.StatusCode == http.StatusUnauthorized, resp.StatusCode == http.StatusForbidden:
		return errors.New("the speech service refused this session")
	case resp.StatusCode != http.StatusOK:
		return fmt.Errorf("the speech service answered HTTP %d", resp.StatusCode)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(dst); err != nil {
		return errors.New("the speech service returned an unreadable model list")
	}
	return nil
}
