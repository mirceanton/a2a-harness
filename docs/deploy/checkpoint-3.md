# Checkpoint 3: notifications

Harness supports ntfy, Pushover, SMTP email and browser Web Push. Configure the channels the deployment uses, then enable and route events in **Profile → Settings → Notifications**. For ntfy, create a private topic and subscribe to it from the device. Configure that topic in the user's settings, or set the deployment-wide default below. Topic names are not secrets; configure ntfy access control so only intended users can publish and subscribe.

| Environment variable | Purpose |
| --- | --- |
| `HARNESS_NTFY_URL` | ntfy server base URL (for example `https://ntfy.example.com`) |
| `HARNESS_NTFY_TOPIC` | Default topic when the user has not selected one |
| `HARNESS_NTFY_TOKEN` | Optional bearer token |
| `HARNESS_NTFY_USERNAME` / `HARNESS_NTFY_PASSWORD` | Optional basic authentication (used when no token is set) |
| `HARNESS_PUBLIC_URL` | Public app origin for notification links; defaults to the origin of `HARNESS_OIDC_REDIRECT_URL` |

## Pushover

| Environment variable | Purpose |
| --- | --- |
| `HARNESS_PUSHOVER_TOKEN` | Pushover application (API) token; setting it enables the channel |
| `HARNESS_PUSHOVER_USER_KEY` | Default recipient: the owner's Pushover user key |
| `HARNESS_PUSHOVER_DEFAULT_FOR_ALL` | `true` lets users without their own key fall back to the default key (default `false`) |

Home-ops source: the 1Password item `AlertManager - Pushover` (store `onepassword`), field `token` -> `HARNESS_PUSHOVER_TOKEN` and field `user_key` -> `HARNESS_PUSHOVER_USER_KEY`. It is the same item Hermano reads in `apps/monitoring-system/hermano/app/external-secret.yaml`. Mount both as files and use the `_FILE` variants.

Each user can set their own Pushover key in Settings. It is write-only: Settings reports whether a key was saved and lets the user replace or remove it. The default key applies only to admins (as of their last login), or to users without a key when `HARNESS_PUSHOVER_DEFAULT_FOR_ALL=true`. Approvals and failed runs use Pushover high priority (1); other events use normal priority. Messages link back to the app. The worker retries 429, 5xx and network errors.

## SMTP email

| Environment variable | Purpose |
| --- | --- |
| `HARNESS_SMTP_HOST` | SMTP server hostname (required) |
| `HARNESS_SMTP_FROM` | Envelope sender and From mailbox address (required) |
| `HARNESS_SMTP_TLS_MODE` | `starttls` (default, required upgrade), `implicit` (TLS from connect), or `none` (trusted relay without authentication) |
| `HARNESS_SMTP_PORT` | Defaults to `587`, `465` or `25` for the TLS modes above, respectively |
| `HARNESS_SMTP_USERNAME` / `HARNESS_SMTP_PASSWORD` | Optional SMTP PLAIN authentication over TLS; supply both |

Email uses the user's sign-in email unless overridden in Settings. Both TLS modes validate the server certificate. Mount the SMTP password as a secret and set `HARNESS_SMTP_PASSWORD_FILE`.

## Web Push

| Environment variable | Purpose |
| --- | --- |
| `HARNESS_VAPID_PUBLIC_KEY` | URL-safe base64 public key exposed via `ProfileService.GetNotificationCapabilities` |
| `HARNESS_VAPID_PRIVATE_KEY` | Matching URL-safe base64 private key; use `HARNESS_VAPID_PRIVATE_KEY_FILE` |
| `HARNESS_VAPID_SUBJECT` | Operator contact URI, for example `mailto:ops@example.com` or `https://example.com/push-contact` |

Generate one key pair per deployment and keep it across restarts. For example, on an operator workstation with Node.js and `jq`:

```sh
umask 077
npx --yes web-push@3.6.7 generate-vapid-keys --json > vapid.json
jq -r '.publicKey' vapid.json > vapid-public.key
jq -r '.privateKey' vapid.json > vapid-private.key
```

Import the private key into your secret store and remove the temporary files. Configure all three VAPID values on the API and worker. If the key pair changes, users must subscribe again with the new public key. Serve Harness over HTTPS and allow outbound HTTPS to the browser's push service (FCM, Mozilla, Apple or Windows).

Enable Web Push for the account and choose **Subscribe this device** in each browser that should receive it. On iPhone and iPad, first install Harness to the Home Screen, then open it there. **Unsubscribe this device** removes the server registration and the local browser subscription. Signing out ends the ability to act on a notification, but does not unsubscribe the device. The worker prunes registrations on 404/410 and skips devices already delivered on the current job's retry.

Push payloads are encrypted and contain a generic event title, an app-relative destination and, only for pending tool approvals, an approval ID. They contain no chat text, tool details or credentials. On supported browsers, Approve and Reject use the existing same-origin session cookie and Inbox RPCs, including CSRF, ownership and pending-state checks. A click also focuses or opens the chat, where the owner can sign in or finish the decision if needed.

Each variable in this guide also accepts a `_FILE` variant. Configure the same settings on API and worker workloads. PostgreSQL queues notifications for worker delivery. With no saved event matrix, approvals and failed runs go to available destinations; enable email and Web Push explicitly. Other events require a route in the matrix. Quiet hours defer non-urgent notifications until the end of the quiet period.
