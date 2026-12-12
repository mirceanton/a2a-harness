# Checkpoint 4: automations

Cron schedules and webhooks start runs of a specialized agent or team. Every run is a normal chat owned by the automation's owner (origin "automation run"), sent to the agent with the **owner's identity** (their session token, refreshed in the background), so the owner must have signed in to the app at least once and their session must still be refreshable. A run for an owner without a usable session fails at once, says so, and notifies the owner. Models and the generic chat agent can't be targets.

## Settings

Nothing new has to be set if checkpoints 1 and 3 are in place. What automations use:

| Environment variable | Purpose |
| --- | --- |
| `HARNESS_PUBLIC_URL` | Public app origin used in the webhook URL shown in the UI and in notification links; defaults to the origin of `HARNESS_OIDC_REDIRECT_URL`. Needed on the API. |
| `HARNESS_SESSION_KEY` (and `HARNESS_SESSION_KEYS_OLD`) | The key that already encrypts sessions also encrypts the webhook secrets at rest (AES-GCM keyring). Without it, webhook automations can't be created. Needed on the API and the worker (the worker's `SESSION_KEY` is the same as the API's). |
| `HARNESS_AGENT_NAMESPACES`, `HARNESS_GATEWAY_A2A_URL` | The **worker** now resolves automation targets from the Kagent catalog, so give the worker the same agent namespaces, gateway URL and read access to Kagent `Agent` resources as the API (the Role and the kubeconfig/in-cluster config from checkpoint 1). |
| `HARNESS_A2A_*`, OIDC settings | As for chats; the worker follows its runs with the same tracker. |

No new database setup: migration `00007` adds `runs.error`, and River's own tables are created at startup as before.

## Two worker replicas

Run as many workers as you like; automations are written for it.

