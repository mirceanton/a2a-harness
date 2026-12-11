package a2a

import "errors"

// ToolDecision answers one pending tool call of a tool_approval_request.
type ToolDecision struct {
	// ID is the request's tools[].id (the ADK correlation id), never call_id.
	ID       string
	Approved bool
	// Reason is shown to the model when rejecting.
	Reason string
}

// ToolApprovalResponse builds the message that resumes a task paused on a tool_approval_request.
// One response decides every call listed in the request. The extension URI is set both in the
// message's extensions (see SendParams) and in its metadata; with only metadata Kagent delivers the
// message as plain text and the task stays paused (S3).
func ToolApprovalResponse(task TaskRef, decisions []ToolDecision) (SendParams, error) {
	if task.TaskID == "" || task.ContextID == "" {
		return SendParams{}, errors.New("a2a: task and context id are required to resume a task")
	}
	if len(decisions) == 0 {
		return SendParams{}, errors.New("a2a: at least one decision is required")
	}
	approvals := make([]any, 0, len(decisions))
	approved := true
	for _, d := range decisions {
		if d.ID == "" {
			return SendParams{}, errors.New("a2a: decision without a tool id")
		}
		entry := map[string]any{"id": d.ID, "approved": d.Approved}
		if !d.Approved {
			approved = false
			if d.Reason != "" {
				entry["rejection_reason"] = d.Reason
			}
		}
		approvals = append(approvals, entry)
	}
	text := "Approved."
	if !approved {
		text = "Rejected."
	}
	return SendParams{
		TaskID: task.TaskID, ContextID: task.ContextID, Text: text,
		Metadata: map[string]any{HITLExtension: map[string]any{"type": "tool_approval_response", "approvals": approvals}},
	}, nil
}

// AskUserResponse builds the message answering an ask_user_request. Answers are in question order and
// each answer is a list of strings (several for multiple-choice questions).
func AskUserResponse(task TaskRef, requestID string, answers [][]string) (SendParams, error) {
	if task.TaskID == "" || task.ContextID == "" {
		return SendParams{}, errors.New("a2a: task and context id are required to resume a task")
	}
	if requestID == "" || len(answers) == 0 {
		return SendParams{}, errors.New("a2a: request id and at least one answer are required")
	}
	list := make([]any, 0, len(answers))
	for _, a := range answers {
		items := make([]any, 0, len(a))
		for _, s := range a {
			items = append(items, s)
		}
		list = append(list, map[string]any{"answer": items})
	}
	return SendParams{
		TaskID: task.TaskID, ContextID: task.ContextID, Text: "Answered.",
		Metadata: map[string]any{HITLExtension: map[string]any{"type": "ask_user_response", "id": requestID, "answers": list}},
	}, nil
}
