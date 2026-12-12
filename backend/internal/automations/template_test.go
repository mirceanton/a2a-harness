package automations

import (
	"strings"
	"testing"
)

const alertmanagerBody = `{
  "version": "4", "groupKey": "{}:{alertname=\"HighCPU\"}", "status": "firing", "receiver": "harness",
  "commonLabels": {"alertname": "HighCPU", "severity": "critical"},
  "alerts": [{"status": "firing", "labels": {"alertname": "HighCPU", "instance": "node-1"}, "startsAt": "2026-12-12T08:00:00Z"}]
}`

func TestTemplateFillsAlertmanagerPayload(t *testing.T) {
	out, err := render(`Alert {{ .commonLabels.alertname }} is {{ .status }} ({{ .commonLabels.severity | upper }}).
First instance: {{ (index .alerts 0).labels.instance }}
All: {{ .alerts }}
Missing: [{{ .commonLabels.team }}] [{{ .nothing }}] [{{ with .nothing }}{{ .at }}{{ end }}]
{{ range .alerts }}- {{ .labels.alertname | default "?" }}
{{ end }}`, []byte(alertmanagerBody))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"Alert HighCPU is firing (CRITICAL).",
		"First instance: node-1",
		`All: [{"labels":{"alertname":"HighCPU","instance":"node-1"},"startsAt":"2026-12-12T08:00:00Z","status":"firing"}]`,
		"Missing: [] [] []",
		"- HighCPU",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "<no value>") {
		t.Errorf("a missing key leaked <no value>:\n%s", out)
	}
}

func TestTemplateEdgeCases(t *testing.T) {
	if out, err := render(`got {{ .payload }}`, []byte(`[1,2]`)); err != nil || out != "got [1,2]" {
		t.Errorf("array payload: %q %v", out, err)
	}
	if out, err := render(`plain`, nil); err != nil || out != "plain" {
		t.Errorf("empty payload: %q %v", out, err)
	}
	for name, c := range map[string]struct{ tmpl, body string }{
		"syntax":         {`{{ .a `, `{}`},
		"unknown fn":     {`{{ exec "ls" }}`, `{}`},
		"bad json":       {`x`, `{nope`},
		"bad index":      {`{{ index .alerts 3 }}`, `{"alerts":[]}`},
		"empty":          {`{{ .nothing }}`, `{}`},
		"nested missing": {`{{ .nothing.at.all }}`, `{}`},
	} {
		if _, err := render(c.tmpl, []byte(c.body)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	long, err := render(`{{ .text }}`, []byte(`{"text":"`+strings.Repeat("é", maxPromptBytes)+`"}`))
	if err != nil || len(long) > maxPromptBytes || !strings.HasSuffix(long, "[truncated]") {
		t.Errorf("long prompt: len %d, err %v", len(long), err)
	}
}

// The cap must stop the execution itself: 20k elements times an 8 KiB body would be ~160 MiB of output if the
// template ran to the end before being cut.
func TestTemplateCapStopsRunawayOutput(t *testing.T) {
	tmpl := "{{range .a}}" + strings.Repeat("x", 8<<10) + "{{end}}"
	payload := `{"a":[` + strings.TrimSuffix(strings.Repeat("1,", 20000), ",") + `]}`
	out, err := render(tmpl, []byte(payload))
	if err != nil || len(out) > maxPromptBytes || !strings.HasSuffix(out, "[truncated]") {
		t.Fatalf("runaway output: len %d, err %v", len(out), err)
	}
}
