package a2a

import (
	"cmp"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/a2aproject/a2a-go/v2/a2a"
	harnessv1 "github.com/mirceanton/a2a-harness/backend/gen/harness/v1"
	"google.golang.org/protobuf/types/known/structpb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const (
	metaPartType = "kagent.dev/a2a/part-type"
	metaTimeline = "kagent.dev/a2a/timeline-position"
	partCall     = "function_call"
	partResponse = "function_response"
	transferTool = "transfer_to_agent"
	inviteTool   = "invoke_agent"
	needsConfirm = "requires confirmation"
)

// Update is what one A2A event contributes to a chat.
type Update struct {
	// Inline bytes stay out of protobufs. The tracker fills these messages
	// with owned attachment references before committing the events.
	files []generatedFile
	// Events are the normalised chat events, in order. Ids are assigned when they are stored.
	Events []*harnessv1.ChatEvent
	// TaskID and ContextID come from the event (empty for a bare Message).
	TaskID, ContextID string
	// State is the task state the event carries; empty when it carries none.
	State a2a.TaskState
	// Pause is set whenever the event reports an input-required task, even if its approval event was already
	// emitted (for example in a repeated snapshot). Consumers must treat it as idempotent.
	Pause *Pause
}

type generatedFile struct {
	message         *harnessv1.Message
	name, mediaType string
	data            []byte
}

// Pause is a decoded input-required payload (HITL extension).
type Pause struct {
	Kind      harnessv1.ApprovalKind
	TaskID    string
	ContextID string
	// Agent is the agent asking: the team member after a transfer, otherwise the endpoint's agent.
	Agent string
	// Hint is Kagent's human-readable prompt.
	Hint string
	// Tools lists the pending calls of a tool_approval_request; one decision answers all.
	Tools []*harnessv1.ApprovalTool
	// Questions and RequestID belong to an ask_user_request.
	Questions []*harnessv1.ApprovalQuestion
	RequestID string
}

// Normalizer turns the events of one task into chat events. It is stateful (artifact text so far, tool
// calls seen, current sub-agent) and not safe for concurrent use; build one per task run and Seed it
// with the thread's stored events when resuming, so a snapshot only produces what is missing.
type Normalizer struct {
	// Agent is the catalog name of the agent the chat talks to.
	Agent string
	// Now timestamps events and stands in for missing Kagent timeline positions.
	Now func() time.Time

	taskID string
	state  a2a.TaskState
	order  []string
	msgs   map[string]*textMsg
	calls  map[string]*toolCall
	member string
	pauses map[string]bool
	// Bound outstanding raw parts across all unfinished artifacts.
	pendingBytes, pendingFiles int
}

type textMsg struct {
	files        []generatedFile
	skippedFiles bool
	text         string
	done         bool
	agent        string
}

type toolCall struct {
	agent    string
	member   string // delegated-to agent for invoke_agent
	started  time.Time
	finished bool
}

// NewNormalizer creates a normalizer for the task taskID (empty until the first event names it).
func NewNormalizer(agent, taskID string) *Normalizer {
	return &Normalizer{Agent: agent, Now: time.Now, taskID: taskID,
		msgs: map[string]*textMsg{}, calls: map[string]*toolCall{}, pauses: map[string]bool{}}
}

// ProtoState maps an A2A v1 task state to the API enum.
func ProtoState(s a2a.TaskState) harnessv1.TaskState {
	if v, ok := harnessv1.TaskState_value["TASK_STATE_"+strings.TrimPrefix(string(s), "TASK_STATE_")]; ok {
		return harnessv1.TaskState(v)
	}
	return harnessv1.TaskState_TASK_STATE_UNSPECIFIED
}

// DBState maps an A2A task state to the tasks.state column value.
func DBState(s a2a.TaskState) string { return strings.TrimPrefix(string(s), "TASK_STATE_") }

// StateFromDB is the inverse of DBState.
func StateFromDB(s string) a2a.TaskState { return a2a.TaskState("TASK_STATE_" + s) }

// Paused reports states in which the task waits for the user and its stream ends.
func Paused(s a2a.TaskState) bool {
	return s == a2a.TaskStateInputRequired || s == a2a.TaskStateAuthRequired
}

