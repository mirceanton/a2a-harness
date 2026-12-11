package chats

import (
	"encoding/json"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgtype"
	harnessv1 "github.com/mirceanton/a2a-harness/backend/gen/harness/v1"
	"github.com/mirceanton/a2a-harness/backend/internal/db"
	"google.golang.org/protobuf/encoding/protojson"
)

const titleLimit = 60

// mention matches a leading @agent at the very start of a message. "@" anywhere else is plain text.
var mention = regexp.MustCompile(`^@([A-Za-z0-9][A-Za-z0-9._-]*)(?:\s+|$)`)

// parseMention splits a leading @agent from the text. found is false when the text does not start with one.
func parseMention(text string) (agent, rest string, found bool) {
	m := mention.FindStringSubmatch(text)
	if m == nil {
		return "", text, false
	}
	return m[1], strings.TrimSpace(text[len(m[0]):]), true
}

// title is the first message cut to about 60 characters on a word boundary. No model is involved.
func title(text string) string {
	text = strings.Join(strings.Fields(text), " ")
	if utf8.RuneCountInString(text) <= titleLimit {
		return text
	}
	runes := []rune(text)
	cut := string(runes[:titleLimit])
	if runes[titleLimit] != ' ' {
		if i := strings.LastIndexByte(cut, ' '); i > 0 {
			cut = cut[:i]
		}
	}
	return strings.TrimRight(cut, " ,.;:-") + "…"
}

// threadTarget reads the chat's target. A chat created without one is a model chat with no model yet and
// reports no target at all.
func threadTarget(t db.Thread) *harnessv1.Target {
	switch {
	case t.TargetKind == "AGENT" && t.AgentName.Valid:
		kind := harnessv1.AgentKind_AGENT_KIND_AGENT
		var stored harnessv1.Target
		if protojson.Unmarshal(t.Target, &stored) == nil && stored.GetAgent() != nil {
			kind = stored.GetAgent().GetKind()
		}
		return &harnessv1.Target{Target: &harnessv1.Target_Agent{Agent: &harnessv1.AgentTarget{Name: t.AgentName.String, Kind: kind}}}
	case t.TargetKind == "MODEL" && t.ModelID.Valid:
		var servers []string
		_ = json.Unmarshal(t.McpServerIds, &servers)
		return &harnessv1.Target{Target: &harnessv1.Target_Model{Model: &harnessv1.ModelTarget{ModelId: t.ModelID.String, McpServerIds: servers}}}
	}
	return nil
}

// targetColumns maps a target (nil for none) to the thread columns that hold it.
func targetColumns(target *harnessv1.Target) (db.SetThreadTargetParams, error) {
	p := db.SetThreadTargetParams{TargetKind: "MODEL", Target: []byte("{}"), McpServerIds: []byte("[]")}
	switch t := target.GetTarget().(type) {
	case *harnessv1.Target_Agent:
		p.TargetKind = "AGENT"
		p.AgentName = pgtype.Text{String: t.Agent.GetName(), Valid: true}
	case *harnessv1.Target_Model:
		p.ModelID = pgtype.Text{String: t.Model.GetModelId(), Valid: true}
		servers := t.Model.GetMcpServerIds()
		if servers == nil {
			servers = []string{}
		}
		raw, err := json.Marshal(servers)
		if err != nil {
			return p, err
		}
		p.McpServerIds = raw
	default:
		return p, nil
	}
	raw, err := protojson.Marshal(target)
	if err != nil {
		return p, err
	}
	p.Target = raw
	return p, nil
}
