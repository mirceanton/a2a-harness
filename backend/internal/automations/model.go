package automations

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	harnessv1 "github.com/mirceanton/a2a-harness/backend/gen/harness/v1"
	"github.com/mirceanton/a2a-harness/backend/internal/db"
	"github.com/robfig/cron/v3"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// Trigger kinds and run states as stored.
const (
	kindCron    = "CRON"
	kindWebhook = "WEBHOOK"

	runQueued    = "QUEUED"
	runRunning   = "RUNNING"
	runWaiting   = "WAITING"
	runSucceeded = "SUCCEEDED"
	runFailed    = "FAILED"
	runCanceled  = "CANCELED"

	// testKeyPrefix marks trigger keys of test runs; they are unique per call and never take part in idempotency.
	testKeyPrefix = "test:"
)

func pg(id uuid.UUID) pgtype.UUID { return pgtype.UUID{Bytes: id, Valid: true} }

func fromPG(id pgtype.UUID) uuid.UUID { return uuid.UUID(id.Bytes) }

func finalState(s string) bool { return s == runSucceeded || s == runFailed || s == runCanceled }

// notifySettings is stored in automations.notification_settings.
type notifySettings struct {
	OnlyApprovalOrFailure bool `json:"notify_only_approval_or_failure"`
}

func loadSettings(raw []byte) notifySettings {
	var s notifySettings
	_ = json.Unmarshal(raw, &s)
	return s
}

// cronParser accepts the five standard fields and descriptors such as @daily. @every is refused (see schedule).
var cronParser = cron.NewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow | cron.Descriptor)

// schedule parses a cron expression in the given IANA zone (empty means UTC). Fire times are wall-clock times in
// that zone, so "0 9 * * *" in Europe/Bucharest moves with daylight saving.
func schedule(expr, zone string) (cron.Schedule, *time.Location, error) {
	if zone == "" {
		zone = "UTC"
	}
	loc, err := time.LoadLocation(zone)
	if err != nil {
		return nil, nil, fmt.Errorf("unknown time zone %q", zone)
	}
	parsed, err := cronParser.Parse(expr)
	if err != nil {
		return nil, nil, fmt.Errorf("invalid cron expression: %w", err)
	}
	spec, ok := parsed.(*cron.SpecSchedule)
	if !ok {
		return nil, nil, errors.New("@every schedules are not supported; use a cron expression")
	}
	spec.Location = loc
	return spec, loc, nil
}

// Stored policy names (the automations.policy CHECK constraint).
const (
	policyReadOnly         = "READ_ONLY"
	policyApprovalRequired = "APPROVAL_REQUIRED"
	policyAutoApprove      = "AUTO_APPROVE"
)

func policyName(p harnessv1.AutomationPolicy) (string, error) {
	switch p {
	case harnessv1.AutomationPolicy_AUTOMATION_POLICY_UNSPECIFIED, harnessv1.AutomationPolicy_AUTOMATION_POLICY_READ_ONLY:
		return policyReadOnly, nil // the safe default
	case harnessv1.AutomationPolicy_AUTOMATION_POLICY_APPROVAL_REQUIRED:
		return policyApprovalRequired, nil
	case harnessv1.AutomationPolicy_AUTOMATION_POLICY_AUTO_APPROVE:
		return policyAutoApprove, nil
	}
	return "", errors.New("unknown policy")
}

func policyOf(s string) harnessv1.AutomationPolicy {
	switch s {
	case policyApprovalRequired:
		return harnessv1.AutomationPolicy_AUTOMATION_POLICY_APPROVAL_REQUIRED
	case policyAutoApprove:
		return harnessv1.AutomationPolicy_AUTOMATION_POLICY_AUTO_APPROVE
	}
	return harnessv1.AutomationPolicy_AUTOMATION_POLICY_READ_ONLY
}

