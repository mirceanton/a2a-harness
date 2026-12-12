// Package notify routes and delivers user notifications.
package notify

import "context"

type Event string

const (
	ApprovalNeededEvent Event = "approval_needed"
	RunFailedEvent      Event = "run_failed"
	RunFinishedEvent    Event = "run_finished"
	PRMergedEvent       Event = "pr_merged"
	WeeklySummaryEvent  Event = "weekly_usage"
)

type Recipient struct{ Topic string }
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
}
type Channel interface {
	Name() string
	Send(context.Context, Recipient, Message) error
}
