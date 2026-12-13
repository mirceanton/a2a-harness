package notify

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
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

// errChannelNotConfigured: the channel exists but this user has no destination for it.
var errChannelNotConfigured = errors.New("channel not configured")

type Service struct {
	queries                 *db.Queries
	jobs                    *worker.Registry
	channels                map[string]Channel
	defaultTopic, publicURL string
	// pushoverToken is the optional operator fallback application token and defaultPushoverKey the owner's
	// key; see Settings.pushoverCredentials for who may use them.
	pushoverToken, defaultPushoverKey string
	pushoverForAll                    bool
	push                              *WebPush
	logger                            *slog.Logger
}

func (s *Service) log() *slog.Logger {
	if s.logger != nil {
		return s.logger
	}
	return slog.Default()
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
	_, pushover := s.channels["pushover"]
	email := s.channels["email"] != nil && settings.Channels["email"].Enabled
	if pushover || email {
		user, err := s.queries.GetUser(ctx, pgID(userID))
		if err != nil {
			return r, err
		}
		if pushover {
			r.PushoverKey, r.PushoverToken = settings.pushoverCredentials(s.pushoverToken, s.defaultPushoverKey, user.IsAdmin, s.pushoverForAll)
		}
		if email {
			r.Email = settings.Channels["email"].Destination
			if r.Email == "" {
				r.Email = user.Email
			}
		}
	}
	return r, nil
}

// available lists the channels that can reach the recipient.
func (s *Service) available(r Recipient, devices []db.PushDevice) []string {
	var out []string
	if _, ok := s.channels["ntfy"]; ok && r.Topic != "" {
		out = append(out, "ntfy")
	}
	if _, ok := s.channels["pushover"]; ok && r.PushoverKey != "" && r.PushoverToken != "" {
		out = append(out, "pushover")
	}
	if s.channels["email"] != nil && mailbox(r.Email) {
		out = append(out, "email")
	}
	if len(devices) != 0 {
		out = append(out, "web_push")
	}
	return out
}

// ConfiguredChannels describes deployment capabilities independently of user destinations.
func (s *Service) ConfiguredChannels() []string {
	var out []string
	for _, name := range []string{"ntfy", "pushover", "email"} {
		if s.channels[name] != nil {
			out = append(out, name)
		}
	}
	if s.push != nil {
		out = append(out, "web_push")
	}
	return out
}

func pgID(id uuid.UUID) pgtype.UUID { return pgtype.UUID{Bytes: id, Valid: true} }