// Seed teaches the normalizer what a stored event already said.
func (n *Normalizer) Seed(ev *harnessv1.ChatEvent) {
	switch e := ev.GetEvent().(type) {
	case *harnessv1.ChatEvent_MessageStarted:
		m := e.MessageStarted.GetMessage()
		n.message(m.GetId(), m.GetAgentName())
	case *harnessv1.ChatEvent_MessageDelta:
		d := e.MessageDelta
		m := n.message(d.GetMessageId(), "")
		if d.GetAppend() {
			m.text += d.GetText()
		} else {
			m.text = d.GetText()
		}
	case *harnessv1.ChatEvent_MessageCompleted:
		msg := e.MessageCompleted.GetMessage()
		m := n.message(msg.GetId(), msg.GetAgentName())
		m.done, m.text = true, partsText(msg.GetParts())
	case *harnessv1.ChatEvent_ToolCallStarted:
		n.calls[e.ToolCallStarted.GetId()] = &toolCall{agent: e.ToolCallStarted.GetAgentName()}
		n.rememberMember(e.ToolCallStarted.GetAgentName())
	case *harnessv1.ChatEvent_ToolCallFinished:
		c := n.calls[e.ToolCallFinished.GetId()]
		if c == nil {
			c = &toolCall{agent: e.ToolCallFinished.GetAgentName()}
			n.calls[e.ToolCallFinished.GetId()] = c
		}
		c.finished = true
	case *harnessv1.ChatEvent_TaskStateChange:
		if n.taskID == "" || e.TaskStateChange.GetTaskId() == n.taskID {
			n.state = a2a.TaskState("TASK_STATE_" + strings.TrimPrefix(e.TaskStateChange.GetState().String(), "TASK_STATE_"))
		}
	case *harnessv1.ChatEvent_ApprovalRequested:
		a := e.ApprovalRequested
		n.pauses[pauseKey(a.GetTaskId(), a.GetKind(), a.GetRequestId(), a.GetTools())] = true
	}
}

func (n *Normalizer) rememberMember(agent string) {
	if agent != "" && agent != n.Agent {
		n.member = agent
	}
}

func (n *Normalizer) message(id, agent string) *textMsg {
	m := n.msgs[id]
	if m == nil {
		if agent == "" {
			agent = n.currentAgent()
		}
		m = &textMsg{agent: agent}
		n.msgs[id] = m
		n.order = append(n.order, id)
	}
	return m
}

func (n *Normalizer) currentAgent() string {
	if n.member != "" {
		return n.member
	}
	return n.Agent
}

// Normalize maps one A2A event.
func (n *Normalizer) Normalize(ev a2a.Event) Update {
	var u Update
	switch e := ev.(type) {
	case *a2a.Task:
		u.TaskID, u.ContextID = string(e.ID), e.ContextID
		n.adopt(e.ID)
		for _, a := range e.Artifacts {
			n.artifact(&u, a, false, false, true)
		}
		n.status(&u, e.Status)
	case *a2a.TaskStatusUpdateEvent:
		u.TaskID, u.ContextID = string(e.TaskID), e.ContextID
		n.adopt(e.TaskID)
		n.status(&u, e.Status)
		if e.Status.State.Terminal() {
			n.emitAgentErrors(&u, metadataErrors(e.Metadata))
		}
	case *a2a.TaskArtifactUpdateEvent:
		u.TaskID, u.ContextID = string(e.TaskID), e.ContextID
		n.adopt(e.TaskID)
		n.artifact(&u, e.Artifact, e.Append, e.LastChunk, false)
	case *a2a.Message:
		u.ContextID = e.ContextID
		n.content(&u, e.ID, "", e.Parts, false, true, false)
	}
	return u
}

func (n *Normalizer) adopt(id a2a.TaskID) {
	if n.taskID == "" {
		n.taskID = string(id)
	}
}

func (n *Normalizer) emit(u *Update, f func(*harnessv1.ChatEvent)) {
	ev := &harnessv1.ChatEvent{CreatedAt: timestamppb.New(n.Now())}
	f(ev)
	u.Events = append(u.Events, ev)
}

// artifact handles text, inline files and tool parts. snapshot is true for artifacts of a Task snapshot, whose text is
// the complete text so far rather than a chunk.
func (n *Normalizer) artifact(u *Update, a *a2a.Artifact, appendText, last, snapshot bool) {
	if a == nil {
		return
	}
	n.content(u, string(a.ID), a.Name, a.Parts, appendText, last, snapshot)
	at := metaTime(a.Metadata)
	for _, p := range a.Parts {
		data, ok := p.Data().(map[string]any)
		if !ok {
			continue
		}
		switch p.Metadata[metaPartType] {
		case partCall:
			n.call(u, data, at)
		case partResponse:
			n.response(u, data, at)
		}
	}
}

