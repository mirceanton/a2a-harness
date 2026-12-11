-- +goose Up
CREATE EXTENSION IF NOT EXISTS pgcrypto;

CREATE TABLE users (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    keycloak_subject text NOT NULL UNIQUE,
    display_name text NOT NULL DEFAULT '',
    email text NOT NULL DEFAULT '',
    preferences jsonb NOT NULL DEFAULT '{}'::jsonb,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE threads (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    owner_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    target_kind text NOT NULL CHECK (target_kind IN ('MODEL','AGENT')),
    target jsonb NOT NULL,
    model_id text,
    mcp_server_ids jsonb NOT NULL DEFAULT '[]'::jsonb,
    title text NOT NULL DEFAULT '',
    origin text NOT NULL DEFAULT 'CHAT' CHECK (origin IN ('CHAT','AUTOMATION_RUN')),
    target_locked boolean NOT NULL DEFAULT false,
    last_activity timestamptz NOT NULL DEFAULT now(),
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX threads_owner_activity_idx ON threads(owner_id,last_activity DESC,id);
CREATE TABLE messages (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    thread_id uuid NOT NULL REFERENCES threads(id) ON DELETE CASCADE,
    author text NOT NULL CHECK (author IN ('USER','AGENT','MODEL')),
    agent_name text,
    content_parts jsonb NOT NULL DEFAULT '[]'::jsonb,
    a2a_task_id text,
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX messages_thread_created_idx ON messages(thread_id,created_at,id);
CREATE TABLE agent_contexts (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    owner_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    thread_id uuid NOT NULL UNIQUE REFERENCES threads(id) ON DELETE CASCADE,
    agent_name text NOT NULL,
    a2a_context_id text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE(owner_id,a2a_context_id)
);
CREATE TABLE tasks (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    owner_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    thread_id uuid NOT NULL REFERENCES threads(id) ON DELETE CASCADE,
    a2a_task_id text NOT NULL UNIQUE,
    a2a_context_id text NOT NULL,
    state text NOT NULL CHECK (state IN ('TASK_STATE_WORKING','TASK_STATE_INPUT_REQUIRED','TASK_STATE_COMPLETED','TASK_STATE_FAILED','TASK_STATE_CANCELED','TASK_STATE_SUBMITTED','TASK_STATE_AUTH_REQUIRED','TASK_STATE_REJECTED')),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE(owner_id,a2a_context_id,a2a_task_id)
);
CREATE INDEX tasks_thread_created_idx ON tasks(thread_id,created_at);
CREATE INDEX tasks_owner_context_idx ON tasks(owner_id,a2a_context_id);
CREATE TABLE automations (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    owner_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    name text NOT NULL,
    trigger_kind text NOT NULL CHECK (trigger_kind IN ('CRON','WEBHOOK')),
    cron_expression text,
    time_zone text,
    webhook_secret_hash text,
    target jsonb NOT NULL,
    prompt_template text NOT NULL,
    policy text NOT NULL CHECK (policy IN ('READ_ONLY','APPROVAL_REQUIRED')),
    notification_settings jsonb NOT NULL DEFAULT '{}'::jsonb,
    continuity boolean NOT NULL DEFAULT false,
    paused boolean NOT NULL DEFAULT false,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX automations_owner_idx ON automations(owner_id,created_at DESC);
CREATE TABLE runs (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    automation_id uuid NOT NULL REFERENCES automations(id) ON DELETE CASCADE,
    owner_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    thread_id uuid UNIQUE REFERENCES threads(id) ON DELETE SET NULL,
    state text NOT NULL CHECK (state IN ('TASK_STATE_WORKING','TASK_STATE_INPUT_REQUIRED','TASK_STATE_COMPLETED','TASK_STATE_FAILED','TASK_STATE_CANCELED','TASK_STATE_SUBMITTED','TASK_STATE_AUTH_REQUIRED','TASK_STATE_REJECTED')),
    trigger_description text NOT NULL DEFAULT '',
    started_at timestamptz NOT NULL DEFAULT now(),
    finished_at timestamptz
);
CREATE INDEX runs_automation_started_idx ON runs(automation_id,started_at DESC);
CREATE INDEX runs_owner_started_idx ON runs(owner_id,started_at DESC);
CREATE TABLE attachments (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    owner_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    thread_id uuid NOT NULL REFERENCES threads(id) ON DELETE CASCADE,
    s3_key text NOT NULL UNIQUE,
    name text NOT NULL DEFAULT '',
    content_type text NOT NULL,
    size_bytes bigint NOT NULL CHECK(size_bytes >= 0),
    expired boolean NOT NULL DEFAULT false,
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE shares (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    owner_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    thread_id uuid NOT NULL REFERENCES threads(id) ON DELETE CASCADE,
    snapshot jsonb NOT NULL,
    options jsonb NOT NULL DEFAULT '{}'::jsonb,
    created_at timestamptz NOT NULL DEFAULT now(),
    revoked_at timestamptz
);
CREATE INDEX shares_thread_idx ON shares(thread_id,created_at DESC);
CREATE TABLE connected_apps (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    owner_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    app_id text NOT NULL,
    credential_type text NOT NULL CHECK (credential_type IN ('TOKEN','OAUTH')),
    status text NOT NULL DEFAULT 'CONNECTED' CHECK (status IN ('CONNECTED','EXPIRED')),
    scopes jsonb NOT NULL DEFAULT '[]'::jsonb,
    mcp_server_ids jsonb NOT NULL DEFAULT '[]'::jsonb,
    added_at timestamptz NOT NULL DEFAULT now(),
    last_used_at timestamptz,
    rejected_at timestamptz,
    UNIQUE(owner_id,app_id)
);
-- Credentials deliberately live outside Postgres in the encrypted T24 credential store.
CREATE TABLE agent_requests (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    requested_by uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    kind text NOT NULL CHECK (kind IN ('AGENT','TEAM')),
    name text NOT NULL,
    pr_number bigint,
    state text NOT NULL CHECK (state IN ('OPEN','MERGED','READY','FAILED','CLOSED')),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE notification_settings (
    user_id uuid PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    channels jsonb NOT NULL DEFAULT '{}'::jsonb,
    event_matrix jsonb NOT NULL DEFAULT '{}'::jsonb,
    quiet_hours jsonb NOT NULL DEFAULT '{}'::jsonb,
    updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE audit_log (
    id bigserial PRIMARY KEY,
    actor_id uuid REFERENCES users(id) ON DELETE SET NULL,
    action text NOT NULL,
    subject_type text NOT NULL,
    subject_id text NOT NULL,
    details jsonb NOT NULL DEFAULT '{}'::jsonb,
    occurred_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX audit_log_subject_idx ON audit_log(subject_type,subject_id,occurred_at DESC);
CREATE TABLE approvals (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    task_id uuid NOT NULL UNIQUE REFERENCES tasks(id) ON DELETE CASCADE,
    owner_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    requesting_agent text NOT NULL,
    title text NOT NULL DEFAULT '',
    description text NOT NULL DEFAULT '',
    diff text,
    state text NOT NULL DEFAULT 'APPROVAL_STATE_PENDING' CHECK (state IN ('APPROVAL_STATE_PENDING','APPROVAL_STATE_APPROVED','APPROVAL_STATE_REJECTED','APPROVAL_STATE_EXPIRED','APPROVAL_STATE_CANCELED')),
    expires_at timestamptz NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    decided_at timestamptz
);
CREATE INDEX approvals_pending_owner_expiry_idx ON approvals(owner_id,expires_at) WHERE state='APPROVAL_STATE_PENDING';
-- Durable events are independent of browser connections; bigserial provides the per-thread resume cursor.
CREATE TABLE chat_events (
    id bigserial PRIMARY KEY,
    thread_id uuid NOT NULL REFERENCES threads(id) ON DELETE CASCADE,
    payload jsonb NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX chat_events_thread_cursor_idx ON chat_events(thread_id,id);
-- Session rows keep only a hash of the cookie ID; encrypted OIDC token material is opaque to SQL.
CREATE TABLE sessions (
    id_hash bytea PRIMARY KEY,
    user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    encrypted_tokens bytea NOT NULL,
    expires_at timestamptz NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX sessions_expiry_idx ON sessions(expires_at);

-- +goose Down
DROP TABLE sessions, chat_events, approvals, audit_log, notification_settings, agent_requests,
    connected_apps, shares, attachments, runs, automations, tasks, agent_contexts,
    messages, threads, users CASCADE;
