// Package notify routes and delivers user notifications.
package notify

import (
	"context"

	"github.com/google/uuid"
)

type Event string

const (
	ApprovalNeededEvent Event = "approval_needed"
	RunFailedEvent      Event = "run_failed"
	RunFinishedEvent    Event = "run_finished"
	PRMergedEvent       Event = "pr_merged"
	WeeklySummaryEvent  Event = "weekly_usage"
)

// Recipient holds per-channel destinations; a channel ignores the fields it does not use.
type Recipient struct{ Topic, PushoverKey, PushoverToken, Email string }

// PermanentError marks a delivery failure that retrying cannot fix (bad credentials, invalid request).
type PermanentError struct{ Err error }

func (e *PermanentError) Error() string { return e.Err.Error() }
func (e *PermanentError) Unwrap() error { return e.Err }

type Action struct {
	Label string `json:"label"`
	URL   string `json:"url"`
}
type Message struct {
	Title    string   `json:"title"`
	Body     string   `json:"body"`
	Priority int      `json:"priority,omitempty"`
	ClickURL string   `json:"click_url,omitempty"`
	Tags     []string `json:"tags,omitempty"`
	Actions  []Action `json:"actions,omitempty"`
	// Only used to construct the minimal Web Push payload.
	ChatID     *uuid.UUID `json:"chat_id,omitempty"`
	ApprovalID *uuid.UUID `json:"approval_id,omitempty"`
}
type Channel interface {
	Name() string
	Send(context.Context, Recipient, Message) error
}
