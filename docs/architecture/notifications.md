# Notifications

The API and A2A/automation observers enqueue River jobs; the worker reads the recipient's current settings and delivers. An empty routing matrix sends approval and failure events to available, enabled channels. Once saved, the matrix controls each event explicitly. Quiet hours defer non-urgent jobs in the user's time zone; approval and failure events bypass them.

| Event                                      | Producer                                                                  |
| ------------------------------------------ | ------------------------------------------------------------------------- |
| Approval needed                            | Approval observer; suppressed for read-only/auto-approve automations.     |
| Run failed                                 | A2A/automation failure path.                                              |
| Run finished                               | Successful automation run, unless configured for approvals/failures only. |
| Agent/team PR merged, weekly usage summary | Present in the routing schema/UI; no producer wired at v0.8.1.            |

| Channel  | Delivery                                                                                                                                                  |
| -------- | --------------------------------------------------------------------------------------------------------------------------------------------------------- |
| ntfy     | Worker publishes to the configured/user topic; approval notifications can link back to the app.                                                           |
| Pushover | Per-user app token plus user key; there is an optional operator fallback for existing installations. Both values are write-only in the settings API.      |
| SMTP     | Shared authenticated sender; user opts in and can override the delivery address (otherwise the sign-in address). Transport uses STARTTLS or implicit TLS. |
| Web Push | Opt-in per user and registered browser/device, using the deployment's VAPID key pair. Action support depends on the platform.                             |

Sources: [`notify/service.go`](../../backend/internal/notify/service.go), [`notify/routing.go`](../../backend/internal/notify/routing.go), [`settings/settings.go`](../../backend/internal/settings/settings.go), [`automations/observer.go`](../../backend/internal/automations/observer.go), [operator guide §12](../operations.md#12-notifications).

## Web Push and decision authorization

In the reference deployment a Kubernetes Job generates VAPID once and writes a Secret if absent; ESO PushSecret backs it up in 1Password. Restore the original pair before re-running the Job on a new cluster to keep existing subscriptions. The API exposes the public key for browser signup; device rows are tied to the key in use. See `home-ops: apps/ai/harness/app/vapid.yaml` and [`notify/webpush.go`](../../backend/internal/notify/webpush.go).

The payload is minimal: generic title, safe in-app path and, only for a pending unexpired tool approval owned by the recipient, the approval ID. The worker's `push` handler displays the notification; on `notificationclick` it opens or focuses the app and can POST `InboxService/Approve` or `Reject`. Those actions use the current same-origin session cookie and pass through the usual CSRF, ownership and state checks; the push ID alone gives no authority. If the session is gone, the app can be opened to sign in and act there. See [`pwa-worker.ts`](../../frontend/src/pwa-worker.ts), [`approvals/rpc.go`](../../backend/internal/approvals/rpc.go).

## Delivery failures

Failures on one channel do not stop the others. The job tracks successful deliveries across retries, retries transient failures and stops retrying when the only remaining failures are permanent. Web Push removes subscriptions on `404`/`410` and logs the pruning; other failures use structured status/reason with endpoint, credentials and other sensitive values redacted. SMTP logs the stage/code rather than the address-bearing server reply. Tests bypass event routing and quiet hours and surface a safe error to the user. See [`notify/failure.go`](../../backend/internal/notify/failure.go), [`notify/service.go`](../../backend/internal/notify/service.go), [`notify/smtp.go`](../../backend/internal/notify/smtp.go).

**Reference SMTP:** Migadu authentication is the `agents.bot` mailbox. `agents@` must be a send-as identity on that mailbox, rather than only a receiving alias; the alias-only setup caused `550 5.7.1` at `MAIL FROM`. Terraform declares the identity and publishes mailbox credentials to 1Password. The checked-in Harness Helm release still uses the mailbox address as `From`. See `cloud-terraform: infrastructure/migadu/terragrunt.hcl`, `modules/migadu/{main,onepassword}.tofu`; `home-ops: apps/ai/harness/app/{helm-release,smtp.external-secret}.yaml`.
