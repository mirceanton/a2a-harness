# Checkpoint 3: notifications

Create a private ntfy topic on the ntfy server and subscribe to it from the owner's device. Configure that topic in the user's notification settings, or set the deployment-wide default below. Topic names are not secrets; configure ntfy access control so only intended users can publish and subscribe. Approval actions open the app; the owner must sign in and make the decision there.

| Environment variable | Purpose |
| --- | --- |
| `HARNESS_NTFY_URL` | ntfy server base URL (for example `https://ntfy.example.com`) |
| `HARNESS_NTFY_TOPIC` | Default topic when the user has not selected one |
| `HARNESS_NTFY_TOKEN` | Optional bearer token |
| `HARNESS_NTFY_USERNAME` / `HARNESS_NTFY_PASSWORD` | Optional basic authentication (used when no token is set) |
| `HARNESS_PUBLIC_URL` | Public app origin for notification links; defaults to the origin of `HARNESS_OIDC_REDIRECT_URL` |

Each variable also accepts a `_FILE` variant. Configure the same settings on API and worker workloads. Notifications are queued in PostgreSQL and delivered by the worker. When no event matrix is configured, approvals and failed runs notify via ntfy if a topic exists; other events require explicit routes. Quiet hours defer non-urgent notifications until the end of the quiet period.
