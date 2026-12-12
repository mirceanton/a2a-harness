package automations

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"text/template"
	"unicode/utf8"
)

const (
	maxTemplateBytes = 16 << 10
	// maxPromptBytes keeps the rendered prompt under the chat's message limit (64 KiB).
	maxPromptBytes = 60 << 10
	truncatedMark  = "\n…[truncated]"
)

// A payload is decoded into jobject and jlist values instead of plain maps and slices so a template can print
// any part of it: {{ .alerts }} renders as JSON rather than Go's map[...] notation. Field access, index and range
// work on them as on the plain types.
type (
	jobject map[string]any
	jlist   []any
)

func (o jobject) String() string { return compactJSON(map[string]any(o)) }
func (l jlist) String() string   { return compactJSON([]any(l)) }

func compactJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	return string(b)
}

// wrap converts decoded JSON into template-friendly values.
func wrap(v any) any {
	switch t := v.(type) {
	case map[string]any:
		out := make(jobject, len(t))
		for k, e := range t {
			out[k] = wrap(e)
		}
		return out
	case []any:
		out := make(jlist, len(t))
		for i, e := range t {
			out[i] = wrap(e)
		}
		return out
	}
	return v
}

// payloadData decodes a payload for templates. An object is used as is; anything else is exposed as .payload.
func payloadData(raw []byte) (jobject, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return jobject{}, nil
	}
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return nil, fmt.Errorf("payload is not JSON: %w", err)
	}
	if o, ok := wrap(v).(jobject); ok {
		return o, nil
	}
	return jobject{"payload": wrap(v)}, nil
}

// funcs is the whole function set a template may call, on top of text/template's builtins (index, len, printf,
// and, or, not, eq...). Nothing here touches the clock, the network or the environment.
var funcs = template.FuncMap{
	"json": func(v any) (string, error) {
		b, err := json.MarshalIndent(v, "", "  ")
		return string(b), err
	},
	"upper": strings.ToUpper,
	"lower": strings.ToLower,
	"trim":  strings.TrimSpace,
	"join": func(sep string, v any) string {
		list, ok := v.(jlist)
		if !ok {
			return fmt.Sprint(v)
		}
		parts := make([]string, len(list))
		for i, e := range list {
			parts[i] = fmt.Sprint(e)
		}
		return strings.Join(parts, sep)
	},
	"truncate": func(n int, s string) string {
		if n < 0 || utf8.RuneCountInString(s) <= n {
			return s
		}
		return string([]rune(s)[:n]) + "…"
	},
	"default": func(def, v any) any {
		if v == nil || v == "" {
			return def
		}
		return v
	},
}

func parseTemplate(text string) (*template.Template, error) {
	if strings.TrimSpace(text) == "" {
		return nil, errors.New("prompt template is required")
	}
	if len(text) > maxTemplateBytes {
		return nil, fmt.Errorf("prompt template is longer than %d KiB", maxTemplateBytes>>10)
	}
	// A missing key renders as empty text, not as "<no value>" or an error: alerts do not all carry every label.
	t, err := template.New("prompt").Funcs(funcs).Option("missingkey=zero").Parse(text)
	if err != nil {
		return nil, fmt.Errorf("prompt template: %w", err)
	}
	return t, nil
}

// errPromptCap stops a template execution whose output reached the prompt cap.
var errPromptCap = errors.New("prompt output cap reached")

// capWriter bounds the output while the template executes: a payload may hold tens of thousands of elements and
// the template body may be 16 KiB, so a range over them would fill memory long before a cut after execution.
type capWriter struct {
	buf bytes.Buffer
	hit bool
}

func (w *capWriter) Write(p []byte) (int, error) {
	limit := maxPromptBytes - len(truncatedMark)
	if w.buf.Len()+len(p) > limit {
		if room := limit - w.buf.Len(); room > 0 {
			w.buf.Write(p[:room])
		}
		w.hit = true
		return 0, errPromptCap
	}
	return w.buf.Write(p)
}

// render fills the template from the payload. A template that fails to execute (a bad index, a wrong type)
// is an error the owner sees on the run; a missing key is not.
func render(text string, payload []byte) (out string, err error) {
	t, err := parseTemplate(text)
	if err != nil {
		return "", err
	}
	data, err := payloadData(payload)
	if err != nil {
		return "", err
	}
	defer func() {
		if r := recover(); r != nil {
			out, err = "", fmt.Errorf("prompt template: %v", r)
		}
	}()
	var w capWriter
	if err := t.Execute(&w, data); err != nil && !errors.Is(err, errPromptCap) {
		if strings.Contains(err.Error(), "nil pointer evaluating") {
			// A missing key is empty text, but reading a field of a missing object is an error in text/template.
			return "", fmt.Errorf("prompt template: %w (the payload has no such object; read optional objects with {{ with .name }}...{{ end }})", err)
		}
		return "", fmt.Errorf("prompt template: %w", err)
	}
	out = strings.ReplaceAll(w.buf.String(), "<no value>", "")
	if w.hit {
		for !utf8.ValidString(out) {
			out = out[:len(out)-1]
		}
		out += truncatedMark
	}
	if strings.TrimSpace(out) == "" {
		return "", errors.New("prompt template rendered an empty prompt")
	}
	return out, nil
}