- River enqueues the scheduling job (every 15 seconds) from its elected leader only, and runs the jobs it creates on any replica.
- Each cron fire time becomes one run row keyed `UNIQUE(automation_id, trigger_key)` with the fire time as the key. If a leader change makes two replicas compute the same fire time, only the first insert wins, so a schedule never runs twice. The test suite runs two River clients against one database to prove it.
- A fire time is honoured for up to 10 minutes after it (a restart or leader change doesn't lose it); older ones are skipped. A new, edited or resumed automation never makes up fire times from before the change.
- Schedules are evaluated in the automation's IANA time zone (`0 9 * * *` in `Europe/Bucharest` is 09:00 local, including after a clock change). `@every` isn't supported.
- Creating, editing, pausing and deleting take effect on the next tick (at most about 15 seconds); no restart.

## Webhook

URL: `POST {HARNESS_PUBLIC_URL}/api/automations/{automation-id}/webhook`. The UI shows it. It is a public route (no session cookie); the secret is the credential. Route it through the same ingress/HTTPRoute prefix as the other `/api/` routes. The body must be JSON, at most 256 KiB.

The secret is generated on the server, shown **once** when the automation is created (`CreateAutomationResponse.webhook_secret`) and again only when rotated (`RotateWebhookSecret`), and stored encrypted. Rotating invalidates the old one immediately.

Authenticate with **either**:

| Method | Header | For |
| --- | --- | --- |
| Bearer token | `Authorization: Bearer <secret>` | Senders that can't sign, such as Alertmanager |
| HMAC signature | `X-Harness-Signature: sha256=<lowercase hex of HMAC-SHA256(secret, raw body)>` | Everything else |
| HMAC with timestamp | `X-Harness-Signature: sha256=<hex of HMAC-SHA256(secret, "<timestamp>." + raw body)>` and `X-Harness-Timestamp: <unix seconds>` | Replay protection |

The secret string, including its `whsec_` prefix, is the HMAC key. With a timestamp, requests more than 5 minutes away from the server's clock are refused, so a captured request can't be replayed later; without it, a captured signed request can be replayed within the idempotency rules below. Example:

```sh
BODY='{"event":"deploy"}'
TS=$(date +%s)
SIG=$(printf '%s.%s' "$TS" "$BODY" | openssl dgst -sha256 -hmac "$SECRET" -hex | sed 's/^.* //')
curl -X POST "$URL" -H "X-Harness-Timestamp: $TS" -H "X-Harness-Signature: sha256=$SIG" -d "$BODY"
```

Responses: `202 {"status":"started","run":"<id>"}`; `200 {"status":"duplicate"}` for a repeated delivery; `202 {"status":"paused"}` for a paused automation (2xx so senders don't retry); `400` not JSON; `401 {"error":"unauthorized"}` for any failed authentication, identical whether the automation doesn't exist, isn't a webhook, or the credential is wrong (and which part); `413` too large; `500` is retried by senders.

**Idempotency.** A delivery with the same `Idempotency-Key` header is one run. Otherwise an Alertmanager payload (it has a `groupKey`) is keyed by a hash of its body: Alertmanager retries failed deliveries and re-notifies unchanged groups with the identical body, so they start no second run, while a changed alert set, a `resolved` notification or a new alert episode (new `startsAt`) does. Other payloads without a key run on every delivery.

## Prompt templates

Go `text/template`, filled from the JSON payload (the top-level object is `.`; a non-object payload is `.payload`). A missing key is empty text. Reading a field of a missing *object* (`{{ .a.b }}` with no `a`) is an error that fails the run with a message; guard optional objects with `{{ with .a }}...{{ end }}`. Printing a map or list prints it as JSON. Functions: `json` (indented), `upper`, `lower`, `trim`, `join sep list`, `truncate n s`, `default fallback value`, plus the standard `index`, `len`, `printf`, `eq`, `range`, `with`. The result is cut at 60 KiB.

Alertmanager example:

```
Alert {{ .commonLabels.alertname }} is {{ .status }} (severity {{ .commonLabels.severity }}).
{{ range .alerts }}- {{ .labels.instance }}: {{ .annotations.summary }}
{{ end }}
Investigate and report the likely cause.
```

Useful fields: `{{ .alerts }}` (all alerts as JSON), `{{ .commonLabels.alertname }}`, `{{ .commonAnnotations.summary }}`, `{{ .status }}`, `{{ .groupKey }}`, `{{ .externalURL }}`. Schedules fill it with `{{ .automation }}`, `{{ .scheduledAt }}` (RFC 3339 in the schedule's zone), `{{ .scheduledDate }}`, `{{ .scheduledTime }}` and `{{ .timeZone }}`. "Test with sample payload" renders the same way from the sample you give.

With **continuity** on, the next run's prompt starts with a summary of the previous finished run (its state and the last 1,500 characters of its final agent message), then `---`, then the rendered prompt. The context stays fresh: each run is a new chat with its own A2A `contextId`. Test runs are not "the previous run".

## Policy

Kagent decides which tool calls need approval (`requireApproval` on the agent's tools); the policy decides what happens when a run hits one.

- **Read-only:** every approval the run asks for is rejected immediately ("This automation is read-only…"), the agent continues without the action, and the owner is not notified for it. A question to the user (`ask_user`) can't be refused, so the task is cancelled.
- **Approval required:** approvals go to the owner (Inbox plus the approval-needed notification) and the run waits (state *waiting*). Only the owner can approve; admins can cancel but never approve.
- **Auto-approve:** every tool approval the run asks for is approved immediately, the agent carries on with the action, and the owner gets no approval-needed notification (the run-finished and failure notifications are unchanged). The approval card in the run's chat reads "Approved automatically by the automation policy", and the audit entry (`approval.approve`) carries `"via": "automation:<id> auto-approve"` next to the owner as actor. An `ask_user` question can't be answered meaningfully by a policy, so, as with read-only, the task is cancelled (the run ends *canceled*, visibly, rather than guessing an answer or hanging). The agent acts with the owner's identity and connected apps and nothing asks first: use it only for automations whose agent you trust with every tool it has. The UI warns about this. Any owner may choose it for their own automations (they could approve each request by hand anyway; an admin-only gate would add friction without limiting what the agent can do). Migration `00008` widens the policy CHECK constraint; rolling back turns auto-approve automations into read-only ones.

## Notifications

A failed run always notifies its owner (agent failures, or a run that couldn't start: no session, deleted target, broken template). A finished run notifies unless "only approvals and failures" is set. Approvals notify as in checkpoint 3.

## Alertmanager receiver

Create a webhook automation (policy as you like), copy its URL, and keep the secret in a Secret mounted into Alertmanager as a file:

```yaml
receivers:
  - name: harness-investigate
    webhook_configs:
      - url: https://harness.home.mirceanton.com/api/automations/<automation-id>/webhook
        send_resolved: false
        http_config:
          authorization:
            type: Bearer
            credentials_file: /etc/alertmanager/secrets/harness-webhook/secret

route:
  receiver: default
  routes:
    - receiver: harness-investigate
      matchers:
        - severity = "critical"
        - team = "platform"
      continue: true
```

With the Prometheus Operator, put the same under `AlertmanagerConfig`: `httpConfig.authorization.credentials` is a `SecretKeySelector` (`{name: harness-webhook, key: secret}`). Alertmanager can't sign payloads, which is why bearer is accepted; the secret is a credential, so use https. Leave `send_resolved: false` unless the prompt handles `status: resolved`.

## Checks

- Cron: create `* * * * *` (or a near-future time), watch one run per minute with two workers running; pause it and see it stop.
- Alert: fire a test alert with `amtool alert add alertname=HarnessTest severity=critical team=platform`; a run appears in the Inbox and its approvals reach the owner. A request with a wrong bearer or signature gets `401`.
- Test with sample payload from the automation's page starts a run marked "Test run".