func (s *Service) pushDevices(ctx context.Context, userID uuid.UUID, settings Settings) ([]db.PushDevice, error) {
	if s.push == nil || !settings.Channels["web_push"].Enabled {
		return nil, nil
	}
	return s.queries.ListPushDevices(ctx, db.ListPushDevicesParams{UserID: pgID(userID), VapidPublicKey: s.push.publicKey})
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
	devices, err := s.pushDevices(ctx, args.UserID, settings)
	if err != nil {
		return err
	}
	available := s.available(recipient, devices)
	routes := settings.routes(args.Event, available)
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
	record := func(name, deliveryID string, err error) {
		if err != nil {
			if name != "web_push" { // push failures are logged per device in sendPush
				logFailure(ctx, s.log(), name, err)
			}
			err = fmt.Errorf("%s delivery: %w", name, err)
			var p *PermanentError
			if errors.As(err, &p) {
				permanent = errors.Join(permanent, err)
			} else {
				transient = errors.Join(transient, err)
			}
		} else {
			delivered = append(delivered, deliveryID)
			// Output is persisted when the attempt ends even if it fails, so the next attempt sees it.
			// Outside a worker (direct calls in tests) there is no job to record on.
			_ = river.RecordOutput(ctx, delivered)
		}
	}
	for _, name := range routes {
		if !slices.Contains(available, name) || slices.Contains(delivered, name) {
			continue
		}
		if name != "web_push" {
			record(name, name, s.channels[name].Send(ctx, recipient, args.Message))
			continue
		}
		payload, err := s.pushPayload(ctx, args)
		if err != nil {
			record(name, name, err)
			continue
		}
		for _, device := range devices {
			deliveryID := name + ":" + uuid.UUID(device.ID.Bytes).String()
			if !slices.Contains(delivered, deliveryID) {
				_, err := s.sendPush(ctx, device, payload)
				record(name, deliveryID, err)
			}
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

func (s *Service) sendPush(ctx context.Context, device db.PushDevice, payload pushPayload) (bool, error) {
	sent, _, err := s.sendPushDetailed(ctx, device, payload)
	return sent, err
}

// sendPushDetailed also reports that the push service said the subscription is gone (404/410): the device is
// pruned and that is not an error for the delivery job, but a test must be able to say so.
func (s *Service) sendPushDetailed(ctx context.Context, device db.PushDevice, payload pushPayload) (sent, gone bool, err error) {
	err = s.push.send(ctx, device, payload)
	if errors.Is(err, errPushDeviceGone) {
		var de *DeliveryError
		if errors.As(err, &de) {
			s.log().InfoContext(ctx, "push device pruned", "channel", "web_push", "host", de.Host, "status", de.Code, "reason", de.Reason)
		}
		return false, true, s.queries.PrunePushDevice(ctx, device.ID)
	}
	if err != nil {
		logFailure(ctx, s.log(), "web_push", err)
	}
	return err == nil, false, err
}

func (s *Service) pushPayload(ctx context.Context, args JobArgs) (pushPayload, error) {
	titles := map[Event]string{
		ApprovalNeededEvent: "Approval needed", RunFailedEvent: "Run failed", RunFinishedEvent: "Run finished",
		PRMergedEvent: "Pull request merged", WeeklySummaryEvent: "Weekly usage summary",
	}
	p := pushPayload{Title: titles[args.Event], Path: "/inbox"}
	if p.Title == "" {
		p.Title = "Harness notification"
	}
	m := args.Message
	if m.ChatID != nil && *m.ChatID != uuid.Nil {
		p.Path = "/chat/" + m.ChatID.String()
	}
	if args.Event != ApprovalNeededEvent || m.ApprovalID == nil {
		return p, nil
	}
	a, err := s.queries.GetApproval(ctx, pgID(*m.ApprovalID))
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return p, err
	}
	if err == nil && a.OwnerID == pgID(args.UserID) && a.Kind == "TOOL_APPROVAL" &&
		a.State == "PENDING" && a.ExpiresAt.Time.After(time.Now()) {
		p.ApprovalID = m.ApprovalID.String()
	}
	return p, nil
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
	devices, err := s.pushDevices(ctx, userID, settings)
	if err != nil {
		return nil, err
	}
	return s.available(recipient, devices), nil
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
	if channel == "web_push" && s.push != nil {
		devices, err := s.pushDevices(ctx, userID, settings)
		if err != nil {
			return err
		}
		var failed error
		sent, anyGone := false, false
		for _, device := range devices {
			ok, gone, err := s.sendPushDetailed(ctx, device, pushPayload{Title: "Test notification", Path: "/profile/settings"})
			sent = sent || ok
			anyGone = anyGone || gone
			failed = errors.Join(failed, err)
		}
		if sent {
			return nil
		}
		if failed != nil {
			return failed
		}
		if anyGone {
			return &DeliveryError{Msg: "push device expired", Stage: "push", Code: 410, Cause: errPushDeviceGone}
		}
		s.log().WarnContext(ctx, "web push test found no subscribed device", "channel", "web_push")
		return errors.New("no active push devices")
	}
	recipient, err := s.recipient(ctx, userID, settings)
	if err != nil {
		return err
	}
	if !slices.Contains(s.available(recipient, nil), channel) {
		return errChannelNotConfigured
	}
	err = s.channels[channel].Send(ctx, recipient, Message{Title: "Test notification", Body: "Notifications are working.", ClickURL: s.publicURL})
	if err != nil {
		logFailure(ctx, s.log(), channel, err)
	}
	return err
}
func (s *Service) link(path string) string {
	if s.publicURL == "" {
		return ""
	}
	return strings.TrimRight(s.publicURL, "/") + path
}
func (s *Service) ApprovalNeeded(ctx context.Context, ownerID, approvalID, threadID uuid.UUID, title string) error {
	link := s.link("/inbox?approval=" + url.QueryEscape(approvalID.String()))
	msg := Message{Title: "Approval needed", Body: title, Priority: 4, ClickURL: link, Tags: []string{"warning"}, ChatID: &threadID, ApprovalID: &approvalID}
	if link != "" {
		msg.Actions = []Action{{Label: "Approve", URL: link}, {Label: "Reject", URL: link}}
	}
	return s.Notify(ctx, ownerID, ApprovalNeededEvent, msg)
}
func (s *Service) RunFailed(ctx context.Context, ownerID, threadID uuid.UUID, title, reason string) error {
	return s.Notify(ctx, ownerID, RunFailedEvent, Message{Title: title, Body: reason, Priority: 4, ClickURL: s.chatLink(threadID), Tags: []string{"warning"}, ChatID: &threadID})
}

// RunFinished tells the owner an automation run ended well.
func (s *Service) RunFinished(ctx context.Context, ownerID, threadID uuid.UUID, title, body string) error {
	return s.Notify(ctx, ownerID, RunFinishedEvent, Message{Title: title, Body: body, ClickURL: s.chatLink(threadID), Tags: []string{"white_check_mark"}, ChatID: &threadID})
}

// chatLink opens the chat, or the inbox for a run that never got one.
func (s *Service) chatLink(threadID uuid.UUID) string {
	if threadID == uuid.Nil {
		return s.link("/inbox")
	}
	return s.link("/chat/" + threadID.String())
}