func (n *Normalizer) content(u *Update, id, name string, parts a2a.ContentParts, appendText, last, snapshot bool) {
	text := partsPlain(parts)
	var files []generatedFile
	remote := false
	for _, p := range parts {
		// Never dereference agent URLs or accept agent-supplied attachment IDs.
		if raw, ok := p.Content.(a2a.Raw); ok {
			files = append(files, generatedFile{name: cmp.Or(p.Filename, name, "attachment"), mediaType: p.MediaType, data: raw})
		} else if p.URL() != "" {
			remote = true
		}
	}
	if remote && text == "" && len(files) == 0 {
		text = "Remote agent files aren’t available in this chat."
	}
	if text == "" && len(files) == 0 {
		return
	}
	_, existed := n.msgs[id]
	m := n.message(id, "")
	if !existed {
		n.emit(u, func(e *harnessv1.ChatEvent) {
			e.Event = &harnessv1.ChatEvent_MessageStarted{MessageStarted: &harnessv1.MessageStarted{Message: n.protoMessage(id, m, "")}}
		})
	}
	if !m.done {
		if !appendText || snapshot {
			n.releaseFiles(m)
			m.skippedFiles = false
		}
		for _, file := range files {
			if n.pendingFiles >= 32 || len(file.data) > (32<<20)-n.pendingBytes {
				m.skippedFiles = true
				break
			}
			n.pendingBytes += len(file.data)
			n.pendingFiles++
			m.files = append(m.files, file)
		}
	}
	prev := m.text
	switch {
	case snapshot, !appendText:
		m.text = text
	default:
		m.text += text
	}
	if snapshot && m.text == prev && existed {
		return
	}
	if m.done && m.text == prev {
		return
	}
	if text != "" || prev != "" {
		n.emit(u, func(e *harnessv1.ChatEvent) {
			e.Event = &harnessv1.ChatEvent_MessageDelta{MessageDelta: &harnessv1.MessageDelta{
				MessageId: id, Text: text, Append: appendText && !snapshot, LastChunk: last,
			}}
		})
	}
	if last {
		n.complete(u, id, m)
	}
}

func (n *Normalizer) releaseFiles(m *textMsg) {
	for _, file := range m.files {
		n.pendingBytes -= len(file.data)
	}
	n.pendingFiles -= len(m.files)
	m.files = nil
}

func (n *Normalizer) complete(u *Update, id string, m *textMsg) {
	if m.done {
		return
	}
	m.done = true
	msg := n.protoMessage(id, m, m.text)
	for _, file := range m.files {
		file.message = msg
		u.files = append(u.files, file)
	}
	n.releaseFiles(m)
	if m.skippedFiles {
		msg.Parts = append(msg.Parts, &harnessv1.Part{Content: &harnessv1.Part_Text{Text: "\nSome files exceeded the attachment limit."}})
	}
	n.emit(u, func(e *harnessv1.ChatEvent) {
		e.Event = &harnessv1.ChatEvent_MessageCompleted{MessageCompleted: &harnessv1.MessageCompleted{Message: msg}}
	})
	if m.agent != n.Agent && m.text != "" {
		n.emit(u, func(e *harnessv1.ChatEvent) {
			e.Event = &harnessv1.ChatEvent_SubAgentFinding{SubAgentFinding: &harnessv1.SubAgentFinding{
				AgentName: m.agent, Parts: []*harnessv1.Part{{Content: &harnessv1.Part_Text{Text: m.text}}},
			}}
		})
	}
}

func (n *Normalizer) flush(u *Update) {
	for _, id := range n.order {
		if m := n.msgs[id]; !m.done {
			n.complete(u, id, m)
		}
	}
}

func (n *Normalizer) protoMessage(id string, m *textMsg, text string) *harnessv1.Message {
	msg := &harnessv1.Message{Id: id, Author: harnessv1.MessageAuthor_MESSAGE_AUTHOR_AGENT, TaskId: n.taskID,
		AgentName: m.agent, CreatedAt: timestamppb.New(n.Now())}
	if text != "" {
		msg.Parts = []*harnessv1.Part{{Content: &harnessv1.Part_Text{Text: text}}}
	}
	return msg
}