func targetOf(raw []byte) *harnessv1.AgentTarget {
	var t harnessv1.AgentTarget
	if protojson.Unmarshal(raw, &t) != nil {
		return nil
	}
	return &t
}

// stateOf maps the stored run state to the API's task state (see migrations/README.md).
func stateOf(s string) harnessv1.TaskState {
	switch s {
	case runQueued:
		return harnessv1.TaskState_TASK_STATE_SUBMITTED
	case runRunning:
		return harnessv1.TaskState_TASK_STATE_WORKING
	case runWaiting:
		return harnessv1.TaskState_TASK_STATE_INPUT_REQUIRED
	case runSucceeded:
		return harnessv1.TaskState_TASK_STATE_COMPLETED
	case runFailed:
		return harnessv1.TaskState_TASK_STATE_FAILED
	case runCanceled:
		return harnessv1.TaskState_TASK_STATE_CANCELED
	}
	return harnessv1.TaskState_TASK_STATE_UNSPECIFIED
}

// statesFor is the inverse used by the Inbox filter.
func statesFor(s harnessv1.TaskState) []string {
	switch s {
	case harnessv1.TaskState_TASK_STATE_SUBMITTED:
		return []string{runQueued}
	case harnessv1.TaskState_TASK_STATE_WORKING:
		return []string{runRunning}
	case harnessv1.TaskState_TASK_STATE_INPUT_REQUIRED, harnessv1.TaskState_TASK_STATE_AUTH_REQUIRED:
		return []string{runWaiting}
	case harnessv1.TaskState_TASK_STATE_COMPLETED:
		return []string{runSucceeded}
	case harnessv1.TaskState_TASK_STATE_FAILED, harnessv1.TaskState_TASK_STATE_REJECTED:
		return []string{runFailed}
	case harnessv1.TaskState_TASK_STATE_CANCELED:
		return []string{runCanceled}
	}
	return []string{}
}

// runRow is the shared shape of the run queries' rows.
type runRow struct {
	ID, AutomationID, ThreadID pgtype.UUID
	State, Description, Error  string
	Title, AutomationName      string
	Target                     []byte
	StartedAt, FinishedAt      pgtype.Timestamptz
	// ActiveSeconds is elapsed minus merged approval waits; zero until the run finishes.
	ActiveSeconds int64
}

func (r runRow) proto() *harnessv1.Run {
	run := &harnessv1.Run{
		Id: fromPG(r.ID).String(), AutomationId: fromPG(r.AutomationID).String(), State: stateOf(r.State),
		TriggerDescription: r.Description, Error: r.Error, Title: r.Title, Target: targetOf(r.Target),
		StartedAt: timestamppb.New(r.StartedAt.Time), ActiveSeconds: r.ActiveSeconds,
	}
	if run.Title == "" {
		run.Title = r.AutomationName
	}
	if r.ThreadID.Valid {
		run.ChatId = fromPG(r.ThreadID).String()
	}
	if r.FinishedAt.Valid {
		run.FinishedAt = timestamppb.New(r.FinishedAt.Time)
	}
	return run
}

func viewRow(r db.ListRunViewsRow) runRow {
	return runRow{ID: r.ID, AutomationID: r.AutomationID, ThreadID: r.ThreadID, State: r.State, Description: r.TriggerDescription,
		Error: r.Error, Title: r.Title, AutomationName: r.AutomationName, Target: r.Target, StartedAt: r.StartedAt, FinishedAt: r.FinishedAt}
}

func runOf(r db.Run, a db.Automation) runRow {
	return runRow{ID: r.ID, AutomationID: r.AutomationID, ThreadID: r.ThreadID, State: r.State, Description: r.TriggerDescription,
		Error: r.Error, AutomationName: a.Name, Target: a.Target, StartedAt: r.StartedAt, FinishedAt: r.FinishedAt}
}

func protoJSON(m proto.Message) ([]byte, error) { return protojson.Marshal(m) }

func jsonBytes(v any) ([]byte, error) { return json.Marshal(v) }
