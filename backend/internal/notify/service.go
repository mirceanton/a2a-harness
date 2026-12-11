package notify

import (
	"context"
	"errors"
	"fmt"
	"net/url"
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
	return w.service.deliver(ctx, job.Args)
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
func (s *Service) deliver(ctx context.Context, args JobArgs) error {
	settings, err := s.settings(ctx, args.UserID)
	if err != nil {
		return err
	}
	topic := settings.topic(s.defaultTopic)
	routes := settings.routes(args.Event, topic)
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
	for _, name := range routes {
		c, ok := s.channels[name]
		if !ok {
			continue
		}
		if err := c.Send(ctx, Recipient{Topic: topic}, args.Message); err != nil {
			return fmt.Errorf("%s delivery: %w", name, err)
		}
	}
	return nil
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
	topic := settings.topic(s.defaultTopic)
	if topic == "" {
		return errors.New("channel not configured")
	}
	return c.Send(ctx, Recipient{Topic: topic}, Message{Title: "Test notification", Body: "Notifications are working.", ClickURL: s.publicURL})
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
	return s.Notify(ctx, ownerID, RunFailedEvent, Message{Title: title, Body: reason, Priority: 4, ClickURL: s.link("/chat/" + threadID.String()), Tags: []string{"warning"}})
}