func (n *Normalizer) call(u *Update, data map[string]any, at time.Time) {
	id, _ := data["id"].(string)
	name, _ := data["name"].(string)
	args, _ := data["args"].(map[string]any)
	if name == transferTool {
		// A hand-off to a native sub-agent (S2). Its text and tool calls follow in the same task.
		if to, _ := args["agent_name"].(string); to != "" {
			n.rememberMember(to)
		}
		return
	}
	if n.calls[id] != nil {
		return
	}
	c := &toolCall{agent: n.currentAgent(), started: at}
	if c.started.IsZero() {
		c.started = n.Now()
	}
	if name == inviteTool {
		if a, ok := args["agent"].(map[string]any); ok {
			c.member, _ = a["name"].(string)
		}
	}
	n.calls[id] = c
	n.emit(u, func(e *harnessv1.ChatEvent) {
		e.Event = &harnessv1.ChatEvent_ToolCallStarted{ToolCallStarted: &harnessv1.ToolCall{
			Id: id, AgentName: c.agent, ToolName: name, Arguments: toStruct(args),
		}}
	})
}

func (n *Normalizer) response(u *Update, data map[string]any, at time.Time) {
	id, _ := data["id"].(string)
	name, _ := data["name"].(string)
	if name == transferTool {
		return
	}
	resp, _ := data["response"].(map[string]any)
	errText, _ := resp["error"].(string)
	if status, _ := resp["status"].(string); strings.Contains(errText, needsConfirm) || status == "pending" {
		return // the call is parked until the owner decides or answers; the pause carries it
	}
	c := n.calls[id]
	if c == nil {
		c = &toolCall{agent: n.currentAgent(), started: at}
		n.calls[id] = c
		n.emit(u, func(e *harnessv1.ChatEvent) {
			e.Event = &harnessv1.ChatEvent_ToolCallStarted{ToolCallStarted: &harnessv1.ToolCall{Id: id, AgentName: c.agent, ToolName: name}}
		})
	}
	if c.finished {
		return
	}
	c.finished = true
	if at.IsZero() {
		at = n.Now()
	}
	finished := &harnessv1.ToolCall{Id: id, AgentName: c.agent, ToolName: name, Result: toStruct(resp), Error: errText}
	if !c.started.IsZero() && at.After(c.started) {
		finished.DurationMs = at.Sub(c.started).Milliseconds()
	}
	n.emit(u, func(e *harnessv1.ChatEvent) {
		e.Event = &harnessv1.ChatEvent_ToolCallFinished{ToolCallFinished: finished}
	})
	if errText != "" && notConnectedText.MatchString(errText) {
		ce := classifyText(errText)
		n.emit(u, func(e *harnessv1.ChatEvent) { e.Event = &harnessv1.ChatEvent_Error{Error: ce} })
	}
	if name == inviteTool && c.member != "" {
		out, _ := resp["output"].(map[string]any)
		if text, _ := out["text"].(string); text != "" {
			n.emit(u, func(e *harnessv1.ChatEvent) {
				e.Event = &harnessv1.ChatEvent_SubAgentFinding{SubAgentFinding: &harnessv1.SubAgentFinding{
					AgentName: c.member, Parts: []*harnessv1.Part{{Content: &harnessv1.Part_Text{Text: text}}},
				}}
			})
		}
	}
}

func (n *Normalizer) status(u *Update, st a2a.TaskStatus) {
	if st.State == a2a.TaskStateUnspecified {
		return
	}
	u.State = st.State
	changed := st.State != n.state
	if changed && (st.State.Terminal() || Paused(st.State)) {
		n.flush(u)
	}
	if changed {
		n.state = st.State
		n.emit(u, func(e *harnessv1.ChatEvent) {
			e.Event = &harnessv1.ChatEvent_TaskStateChange{TaskStateChange: &harnessv1.TaskStateChange{TaskId: n.taskID, State: ProtoState(st.State)}}
		})
		if st.State == a2a.TaskStateFailed || st.State == a2a.TaskStateRejected {
			if errs := agentErrors(messageParts(st.Message)); len(errs) > 0 {
				n.emitAgentErrors(u, errs)
				return
			}
			text := strings.TrimSpace(partsPlain(messageParts(st.Message)))
			if text == "" {
				text = "The agent could not finish this turn"
			}
			ce := classifyText(text)
			n.emit(u, func(e *harnessv1.ChatEvent) { e.Event = &harnessv1.ChatEvent_Error{Error: ce} })
		}
	}
	if st.State == a2a.TaskStateInputRequired {
		n.pause(u, st.Message)
	}
}

func messageParts(m *a2a.Message) a2a.ContentParts {
	if m == nil {
		return nil
	}
	return m.Parts
}

