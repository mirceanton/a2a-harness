package notify

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/mirceanton/a2a-harness/backend/internal/db"
	"github.com/mirceanton/a2a-harness/backend/internal/worker"
	"github.com/riverqueue/river"
)

type Service struct {
	queries                 *db.Queries
	jobs                    *worker.Registry
	channels                map[string]Channel
	defaultTopic, publicURL string
	// defaultPushoverKey is the owner's key; see Settings.pushoverKey for who may use it.
	defaultPushoverKey string
	pushoverForAll     bool
}
type JobArgs struct {
	UserID  uuid.UUID `json:"user_id"`
	Event   Event     `json:"event"`
	Message Message   `json:"message"`
}

func (JobArgs) Kind() string { return "notification" }

type deliveryWorker struct {
	river.WorkerDefaults[JobArgs]
	service *Service
}

func (w *deliveryWorker) Work(ctx context.Context, job *river.Job[JobArgs]) error {
	// Channels already delivered on an earlier attempt are recorded as the job's output; a retry skips
	// them so a transient failure on one channel never re-sends the channels that succeeded.
	var delivered []string
	if out := job.Output(); len(out) > 0 {
		_ = json.Unmarshal(out, &delivered)
	}
	return w.service.deliver(ctx, job.Args, delivered)
}
func (s *Service) Notify(ctx context.Context, userID uuid.UUID, event Event, message Message) error {
	if s.jobs == nil {
		return errors.New("notification service unavailable")
	}
	_, err := s.jobs.Insert(ctx, JobArgs{UserID: userID, Event: event, Message: message}, nil)
	return err
}
func (s *Service) settings(ctx context.Context, id uuid.UUID) (Settings, error) {
	row, err := s.queries.GetNotificationSettings(ctx, pgtype.UUID{Bytes: id, Valid: true})
	if errors.Is(err, pgx.ErrNoRows) {
		return Settings{}, nil
	}
	if err != nil {
		return Settings{}, err
	}
	return decodeSettings(row.Channels, row.EventMatrix, row.QuietHours)
}

// recipient resolves the user's destination for every configured channel.
func (s *Service) recipient(ctx context.Context, userID uuid.UUID, settings Settings) (Recipient, error) {
	r := Recipient{Topic: settings.topic(s.defaultTopic)}
	if _, ok := s.channels["pushover"]; ok {
		user, err := s.queries.GetUser(ctx, pgtype.UUID{Bytes: userID, Valid: true})
		if err != nil {
			return r, err
		}
		r.PushoverKey = settings.pushoverKey(s.defaultPushoverKey, user.IsAdmin, s.pushoverForAll)
	}
	return r, nil
}

// available lists the channels that can reach the recipient.
func (s *Service) available(r Recipient) []string {
	var out []string
	if _, ok := s.channels["ntfy"]; ok && r.Topic != "" {
		out = append(out, "ntfy")
	}
	if _, ok := s.channels["pushover"]; ok && r.PushoverKey != "" {
		out = append(out, "pushover")
	}
	return out
}
func (s *Service) deliver(ctx context.Context, args JobArgs, delivered []string) error {
	settings, err := s.settings(ctx, args.UserID)
	if err != nil {
		return err
	}
	recipient, err := s.recipient(ctx, args.UserID, settings)
	if err != nil {
		return err
	}
	routes := settings.routes(args.Event, s.available(recipient))
	if len(routes) == 0 {
		return nil
	}
	if args.Event != ApprovalNeededEvent && args.Event != RunFailedEvent {
		until, e := settings.Quiet.quietUntil(time.Now())
		if e != nil {
			return e
		}
		if !until.IsZero() {
			if d := time.Until(until); d > 0 {
				return river.JobSnooze(d)
			}
		}
	}
	// Try every channel so one failing channel does not block the others. A transient failure retries
	// the job; only when all failures are permanent is the job cancelled.
	var transient, permanent error
	for _, name := range routes {
		if slices.Contains(delivered, name) {
			continue // sent on an earlier attempt; a retry must not send it again
		}
		c, ok := s.channels[name]
		if !ok || (name == "pushover" && recipient.PushoverKey == "") {
			continue
		}
		if err := c.Send(ctx, recipient, args.Message); err != nil {
			err = fmt.Errorf("%s delivery: %w", name, err)
			var p *PermanentError
			if errors.As(err, &p) {
				permanent = errors.Join(permanent, err)
			} else {
				transient = errors.Join(transient, err)
			}
		} else {
			delivered = append(delivered, name)
			// Output is persisted when the attempt ends even if it fails, so the next attempt sees it.
			// Outside a worker (direct calls in tests) there is no job to record on.
			_ = river.RecordOutput(ctx, delivered)
		}
	}
	if transient != nil {
		return transient
	}
	if permanent != nil {
		return river.JobCancel(permanent)
	}
	return nil
}

// Connected names the channels that can reach the user right now: deployed, enabled and with a destination.
func (s *Service) Connected(ctx context.Context, userID uuid.UUID) ([]string, error) {
	if s.queries == nil {
		return nil, nil
	}
	settings, err := s.settings(ctx, userID)
	if err != nil {
		return nil, err
	}
	recipient, err := s.recipient(ctx, userID, settings)
	if err != nil {
		return nil, err
	}
	return s.available(recipient), nil
}

// Test sends directly, bypassing routing and quiet hours.
func (s *Service) Test(ctx context.Context, userID uuid.UUID, channel string) error {
	if s.queries == nil {
		return errors.New("notification service unavailable")
	}
	settings, err := s.settings(ctx, userID)
	if err != nil {
		return err
	}
	c, ok := s.channels[channel]
	if !ok {
		return errors.New("channel not available")
	}
	recipient, err := s.recipient(ctx, userID, settings)
	if err != nil {
		return err
	}
	if !slices.Contains(s.available(recipient), channel) {
		return errors.New("channel not configured")
	}
	return c.Send(ctx, recipient, Message{Title: "Test notification", Body: "Notifications are working.", ClickURL: s.publicURL})
}
func (s *Service) link(path string) string {
	if s.publicURL == "" {
		return ""
	}
	return strings.TrimRight(s.publicURL, "/") + path
}
func (s *Service) ApprovalNeeded(ctx context.Context, ownerID, approvalID, threadID uuid.UUID, title string) error {
	link := s.link("/inbox?approval=" + url.QueryEscape(approvalID.String()))
	msg := Message{Title: "Approval needed", Body: title, Priority: 4, ClickURL: link, Tags: []string{"warning"}}
	if link != "" {
		msg.Actions = []Action{{Label: "Approve", URL: link}, {Label: "Reject", URL: link}}
	}
	return s.Notify(ctx, ownerID, ApprovalNeededEvent, msg)
}
func (s *Service) RunFailed(ctx context.Context, ownerID, threadID uuid.UUID, title, reason string) error {
	return s.Notify(ctx, ownerID, RunFailedEvent, Message{Title: title, Body: reason, Priority: 4, ClickURL: s.chatLink(threadID), Tags: []string{"warning"}})
}

// RunFinished tells the owner an automation run ended well.
func (s *Service) RunFinished(ctx context.Context, ownerID, threadID uuid.UUID, title, body string) error {
	return s.Notify(ctx, ownerID, RunFinishedEvent, Message{Title: title, Body: body, ClickURL: s.chatLink(threadID), Tags: []string{"white_check_mark"}})
}

// chatLink opens the chat, or the inbox for a run that never got one.
func (s *Service) chatLink(threadID uuid.UUID) string {
	if threadID == uuid.Nil {
		return s.link("/inbox")
	}
	return s.link("/chat/" + threadID.String())
}
