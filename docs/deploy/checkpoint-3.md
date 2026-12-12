# Checkpoint 3: notifications

Notifications go to Pushover, ntfy, or both; configure whichever the deployment uses (the channels are independent and each is enabled by its own variables). For ntfy, create a private topic on the ntfy server and subscribe to it from the owner's device. Configure that topic in the user's notification settings, or set the deployment-wide default below. Topic names are not secrets; configure ntfy access control so only intended users can publish and subscribe. Approval actions open the app; the owner must sign in and make the decision there.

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

Key resolution per user: a user's own Pushover user key (the `pushover` entry in their notification settings, `destination`) wins. Otherwise the default key is used only for admins (the admin role seen at their last login) or when `HARNESS_PUSHOVER_DEFAULT_FOR_ALL=true`. A non-admin without their own key gets no Pushover, so other users' events never reach the owner's device. In multi-user setups each user should set their own key (the settings UI comes with T34). Approvals and failed runs are sent with Pushover high priority (1); everything else is normal priority. Emergency priority is never used. Messages link to the chat or approval in the app, and no secrets appear in URLs. Pushover 4xx responses are not retried; 5xx, 429 and network errors are retried by the worker. A retry only re-sends the channels that failed; channels already delivered are recorded on the job and skipped.

Each variable also accepts a `_FILE` variant. Configure the same settings on API and worker workloads. Notifications are queued in PostgreSQL and delivered by the worker. When no event matrix is configured, approvals and failed runs notify via every configured channel that has a destination for the user (ntfy topic, Pushover key); other events require explicit routes. Quiet hours defer non-urgent notifications until the end of the quiet period.