func (n *Normalizer) pause(u *Update, msg *a2a.Message) {
	payload := hitlPayload(msg)
	p := &Pause{TaskID: n.taskID, ContextID: u.ContextID, Agent: n.currentAgent(), Hint: strings.TrimSpace(partsPlain(messageParts(msg)))}
	switch payload["type"] {
	case "tool_approval_request":
		p.Kind = harnessv1.ApprovalKind_APPROVAL_KIND_TOOL_APPROVAL
		if hint, _ := payload["hint"].(string); hint != "" {
			p.Hint = hint
		}
		list, _ := payload["tools"].([]any)
		for _, item := range list {
			t, _ := item.(map[string]any)
			args, _ := t["args"].(map[string]any)
			id, _ := t["id"].(string)
			call, _ := t["call_id"].(string)
			name, _ := t["name"].(string)
			p.Tools = append(p.Tools, &harnessv1.ApprovalTool{Id: id, CallId: call, Name: name, Args: toStruct(args)})
		}
	case "ask_user_request":
		p.Kind = harnessv1.ApprovalKind_APPROVAL_KIND_ASK_USER
		p.RequestID, _ = payload["id"].(string)
		list, _ := payload["questions"].([]any)
		for _, item := range list {
			q, _ := item.(map[string]any)
			question := &harnessv1.ApprovalQuestion{}
			question.Question, _ = q["question"].(string)
			question.Multiple, _ = q["multiple"].(bool)
			if choices, ok := q["choices"].([]any); ok {
				for _, c := range choices {
					if s, ok := c.(string); ok {
						question.Choices = append(question.Choices, s)
					}
				}
			}
			p.Questions = append(p.Questions, question)
		}
	default:
		// No structured payload: the send lacked the HITL extension, or the agent paused for something else.
		// Nothing can answer it except cancelling (S3), so say so instead of showing a card.
		u.Pause = p
		key := pauseKey(n.taskID, p.Kind, "", nil)
		if !n.pauses[key] {
			n.pauses[key] = true
			ce := &harnessv1.ChatError{Code: harnessv1.ChatErrorCode_CHAT_ERROR_CODE_OTHER,
				Message: "The agent is waiting for input this app cannot answer: " + p.Hint}
			n.emit(u, func(e *harnessv1.ChatEvent) { e.Event = &harnessv1.ChatEvent_Error{Error: ce} })
		}
		return
	}
	u.Pause = p
	key := pauseKey(n.taskID, p.Kind, p.RequestID, p.Tools)
	if n.pauses[key] {
		return
	}
	n.pauses[key] = true
	approval := &harnessv1.Approval{
		TaskId: n.taskID, AgentName: p.Agent, Description: p.Hint, State: harnessv1.ApprovalState_APPROVAL_STATE_PENDING,
		Kind: p.Kind, Tools: p.Tools, Questions: p.Questions, RequestId: p.RequestID, CreatedAt: timestamppb.New(n.Now()),
		Origin: harnessv1.Origin_ORIGIN_CHAT,
	}
	var names []string
	for _, t := range p.Tools {
		names = append(names, t.GetName())
	}
	approval.Title = strings.Join(names, ", ")
	if p.Kind == harnessv1.ApprovalKind_APPROVAL_KIND_ASK_USER && len(p.Questions) > 0 {
		approval.Title = p.Questions[0].GetQuestion()
	}
	n.emit(u, func(e *harnessv1.ChatEvent) {
		e.Event = &harnessv1.ChatEvent_ApprovalRequested{ApprovalRequested: approval}
	})
}

func pauseKey(task string, kind harnessv1.ApprovalKind, requestID string, tools []*harnessv1.ApprovalTool) string {
	ids := make([]string, 0, len(tools))
	for _, t := range tools {
		ids = append(ids, t.GetId())
	}
	return fmt.Sprintf("%s|%d|%s|%s", task, kind, requestID, strings.Join(ids, ","))
}

func hitlPayload(m *a2a.Message) map[string]any {
	if m == nil {
		return nil
	}
	p, _ := m.Metadata[HITLExtension].(map[string]any)
	return p
}

func partsPlain(parts a2a.ContentParts) string {
	var b strings.Builder
	for _, p := range parts {
		b.WriteString(p.Text())
	}
	return b.String()
}

func partsText(parts []*harnessv1.Part) string {
	var b strings.Builder
	for _, p := range parts {
		b.WriteString(p.GetText())
	}
	return b.String()
}

func metaTime(meta map[string]any) time.Time {
	s, _ := meta[metaTimeline].(string)
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return time.Time{}
	}
	return t
}

func toStruct(v any) *structpb.Struct {
	if v == nil {
		return nil
	}
	b, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	var m map[string]any
	if json.Unmarshal(b, &m) != nil {
		m = map[string]any{"value": v}
	}
	s, err := structpb.NewStruct(m)
	if err != nil {
		return nil
	}
	return s
}
