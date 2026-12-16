# Operator guide

How to deploy and run the harness in your own environment, from nothing to a working chat. It is written for someone who has never seen this repository: follow it top to bottom.

Everything here is derived from the code on `main` (config packages, `config.String` / `os.Getenv` readers, Dockerfiles, SQL) and from a working deployment, which is shown as **one example** where it helps. The guide states the generic requirement first; the example's tooling (Flux, 1Password, ExternalSecrets, the hostzero Keycloak operator) is just one way to meet it. Hostnames below are placeholders: `harness.example.com` (the app), `auth.example.com` (Keycloak), `a2a-gw.example.com`, `llm-gw.example.com`, `mcp-gw.example.com` (the three AgentGateway endpoints).

**Versions this was written and tested against**

| Component | Version | Notes |
| --- | --- | --- |
| Kagent | 1.0.2 (A2A v1.0) | 1.0.1 works for chat; the team credential constraint in [section 7.5](#75-teams-and-the-one-credential-per-origin-constraint) is a 1.0.2 behaviour. |
| AgentGateway | v1.8.1 (`agentgateway.dev/v1alpha1`) | Kubernetes Gateway API data plane. |
| Keycloak | 26.x | Standard Token Exchange V2 and the `basic` scope (the `sub` claim comes from it in 26). |
| Envoy `ratelimit` | any recent build | Speaks Envoy's v3 rate-limit gRPC protocol. |
| Dragonfly (or Redis/Valkey) | any | Counter store of the limiter. |
| ClickHouse | tested on 26.11 | Needs refreshable materialized views and `SQL SECURITY DEFINER` views, so use a recent release. |
| Postgres | tested on 18 (CI and the example) | CloudNativePG in the example. Older majors are untested. |
| bjw-s `app-template` | 5.4.0 | Chart of the example values file. |

**Sections**

1. [What you are deploying](#1-what-you-are-deploying) and the [deployment order](#12-deployment-order)
2. [Images](#2-images)
3. [Configuration reference](#3-configuration-reference): every environment variable and mounted file
4. [Example `app-template` values](#4-example-app-template-values)
5. [Keycloak](#5-keycloak)
6. [AgentGateway](#6-agentgateway): JWT, A2A, models, MCP, token budgets, tracing, speech
7. [Kagent agents and teams](#7-kagent-agents-and-teams)
8. [The generic chat agent](#8-the-generic-chat-agent)
9. [MCP servers and credential modes](#9-mcp-servers-and-credential-modes)
10. [Usage: ClickHouse](#10-usage-clickhouse)
11. [Branding](#11-branding)
12. [Notifications](#12-notifications)
13. [Voice](#13-voice)
14. [Backups and retention](#14-backups-and-retention)
15. [Operations](#15-operations): first-run checks, upgrades, key rotation, troubleshooting

---

## 1. What you are deploying

### 1.1 Parts

| Part | Image | Runs as | Needs |
| --- | --- | --- | --- |
| **frontend** | `frontend` | nginx, port 8080 | nothing; static SPA |
| **api** | `backend`, argument `api` | Go, port 8080 (+ credential hook on 8082) | Postgres, Keycloak, AgentGateway, Kubernetes read access, optional S3 / ClickHouse / GitHub App |
| **worker** | `backend`, argument `worker` | Go, port 8081 (health only) | Postgres, Keycloak (to refresh user tokens), AgentGateway, Kubernetes read access |
| **generic-agent** | `generic-agent` | A Kagent BYO `Harness`, not a Deployment you write | Keycloak client, AgentGateway (`llm`, `mcp`) |

The app never calls a model or tool directly: the api and worker speak A2A to AgentGateway, which authorizes each call, adds user credentials, applies budgets and records usage on the way to Kagent agents, models and MCP servers. The architecture is in [design.md](design.md).

One origin serves everything: `/api/*` goes to the api, everything else to the frontend. No CORS; the session cookie is `__Host-` prefixed (Secure, no `Domain`, `Path=/`), so the app **must** be served over https on exactly the host in `HARNESS_OIDC_REDIRECT_URL`.

### 1.2 Deployment order

Follow these in order; each step names the section that does it. The numbering is also the checklist for a fresh environment.

1. **Cluster prerequisites** (you probably have them): Kubernetes with a Gateway API ingress and TLS; Keycloak reachable over https; Postgres (or the CloudNativePG operator); a way to create Secrets.
2. **Keycloak** ([section 5](#5-keycloak)): realm, the `harness` login client, the `agentgateway` client and `agentgateway-audience` scope, roles and groups, the `basic` scope on every client. Create a test user and assign them to a group that can use the first model and the generic agent.
3. **AgentGateway** ([section 6](#6-agentgateway)): Gateway with `llm`, `mcp` and `a2a` listeners, the JWT policy, the A2A route to Kagent and at least one model.
4. **Kagent** ([section 7](#7-kagent-agents-and-teams)): controller and Substrate runtime, plus the NetworkPolicy that lets the gateway reach the controller.
5. **Database** (CloudNativePG `Cluster`, or any Postgres): get a DSN.
6. **Secrets** ([section 4.2](#42-secrets-to-create-first)): session key, credentials key, hook secret, OIDC client secret, optional S3 / GitHub App / notification credentials.
7. **The harness** ([section 4](#4-example-app-template-values)): api, worker, frontend, route, RBAC, branding ConfigMap.
8. **Generic chat agent** ([section 8](#8-the-generic-chat-agent)) for a first model chat. Add a catalog agent ([section 7](#7-kagent-agents-and-teams)) to try agent chat and approvals.
9. **Optional**: connected apps and user-mode MCP servers ([section 9](#9-mcp-servers-and-credential-modes)), ClickHouse usage and budgets ([sections 6.6, 6.7](#66-per-user-token-budgets), [10](#10-usage-clickhouse)), notifications ([section 12](#12-notifications)).
10. **Verify** ([section 15.1](#151-first-run-checks)).

The apps listed in step 9 are independent: a deployment without ClickHouse, S3, the GitHub App or connected apps still works, with those features switched off (each section says what "off" looks like).

---

## 2. Images

Built by [`.github/workflows/images.yml`](../.github/workflows/images.yml) for `linux/amd64` and `linux/arm64`. Pull requests build but do not push.

| Image | Repository | Base | User | Port | Entry point |
| --- | --- | --- | --- | --- | --- |
| frontend | `ghcr.io/mirceanton/a2a-harness/frontend` | `nginxinc/nginx-unprivileged:1.27-alpine` | `nginx`, UID 101 | 8080 | `nginx -g 'daemon off;'` |
| backend (api and worker) | `ghcr.io/mirceanton/a2a-harness/backend` | `distroless/static-debian12:nonroot` | UID 65532 | 8080 (api), 8081 (worker), 8082 (credential hook) | `/harness <api\|worker\|migrate>` |
| generic-agent | `ghcr.io/mirceanton/a2a-harness/generic-agent` | `python:3.13-slim-bookworm` | UID 65532 | 8080 | `harness-generic-agent serve --host 0.0.0.0 --port 8080` (set by the Kagent `Harness`) |

**Tags**: `sha-<commit>`, the branch name (`main`), and on `v*` tags `X.Y.Z`, `X.Y` and `X`. Use a version or `sha-` tag in production, pinned by digest (`tag: 0.7.0@sha256:…`). **api and worker must run the same tag** (they share the database schema). A Kagent `Harness` requires the generic agent's image to be pinned by digest.

**Backend subcommands**: `harness api`, `harness worker`, and `harness migrate [--config FILE] up|down|status` (goose, a one-off if you want to migrate separately). Every mode accepts `--config FILE` as an alternative to `HARNESS_CONFIG`; place the flag immediately after the subcommand.

**Filesystem**: the example sets `readOnlyRootFilesystem: true` for both Go modes and nginx. The api needs a writable `/tmp` (an `emptyDir`) for multipart uploads over 1 MiB. nginx needs writable `/var/cache/nginx` and `/tmp` (`emptyDir`s). Kagent materializes the generic agent's runtime config in `/config` and stores its session database in `/data`; both must be writable by UID 65532.

**Probes**

| Workload | Liveness / startup | Readiness |
| --- | --- | --- |
| frontend | `GET /healthz` :8080 (liveness) | same |
| api | `GET /healthz` :8080 | `GET /readyz` :8080 (database ping and registered checks) |
| worker | `GET /healthz` :8081 | `GET /readyz` :8081 (River client started) |
| generic-agent | Managed by Kagent / Substrate | `GET /readyz` :8081 (BYO runtime) |

The api's startup probe should allow about 150 s: it discovers OIDC and runs goose migrations before listening.

**Migrations**: the api applies Postgres migrations at start (`HARNESS_AUTO_MIGRATE` defaults to on for the api, off for the worker, so the worker never races the api). River creates its own tables from the worker and api. Keep the defaults. With several api replicas, goose takes a lock, so a rollout is safe.

---

## 3. Configuration reference

Everything is environment variables, except the optional YAML file selected by `HARNESS_CONFIG` and the mounted files listed in [3.12](#312-mounted-files). The frontend reads **no harness environment variables**: it is the same image everywhere and takes its name, icon and styles from `/api/config` at runtime.

**`_FILE` variants.** Settings read through the shared loader accept `<NAME>_FILE`, a path to a file whose contents are the value (trailing CR/LF removed; the `_FILE` value wins over the direct one). That covers every `HARNESS_*` variable below except `HARNESS_CONFIG`, `HARNESS_AUTO_MIGRATE` and `HARNESS_BRANDING_DIR`. The standard `OTEL_*` and the Python agent's `GENERIC_AGENT_*` variables do not support `_FILE`. Use `_FILE` for backend secrets you mount as Secret volumes.

In the tables, **where** is `api`, `worker` or both; **req.** is "yes" when startup fails without it.

### 3.1 Core

| Variable | Where | Req. | Default | Purpose |
| --- | --- | --- | --- | --- |
| `HARNESS_DATABASE_URL` | both | yes | | Postgres DSN (`postgres://user:pass@host:5432/db?sslmode=…`). With CNPG, the `uri` key of the `<cluster>-app` Secret. |
| `HARNESS_ENVIRONMENT` | both | no | `production` | `production` or `development`. Production **requires** `HARNESS_GATEWAY_A2A_URL` for both modes and a Kubernetes client for the api. The worker starts without a client, but cannot resolve automation targets. Development degrades with warnings and logs as text. |
| `HARNESS_API_ADDRESS` | api | no | `:8080` | Listen address. |
| `HARNESS_WORKER_ADDRESS` | worker | no | `:8081` | Listen address (health and readiness only). |
| `HARNESS_AUTO_MIGRATE` | both | no | api on, worker off | Run goose at start. |
| `HARNESS_CONFIG` | both, `migrate` | no | unset | Path to a YAML file; see [3.11](#311-the-yaml-config-file). `--config FILE` takes precedence; environment settings override the YAML values. |

### 3.2 Auth and sessions

| Variable | Where | Req. | Default | Purpose |
| --- | --- | --- | --- | --- |
| `HARNESS_OIDC_ISSUER` | api; worker optional | api: yes | | Realm URL, `https://auth.example.com/realms/<realm>`. Discovery runs at start. On the worker, setting it turns on the refresh-capable user tokens that background work (automations, approval resume) needs, and then **all four** OIDC settings are required there. Without it, jobs that need a user token cannot run successfully. |
| `HARNESS_OIDC_CLIENT_ID` | api, worker | api: yes; worker: with issuer | | `harness`. |
| `HARNESS_OIDC_CLIENT_SECRET` | api, worker | api: yes; worker: with issuer | | The confidential client's secret. |
| `HARNESS_OIDC_REDIRECT_URL` | both | api: yes; worker: with issuer | | `https://harness.example.com/api/auth/callback`. Must equal a redirect URI of the Keycloak client. Its scheme and host also set the accepted CSRF `Origin`, the post-logout origin and the default of `HARNESS_PUBLIC_URL`. |
| `HARNESS_SESSION_KEY` | both | yes | | Base64 (standard, strict) of **exactly 32 bytes**: `openssl rand -base64 32`. Encrypts the transient login cookie, stored user tokens and webhook secrets with AES-256-GCM, and signs agent-change previews. The authenticated session cookie holds a random ID. api and worker must have the same key. |
| `HARNESS_SESSION_KEYS_OLD` | both | no | | Space-separated `id:base64` decrypt-only keys. See [15.4](#154-key-rotation). |
| `HARNESS_OIDC_SCOPES` | api, worker | no | `openid profile email` | Space-separated scopes **added** to the base three. |
| `HARNESS_SESSION_IDLE_TIMEOUT` | api, worker | no | `168h` | Session idle expiry (Go duration). |
| `HARNESS_SESSION_MAX_AGE` | api, worker | no | `720h` | Absolute session expiry. |
| `HARNESS_TOKEN_MIN_REMAINING` | api, worker | no | `10m` | A user access token with less validity left is refreshed before it is used for a call. Keep it above `HARNESS_A2A_MAX_RUN_DURATION`. |
| `HARNESS_ADMIN_ROLE` | api; read with OIDC on worker | no | `harness-admin` | Realm role (or client role on the login client) whose holders are administrators. The API reads roles from the session's access token and persists admin status at login. |
| `HARNESS_GATEWAY_CLIENT` | api | no | `agentgateway` | The Keycloak client whose roles the gateway policies read from `jwt.resource_access`. The Access tab evaluates model, MCP and agent policies against the signed-in user's realm roles and this client's roles (for example `model.<alias>`), as the gateway does. |
| `HARNESS_OIDC_REALM` | api | no | unset | Display-only realm label in `/api/config`. |
| `HARNESS_PUBLIC_URL` | api, worker | no | origin of `HARNESS_OIDC_REDIRECT_URL` | Public origin used in webhook URLs, notification links, the OAuth redirect of connected apps and the credential hook's `connect_url`. Must start with `http`. |

Keycloak's own SSO session lifetime limits these: the harness refreshes tokens with the refresh token Keycloak issued, so set the realm's **SSO Session Idle** and **SSO Session Max** at least as long as `HARNESS_SESSION_IDLE_TIMEOUT` and `HARNESS_SESSION_MAX_AGE`, or users are signed out earlier than configured and automations of an owner whose Keycloak session ended fail.

### 3.3 A2A and runs

| Variable | Where | Req. | Default | Purpose |
| --- | --- | --- | --- | --- |
| `HARNESS_GATEWAY_A2A_URL` | both | production: yes | | AgentGateway's A2A origin, `https://a2a-gw.example.com`. All agent traffic goes through it, never the in-cluster URL on an agent card. |
| `HARNESS_A2A_PUSH_BASE_URL` | both | no | unset (push off) | Public https origin Kagent calls back on, `<base>/api/a2a/push/{token}`. See [7.6](#76-push-callbacks). Without it runs still finish; wake-ups for approvals and terminal states wait for the reconcile interval. |
| `HARNESS_A2A_MAX_RUN_DURATION` | both | no | `8m` | Longest a turn is followed before it is cancelled with a clear chat error. Model calls carry the user's token, so this is bounded by token validity. |
| `HARNESS_A2A_LEASE` | both | no | `30s` | Sweeper lease on a task (multi-replica safety). |
| `HARNESS_A2A_RECONCILE_INTERVAL` | both | no | `5m` | How often the worker re-reads unfinished tasks. |
| `HARNESS_APPROVAL_TTL` | both | no | `24h` | A pending approval is rejected as expired after this long. Kagent itself waits forever. |

### 3.4 Catalog, icons and cluster access

| Variable | Where | Req. | Default | Purpose |
| --- | --- | --- | --- | --- |
| `HARNESS_AGENT_NAMESPACES` | both | no | `ai-agents` | Comma-separated namespaces scanned for Kagent `Agent`s. |
| `HARNESS_A2A_CARD_TTL` | both | no | `60s` | Agent-card cache (cards are fetched through the gateway as the user). |
| `HARNESS_ICON_CACHE_TTL` | api | no | `1h` | Fetched icon cache. Failures are retried ten times sooner. |
| `HARNESS_KUBECONFIG` | both | no | unset | Kubeconfig path for development; leave unset in a cluster, the pod's service account is used. |

The pod's service account needs read access (`get`, `list`, `watch`). Without it the lists stay empty with a warning, and production api start fails if no client can be built:

| API group | Resources | Used for |
| --- | --- | --- |
| `api.kagent.dev` | `agents`, `remotemcpservers`, `modelconfigs` | Catalog, icons, the MCP catalog of the New agent form, the connected-apps pre-flight check, the model shown per agent |
| `agentgateway.dev` | `agentgatewaypolicies`, `agentgatewaybackends`, `agentgatewaymodels` | The Access tab and MCP credential modes (a backend with `extAuth` is `user` mode, with `secretRef` is `agent` mode) |
| `gateway.networking.k8s.io` | `httproutes` | Same |

Catalog conventions read off the Agent objects: annotation `harness.mirceanton.com/kind: agent|team` (a team is auto-detected from its `subAgent` bindings), `harness.mirceanton.com/hidden-from-catalog: "true"` (annotation or label; hides the generic agent), `harness.mirceanton.com/display-name`, `harness.mirceanton.com/icon-url` (public https URL or `data:image/...`; remote icons must resolve to a public IP, anything else falls back to generated initials) and `harness.mirceanton.com/team-members`.

### 3.5 Model chats (the generic agent)

| Variable | Where | Req. | Default | Purpose |
| --- | --- | --- | --- | --- |
| `HARNESS_GENERIC_AGENT` | both | no | `ai-agents/generic-agent` | `namespace/name` of the generic chat agent. Set the same value on the worker, which checks that automations do not target it. |
| `HARNESS_GENERIC_MODELS` | both (used by api) | no | empty = **model chats off** | Models offered: comma-separated ids, or a JSON array `[{"id":"…","name":"…","description":"…"}]`. |
| `HARNESS_GENERIC_MCP_SERVERS` | both (used by api) | no | empty = no MCP servers | MCP servers offered: same format plus `"credentialMode":"agent"` or `"user"` per entry. |
| `HARNESS_GENERIC_SYSTEM_PROMPT` | both (used by api) | no | the agent's own default | System prompt sent with every turn. |
| `HARNESS_TITLE_MODEL` | api | no | disabled | Small gateway model alias for automatic titles in both agent and model chats, e.g. `gpt-4.1-nano`. |
| `HARNESS_GATEWAY_LLM_URL` | api | for automatic titles | empty | Trusted HTTPS OpenAI-compatible base URL including `/v1`, e.g. `https://llm-gw.example.com/v1`. |

**Automatic titles.** Set both variables to enable. The API sends up to 2,048 characters of the first accepted message's text (no files) to `/chat/completions` with the caller's bearer token. Grant users `model.<alias>` at AgentGateway; the extra request uses their normal gateway permissions and budget. The title model need not appear in the chat picker. The first-message excerpt or attachment name appears immediately. It stays for file-only starts, missing or invalid configuration, unavailable models, denied requests, timeouts (10 seconds), saturation (eight background calls per replica) or restarts. There is no automatic retry. A manual rename takes precedence over any pending title.

**One allowlist, two places.** What you list here is what users see and what the backend accepts. The agent keeps its own copy (`GENERIC_AGENT_ALLOWED_MODELS`, `GENERIC_AGENT_ALLOWED_MCP_SERVERS`, [section 8](#8-the-generic-chat-agent)); every entry here must also be there or the turn fails with `model_not_allowed` / `mcp_server_not_allowed`. Change both in the same commit. A listed model or server still needs the user's Keycloak role (`model.<name>` on the `agentgateway` client, `mcp.<server>` realm role) or the turn fails with `upstream_forbidden`.

### 3.6 Attachments (S3)

Off unless both `HARNESS_S3_ENDPOINT` and `HARNESS_S3_BUCKET` are set; then the composer's Attach button is enabled. Any S3-compatible store works (AWS, MinIO, Garage, Backblaze B2). Configure the same store for the API and worker so either can save inline agent files when following a task.

The harness stores raw A2A file parts under the chat owner (up to 32 files and 32 MiB buffered per task at a time, subject to the per-file upload limit). It does not retrieve agent-supplied URLs. The chat previews UTF-8 text, Markdown, CSV, TSV and JSON as plain text up to 512 KiB, and PNG, JPEG, GIF and WebP images up to 10 MiB. Other files are download-only.

| Variable | Req. | Default | Purpose |
| --- | --- | --- | --- |
| `HARNESS_S3_ENDPOINT` | enables | | HTTP(S) **origin** only, no path (`https://s3.example.com`). |
| `HARNESS_S3_BUCKET` | enables | | Bucket name. |
| `HARNESS_S3_REGION` | yes, once enabled | | Region for SigV4. |
| `HARNESS_S3_ACCESS_KEY` | yes, once enabled | | |
| `HARNESS_S3_SECRET_KEY` | yes, once enabled | | |
| `HARNESS_S3_PATH_STYLE` | no | `true` | Bucket in the path. `false` uses a bucket hostname; use that hostname in the agent's attachment origins and egress policy. |
| `HARNESS_S3_INLINE_LIMIT_BYTES` | no | `1048576` (1 MiB) | Files up to this size go to agents as inline bytes, larger ones as a presigned URL. |
| `HARNESS_S3_UPLOAD_LIMIT_BYTES` | no | `33554432` (32 MiB) | Per-file upload limit (max 5 GB). Keep the generic agent's `GENERIC_AGENT_ATTACHMENT_MAX_BYTES` at least this large. |
| `HARNESS_S3_PRESIGN_TTL` | no | `15m` | Lifetime of presigned URLs (1 s to 168 h). Unrelated to object retention. |

The generic agent downloads presigned URLs itself, from the origin(s) in `GENERIC_AGENT_ATTACHMENT_ORIGINS`, **and its sandbox needs egress to that origin** ([section 8](#8-the-generic-chat-agent)). Agent targets accept files only when their card advertises an input mode other than `text`; Kagent v1alpha3 cards advertise only `text`, so attachments are in practice for model chats.

**Agent renders (inline images).** `POST /api/renders` lets an agent's sandbox upload an image and get back a presigned GET URL it embeds in its reply as `![caption](url)`. The chat renders such images inline only when their origin is allowlisted (`HARNESS_IMAGE_ORIGINS`, below); images from any other origin stay stripped from agent markdown.

- **Auth:** `Authorization: Bearer <Keycloak token>` — the agent's service-account token from the same OIDC realm, verified with the gateway client's audience (`agentgateway`, from the `agentgateway-audience` scope every agent client already has), exactly like the MCP endpoint's caller tokens. The token must carry the realm role **`harness.render-upload`** (`realm_access.roles`); grant it to the agent's service account in GitOps (a `KeycloakRoleMapping` with `serviceAccountRef`). No harness session is involved, and the route is CSRF-exempt because machine callers send no `Origin`.
- **Input:** `multipart/form-data` with one `file` field (the image) and an optional `caption` text field (at most 1 KiB). The caption is accepted but not stored — put the caption in the message text next to the image markdown.
- **Limits:** PNG, JPEG, WebP or GIF only, decided by sniffing the bytes; a declared `Content-Type` that disagrees with the sniffed type is rejected (SVG is never accepted). 10 MiB per file. 20 uploads per minute per identity (burst 5), then HTTP 429.
- **Storage:** the same S3 store as attachments, under `renders/<uuid>` keys with no chat ownership row. Object retention is the bucket lifecycle's job, as for attachments. Without the S3 store configured the endpoint answers 503.
- **Response (201):** `{"url": "<presigned GET URL>", "content_type": "image/png", "bytes": 12345, "expires_at": "2026-01-01T12:00:00Z"}`. The URL expires after `HARNESS_S3_PRESIGN_TTL`, so the agent should embed it in the same turn. Errors are plain text: 401 (missing/invalid token), 403 (missing role), 413 (too large), 415 (not an accepted image), 429 (rate limit), 503 (storage unavailable).

| Variable | Req. | Default | Purpose |
| --- | --- | --- | --- |
| `HARNESS_IMAGE_ORIGINS` | no | `https://s3.eu-central-003.backblazeb2.com` plus the origin of `HARNESS_S3_ENDPOINT` when set | Comma-separated HTTP(S) **origins** (no path) whose images the chat renders inline. Surfaced to the frontend as `imageOrigins` in `/api/config`. Setting it replaces the default, so include your attachments storage origin or presigned renders will not display. A malformed entry is a startup error. |

The sandbox needs egress to the harness API origin to POST renders (the bearer is the agent's own token; no credential injection on that request), and the reader's browser needs egress to the storage origin to fetch the presigned URL.

### 3.7 Agents and teams from the app (GitHub App)

Off unless `HARNESS_GITOPS_REPO` is set; then the New agent / New team forms open pull requests. Setting it makes the App id and key required. Details in [7.7](#77-agents-and-teams-from-git). **Read its caveat first:** the rendered bundles use values compiled into the backend (realm name, gateway hosts, worker image), which are not settings yet.

| Variable | Where | Req. | Default | Purpose |
| --- | --- | --- | --- | --- |
| `HARNESS_GITOPS_REPO` | both | no | unset = off | `owner/name` of the gitops repository. |
| `HARNESS_GITOPS_BRANCH` | both | no | `main` | Base branch for PRs. |
| `HARNESS_GITHUB_APP_ID` | both | when repo set | | The GitHub App's id. |
| `HARNESS_GITHUB_APP_INSTALLATION_ID` | both | no | discovered from the repo | The App's installation id. |
| `HARNESS_GITHUB_APP_PRIVATE_KEY` | both | when repo set | | PEM (PKCS#1 or PKCS#8). Use `_FILE` with a mounted Secret. |
| `HARNESS_GITHUB_API_URL` | both | no | `https://api.github.com` | GitHub Enterprise endpoint. |

### 3.8 Credential store and connected apps

| Variable | Where | Req. | Default | Purpose |
| --- | --- | --- | --- | --- |
| `HARNESS_CREDENTIALS_KEY` | both | no (store off without it) | | Base64 of 32 bytes, the key-encryption key of the credential store. **A different key from `HARNESS_SESSION_KEY`** and one you never regenerate. The worker needs it too (re-wrap job, upstream-401 checks). |
| `HARNESS_CREDENTIALS_KEY_OLD` | both | no | | Space-separated older keys, decrypt-only during a rotation. |
| `HARNESS_CONNECTED_APPS` / `HARNESS_CONNECTED_APPS_FILE` | both | for any app to show | empty list | The apps catalog YAML ([9.4](#94-the-connected-apps-catalog)), inline or from a mounted file. Unknown keys are startup errors. |
| `HARNESS_CONNECTED_APP_<ID>_CLIENT_ID`, `…_CLIENT_SECRET` | both | per OAuth app | | `<ID>` is the catalog id upper-cased with `-` as `_`. An OAuth app without a client still lists, and Connect says "not configured". |
| `HARNESS_EXTAUTH_SECRET` | api | for user-mode MCP with the credential hook | | Shared secret the gateway sends in `x-secret`. Generate it with `openssl rand -hex 32`. The hook starts only when both the store key and this secret are set; without the hook these servers fail closed. |
| `HARNESS_EXTAUTH_ADDRESS` | api | no | `:8082` | The hook's own listener. It is separate from the public `:8080` so the public route can never reach it. The process exits if the port is taken. |
| `HARNESS_EXTAUTH_CACHE_TTL` | api | no | `30s` | How long the gateway may cache a grant. Larger values are capped at `30s`. |

Without `HARNESS_CREDENTIALS_KEY` the app still starts; every connected-apps call answers "the credential store is not configured".

### 3.9 Usage (ClickHouse)

Off unless `HARNESS_CLICKHOUSE_URL` is set (the Profile's Usage tab then says so). The api only. Setup in [section 10](#10-usage-clickhouse).

| Variable | Req. | Purpose |
| --- | --- | --- |
| `HARNESS_CLICKHOUSE_URL` | enables | HTTP(S) endpoint (port 8123), no credentials in the URL. |
| `HARNESS_CLICKHOUSE_USER` | yes, once enabled | The usage user (`harness_usage`). |
| `HARNESS_CLICKHOUSE_PASSWORD` | yes, once enabled | Its password. |

### 3.10 Notifications

Details in [section 12](#12-notifications). Set them on **both** api and worker: the api reports which channels exist, stores subscriptions and sends test notifications; the worker handles queued delivery. A channel without its enabling settings is shown as unavailable. Every variable in this table supports `_FILE`.

| Variable | Default | Purpose |
| --- | --- | --- |
| `HARNESS_NTFY_URL` | unset = ntfy off | ntfy base URL. |
| `HARNESS_NTFY_TOPIC` | | Default topic when a user has not chosen one. |
| `HARNESS_NTFY_TOKEN` | | Bearer token for the ntfy server. |
| `HARNESS_NTFY_USERNAME`, `HARNESS_NTFY_PASSWORD` | | Basic auth, used when no token is set. |
| `HARNESS_PUSHOVER_TOKEN` | unset | **Optional** fallback application token. Pushover is always available and per-user: each user enters their own application token and user key in Settings. This token is used only for users who saved a user key but no token of their own, and to deliver to the default key below. Leave it unset to keep the operator's Pushover account out of it entirely. |
| `HARNESS_PUSHOVER_USER_KEY` | | Default recipient (the owner's key); only used when `HARNESS_PUSHOVER_TOKEN` is set. |
| `HARNESS_PUSHOVER_DEFAULT_FOR_ALL` | `false` | With the fallback token set, `true` lets users without their own credentials fall back to the default key. Otherwise only admins do. |
| `HARNESS_SMTP_HOST` | unset = email off | SMTP server hostname. Email needs both host and from. |
| `HARNESS_SMTP_FROM` | unset = email off | Envelope sender and From mailbox (a plain address, validated at start). |
| `HARNESS_SMTP_TLS_MODE` | `starttls` | Optional: `starttls` (required upgrade), `implicit` (TLS from connect) or `none` (trusted relay, no authentication). |
| `HARNESS_SMTP_PORT` | `587` / `465` / `25` for the three modes | Optional override, `1`–`65535`. |
| `HARNESS_SMTP_USERNAME`, `HARNESS_SMTP_PASSWORD` | unset = no auth | SMTP PLAIN authentication; set both or neither. Refused with `none`. |
| `HARNESS_VAPID_PUBLIC_KEY`, `HARNESS_VAPID_PRIVATE_KEY` | unset = Web Push off | Both needed to enable Web Push. The matching P-256 pair must be unpadded URL-safe base64 and is checked at startup. |
| `HARNESS_VAPID_SUBJECT` | unset | **Required once both keys are set** (startup fails without it): a `mailto:` address or an HTTPS URL, the operator contact sent to push services. |

### 3.11 The YAML config file

`HARNESS_CONFIG` points to a YAML file read by both modes and `migrate`. The api alone uses the price table. Everything in the file can also be set by environment variable except the price table.

```yaml
# database_url, api_address, worker_address, environment, auto_migrate are accepted too;
# the environment variables above override them.
usage_model_prices:           # USD per million tokens, keyed by the model alias requested on the gateway
  deepseek-v4.1-flash: { input_per_million: 0.14, output_per_million: 0.28 }
  local-model:         { input_per_million: 0,    output_per_million: 0 }
```

Prices are applied at query time to the reporting window, so changing a rate re-prices history. Usage totals include unpriced aliases with a cost of 0. Model aliases are the `AgentgatewayModel` names (what clients put in `"model"`).

### 3.12 Mounted files

| Path (suggested) | Mounted on | From | Read by | Required |
| --- | --- | --- | --- | --- |
| `/config/branding/` (`HARNESS_BRANDING_DIR`) | api | ConfigMap | Branding: `branding.yaml`, `custom.css`, icons ([section 11](#11-branding)). Re-read live, no restart. | no |
| `/config/harness/harness.yaml` (`HARNESS_CONFIG`) | api | ConfigMap | Model price table | no |
| `/config/connected-apps/connected-apps.yaml` (`HARNESS_CONNECTED_APPS_FILE`) | api **and** worker | ConfigMap | Connected-apps catalog | for connected apps |
| `/config/github-app/private-key` (`HARNESS_GITHUB_APP_PRIVATE_KEY_FILE`) | api and worker | Secret | GitHub App PEM | with `HARNESS_GITOPS_REPO` |
| `/config/pushover/{token,user-key}` (`HARNESS_PUSHOVER_TOKEN_FILE`, `HARNESS_PUSHOVER_USER_KEY_FILE`) | api and worker | Secret | Optional Pushover fallback credentials | no |
| `/config/vapid/{public-key,private-key}` (`HARNESS_VAPID_PUBLIC_KEY_FILE`, `HARNESS_VAPID_PRIVATE_KEY_FILE`) | api and worker | Secret | Web Push VAPID pair ([12.4](#124-web-push)) | if using these `_FILE` variables |
| SMTP password file (`HARNESS_SMTP_PASSWORD_FILE`) | api and worker | Secret | SMTP password | if using `HARNESS_SMTP_PASSWORD_FILE` |
| kubeconfig (`HARNESS_KUBECONFIG`) | api and worker, typically outside the cluster | local file or Secret | Kubernetes client configuration | no |
| `/config/config.json`, `/config/agent-card.json`, `/data` | generic-agent | Kagent / Substrate runtime | Materialized runtime config, A2A card and durable session database (`--config-dir` changes `/config`) | managed by runtime |
| `/tmp` | api | `emptyDir` | Multipart upload spooling | with S3 |
| `/var/cache/nginx`, `/tmp` | frontend | `emptyDir` | nginx | yes |

The distroless backend image has no shell; to inspect a pod use `kubectl debug` with an ephemeral container.

### 3.13 Telemetry (standard OpenTelemetry variables)

Read by the api and worker via the Go SDK. No `HARNESS_` prefix and no `_FILE` variant. The trace exporter is **off** when neither endpoint variable is set.

| Variable | Default | Purpose |
| --- | --- | --- |
| `OTEL_EXPORTER_OTLP_ENDPOINT` | unset | OTLP/HTTP collector base URL, e.g. `http://telemetry-collector.monitoring.svc:4318`; the exporter appends `/v1/traces`. |
| `OTEL_EXPORTER_OTLP_TRACES_ENDPOINT` | unset | Traces-only override; either enables the exporter. |
| `OTEL_SERVICE_NAME` | `unknown_service:harness` | **Set exactly `harness-api` on the api and `harness-worker` on the worker.** The usage views filter on these names ([section 10](#10-usage-clickhouse)). |
| `OTEL_RESOURCE_ATTRIBUTES` | unset | Comma-separated `key=value` resource attributes. `OTEL_SERVICE_NAME` overrides `service.name` here. |
| other `OTEL_EXPORTER_OTLP_*` (`_TRACES_*` overrides) | SDK defaults | HTTP exporter headers, timeout, compression and TLS certificate settings. |
| `OTEL_BSP_SCHEDULE_DELAY`, `OTEL_BSP_EXPORT_TIMEOUT`, `OTEL_BSP_MAX_QUEUE_SIZE`, `OTEL_BSP_MAX_EXPORT_BATCH_SIZE` | `5000` ms, `30000` ms, `2048`, `512` | Trace batch processor settings. |
| `OTEL_TRACES_SAMPLER`, `OTEL_TRACES_SAMPLER_ARG` | `parentbased_always_on`, unset | SDK overrides. Leave unset for usage attribution ([6.7](#67-tracing-to-clickhouse)). |
| `OTEL_ATTRIBUTE_*_LIMIT`, `OTEL_SPAN_*_LIMIT`, `OTEL_EVENT_ATTRIBUTE_COUNT_LIMIT`, `OTEL_LINK_ATTRIBUTE_COUNT_LIMIT` | SDK defaults | SDK caps for attributes, events and links. Keep the defaults for usage attribution. |

### 3.14 The generic agent's variables

Read by the Python agent, not the backend. Set in the Kagent `Harness`, whose env takes **literal values only** (no `secretKeyRef`); use the `egress` client-auth mode there so the agent holds no secret ([section 8](#8-the-generic-chat-agent)). These variables do not have `_FILE` variants.

| Variable | Req. | Default | Purpose |
| --- | --- | --- | --- |
| `GENERIC_AGENT_LLM_BASE_URL` | yes | | OpenAI-compatible base URL of the gateway, `https://llm-gw.example.com/v1`. |
| `GENERIC_AGENT_MCP_BASE_URL` | yes | | MCP server `x` is served at `<this>/x`, e.g. `https://mcp-gw.example.com/mcp`. |
| `GENERIC_AGENT_ALLOWED_MODELS` | yes | | Comma-separated allowlist; empty is refused at start. |
| `GENERIC_AGENT_ALLOWED_MCP_SERVERS` | no | empty = none | Comma-separated allowlist. |
| `GENERIC_AGENT_TOKEN_URL` | yes | | Keycloak token endpoint of the realm. |
| `GENERIC_AGENT_CLIENT_ID` | yes | | `harness-generic-agent`. |
| `GENERIC_AGENT_CLIENT_AUTH` | no | `egress` | `egress` sends a placeholder `Authorization: Basic kagent-credential-injected` that the sandbox's egress gateway replaces with the real credential; `secret` sends the secret in the form (local runs, tests). |
| `GENERIC_AGENT_CLIENT_SECRET` | with `secret` | | |
| `GENERIC_AGENT_GATEWAY_AUDIENCE` | no | `agentgateway` | `audience` requested in the token exchange. |
| `GENERIC_AGENT_DEFAULT_SYSTEM_PROMPT` | no | `You are a helpful assistant.` | Used when a turn sends no prompt. |
| `GENERIC_AGENT_EXCHANGE_MIN_REMAINING_SECONDS` | no | `600` | A cached exchanged token is reused only with this much validity left (capped at half its lifetime). |
| `GENERIC_AGENT_ATTACHMENT_MAX_BYTES` | no | `33554432` | Largest attachment passed on. |
| `GENERIC_AGENT_ATTACHMENT_TEXT_CHARS` | no | `100000` | Characters taken from one text or PDF attachment. |
| `GENERIC_AGENT_ATTACHMENT_FETCH_TIMEOUT_SECONDS` | no | `15` | Download timeout. |
| `GENERIC_AGENT_ATTACHMENT_ORIGINS` | no | built-in Backblaze B2 endpoint (see [`settings.py`](../agents/generic/src/harness_generic_agent/settings.py)) | Comma-separated origins URL parts may be fetched from. **Set it to your S3 origin** (the bucket hostname in virtual-hosted mode); empty allows any http(s) origin (local runs only). |

### 3.15 The platform-management MCP endpoint

Off unless `HARNESS_MCP_ADDRESS` is set. The api only. Setup and gateway wiring in [9.6](#96-the-harness-mcp-endpoint).

| Variable | Req. | Default | Purpose |
| --- | --- | --- | --- |
| `HARNESS_MCP_ADDRESS` | enables | off | The endpoint's own listener, for example `:8083`. Separate from the public `:8080` so the public route can never reach it; the process exits if the port is taken. Only AgentGateway's mcp listener should route to it. |

The endpoint reuses the OIDC settings of [3.2](#32-auth-and-sessions) and verifies the caller's Keycloak token itself (audience of `HARNESS_GATEWAY_CLIENT`), so it needs no extra secret. A Keycloak user who has never signed in to the web app is refused.

---

## 4. Example `app-template` values

A values file for the [bjw-s `app-template`](https://github.com/bjw-s-labs/helm-charts/tree/main/charts/other/app-template) chart (5.4.0): three controllers, one service account, one HTTPRoute, the credential hook Service, branding and config mounts. For a first install with login and model chat, keep Postgres, OIDC, the session key, A2A, and `HARNESS_GENERIC_AGENT` and `HARNESS_GENERIC_MODELS`. Remove the optional env blocks for connected apps and their hook, S3, GitHub App, ClickHouse and tracing; remove the corresponding worker variables, `service.credentials`, and the `config`, `connected-apps` and `github-app` entries under `persistence`. Omit `HARNESS_GENERIC_MCP_SERVERS` until you add an MCP server. Keep the branding mount with the ConfigMap in [section 11](#11-branding), or remove the mount and env var to use the defaults.

Edit the hostnames, Keycloak realm, ingress parent and Secret names. Replace `main` with matching image tags from a build containing the features you plan to use; older published versions may predate them. Prepare the namespace, Secrets and supporting objects ([4.2](#42-secrets-to-create-first), [4.3](#43-supporting-objects)):

```sh
kubectl create namespace harness   # skip if it already exists
helm install harness oci://ghcr.io/bjw-s-labs/helm/app-template --version 5.4.0 \
  --namespace harness -f values.yaml
```

With Flux, the same `values:` go into a `HelmRelease` that points at an `OCIRepository` for the chart. The deployment this was written against does exactly that: [`examples/deploy/`](../examples/deploy/) holds its manifests (HelmRelease, ExternalSecret, NetworkPolicy, Keycloak objects, CNPG patch), and [`docs/deploy/`](deploy/) the checkpoint-by-checkpoint notes it grew out of. They are one example, not a requirement.

### 4.1 `values.yaml`

```yaml
global:
  createDefaultServiceAccount: false

serviceAccount:
  harness: {}

defaultPodOptions:
  automountServiceAccountToken: false
  enableServiceLinks: false
  terminationGracePeriodSeconds: 60          # the backend drains work for up to 30 s on SIGTERM
  securityContext:
    runAsNonRoot: true
    runAsUser: 65532                           # distroless nonroot (backend)
    runAsGroup: 65532
    fsGroup: 65532
    fsGroupChangePolicy: OnRootMismatch
    seccompProfile: { type: RuntimeDefault }

controllers:
  frontend:
    pod:
      securityContext:                         # nginx-unprivileged runs as 101
        runAsNonRoot: true
        runAsUser: 101
        runAsGroup: 101
        fsGroup: 101
        fsGroupChangePolicy: OnRootMismatch
        seccompProfile: { type: RuntimeDefault }
    containers:
      app:
        image:
          repository: ghcr.io/mirceanton/a2a-harness/frontend
          tag: main                            # replace with a version or sha- tag and pin its digest
        probes:
          liveness: &frontend-probe
            enabled: true
            custom: true
            spec: { httpGet: { path: /healthz, port: &frontend-port 8080 }, periodSeconds: 10, timeoutSeconds: 3 }
          readiness: *frontend-probe
        resources:
          requests: { cpu: 10m, memory: 32Mi }
          limits: { memory: 128Mi }
        securityContext:
          allowPrivilegeEscalation: false
          readOnlyRootFilesystem: true
          capabilities: { drop: ["ALL"] }

  api:
    serviceAccount: { identifier: harness }
    pod:
      automountServiceAccountToken: true       # in-cluster Kubernetes client (catalog, Access tab)
    # Reload on secret/config changes. Do NOT reload on the branding ConfigMap: it is read live.
    # annotations:
    #   secret.reloader.stakater.com/reload: "harness-session,harness-oidc,harness-credentials-key,harness-extauth"
    containers:
      app:
        image:
          repository: ghcr.io/mirceanton/a2a-harness/backend
          tag: &backend-tag main               # replace with a version or sha- tag and pin its digest
        args: ["api"]
        env:
          HARNESS_ENVIRONMENT: production
          HARNESS_DATABASE_URL:
            valueFrom: { secretKeyRef: { name: harness-postgres-app, key: uri } }
          # --- identity and sessions (section 3.2) ---
          HARNESS_OIDC_ISSUER: https://auth.example.com/realms/example
          HARNESS_OIDC_REALM: example
          HARNESS_OIDC_CLIENT_ID: harness
          HARNESS_OIDC_CLIENT_SECRET:
            valueFrom: { secretKeyRef: { name: harness-oidc, key: client-secret } }
          HARNESS_OIDC_REDIRECT_URL: https://harness.example.com/api/auth/callback
          HARNESS_PUBLIC_URL: https://harness.example.com
          HARNESS_ADMIN_ROLE: harness-admin
          HARNESS_SESSION_KEY:
            valueFrom: { secretKeyRef: { name: harness-session, key: SESSION_KEY } }
          # --- gateway and Kagent (3.3, 3.4) ---
          HARNESS_GATEWAY_A2A_URL: https://a2a-gw.example.com
          HARNESS_A2A_PUSH_BASE_URL: https://harness.example.com   # see section 7.6; remove to disable push
          HARNESS_AGENT_NAMESPACES: ai-agents
          # --- model chats (3.5) ---
          HARNESS_GENERIC_AGENT: ai-agents/generic-agent
          HARNESS_GENERIC_MODELS: '[{"id":"example-model","name":"Example model"}]'
          HARNESS_GENERIC_MCP_SERVERS: '[{"id":"utils","name":"Utilities","description":"Clock and calculator","credentialMode":"agent"}]'
          # --- credential store, hook and connected apps (3.8): remove this block to switch it all off ---
          HARNESS_CREDENTIALS_KEY:
            valueFrom: { secretKeyRef: { name: harness-credentials-key, key: CREDENTIALS_KEY } }
          HARNESS_EXTAUTH_SECRET:
            valueFrom: { secretKeyRef: { name: harness-extauth, key: HARNESS_EXTAUTH_SECRET } }
          HARNESS_CONNECTED_APPS_FILE: /config/connected-apps/connected-apps.yaml
          # --- attachments (3.6): remove this block to switch off ---
          HARNESS_S3_ENDPOINT: https://s3.example.com
          HARNESS_S3_REGION: us-east-1
          HARNESS_S3_BUCKET: harness-attachments
          HARNESS_S3_ACCESS_KEY:
            valueFrom: { secretKeyRef: { name: harness-attachments, key: access-key } }
          HARNESS_S3_SECRET_KEY:
            valueFrom: { secretKeyRef: { name: harness-attachments, key: secret-key } }
          # HARNESS_IMAGE_ORIGINS: https://s3.example.com   # inline agent renders (3.6); defaults to the B2 origin plus HARNESS_S3_ENDPOINT's origin
          # --- agents and teams from PRs (3.7): remove this block to switch off ---
          HARNESS_GITOPS_REPO: example-org/agents-gitops
          HARNESS_GITHUB_APP_ID: "123456"
          HARNESS_GITHUB_APP_PRIVATE_KEY_FILE: /config/github-app/private-key
          # --- usage (3.9): remove this block to switch off ---
          HARNESS_CLICKHOUSE_URL: http://clickhouse.monitoring.svc:8123
          HARNESS_CLICKHOUSE_USER: harness_usage
          HARNESS_CLICKHOUSE_PASSWORD:
            valueFrom: { secretKeyRef: { name: harness-clickhouse, key: password } }
          HARNESS_CONFIG: /config/harness/harness.yaml
          # --- branding (section 11) ---
          HARNESS_BRANDING_DIR: /config/branding
          # --- tracing (3.13): remove both to switch off ---
          OTEL_EXPORTER_OTLP_ENDPOINT: http://telemetry-collector.monitoring.svc:4318
          OTEL_SERVICE_NAME: harness-api       # exactly this: the usage views match it
          # --- notifications (3.10): add the same settings on api and worker ---
        ports:
          - { name: hook, containerPort: 8082, protocol: TCP }     # credential hook, not on the public Service
        probes:
          liveness:
            enabled: true
            custom: true
            spec: { httpGet: { path: /healthz, port: &api-port 8080 }, periodSeconds: 10, timeoutSeconds: 3 }
          readiness:
            enabled: true
            custom: true
            spec: { httpGet: { path: /readyz, port: *api-port }, periodSeconds: 10, timeoutSeconds: 3 }
          startup:
            enabled: true
            custom: true
            spec: { httpGet: { path: /healthz, port: *api-port }, periodSeconds: 5, failureThreshold: 30 }
        resources:
          requests: { cpu: 50m, memory: 128Mi }
          limits: { memory: 512Mi }
        securityContext:
          allowPrivilegeEscalation: false
          readOnlyRootFilesystem: true
          capabilities: { drop: ["ALL"] }

  worker:
    replicas: 2                                # safe: River elects one scheduler leader, runs are idempotent
    strategy: RollingUpdate                    # the chart default (Recreate) would stop both on every rollout
    serviceAccount: { identifier: harness }
    pod:
      automountServiceAccountToken: true       # resolves automation targets from the Kagent catalog
    containers:
      app:
        image:
          repository: ghcr.io/mirceanton/a2a-harness/backend
          tag: *backend-tag
        args: ["worker"]
        env:
          HARNESS_ENVIRONMENT: production
          HARNESS_DATABASE_URL:
            valueFrom: { secretKeyRef: { name: harness-postgres-app, key: uri } }
          HARNESS_GATEWAY_A2A_URL: https://a2a-gw.example.com
          HARNESS_A2A_PUSH_BASE_URL: https://harness.example.com
          HARNESS_AGENT_NAMESPACES: ai-agents
          # OIDC on the worker: all four, or none (then automations cannot run)
          HARNESS_OIDC_ISSUER: https://auth.example.com/realms/example
          HARNESS_OIDC_CLIENT_ID: harness
          HARNESS_OIDC_CLIENT_SECRET:
            valueFrom: { secretKeyRef: { name: harness-oidc, key: client-secret } }
          HARNESS_OIDC_REDIRECT_URL: https://harness.example.com/api/auth/callback
          HARNESS_SESSION_KEY:
            valueFrom: { secretKeyRef: { name: harness-session, key: SESSION_KEY } }
          HARNESS_GENERIC_AGENT: ai-agents/generic-agent   # match the api setting
          HARNESS_CREDENTIALS_KEY:
            valueFrom: { secretKeyRef: { name: harness-credentials-key, key: CREDENTIALS_KEY } }
          HARNESS_CONNECTED_APPS_FILE: /config/connected-apps/connected-apps.yaml
          HARNESS_GITOPS_REPO: example-org/agents-gitops
          HARNESS_GITHUB_APP_ID: "123456"
          HARNESS_GITHUB_APP_PRIVATE_KEY_FILE: /config/github-app/private-key
          OTEL_EXPORTER_OTLP_ENDPOINT: http://telemetry-collector.monitoring.svc:4318
          OTEL_SERVICE_NAME: harness-worker
        probes:
          liveness:
            enabled: true
            custom: true
            spec: { httpGet: { path: /healthz, port: &worker-port 8081 }, periodSeconds: 10, timeoutSeconds: 3 }
          readiness:
            enabled: true
            custom: true
            spec: { httpGet: { path: /readyz, port: *worker-port }, periodSeconds: 10, timeoutSeconds: 3 }
          startup:
            enabled: true
            custom: true
            spec: { httpGet: { path: /healthz, port: *worker-port }, periodSeconds: 5, failureThreshold: 30 }
        resources:
          requests: { cpu: 50m, memory: 128Mi }
          limits: { memory: 512Mi }
        securityContext:
          allowPrivilegeEscalation: false
          readOnlyRootFilesystem: true
          capabilities: { drop: ["ALL"] }

rbac:
  roles:
    cluster-read:
      type: ClusterRole
      rules:
        - apiGroups: [api.kagent.dev]
          resources: [agents, remotemcpservers, modelconfigs]
          verbs: [get, list, watch]
        - apiGroups: [agentgateway.dev]
          resources: [agentgatewaypolicies, agentgatewaybackends, agentgatewaymodels]
          verbs: [get, list, watch]
        - apiGroups: [gateway.networking.k8s.io]
          resources: [httproutes]
          verbs: [get, list, watch]
  bindings:
    cluster-read:
      type: ClusterRoleBinding
      roleRef: { identifier: cluster-read }
      subjects:
        - identifier: harness

service:
  frontend: { controller: frontend, ports: { http: { port: *frontend-port } } }
  api:      { controller: api,      ports: { http: { port: *api-port } } }
  worker:   { controller: worker,   ports: { http: { port: *worker-port } } }
  # The credential hook as AgentGateway sees it. Named harness-credentials (release "harness" + identifier).
  # Never route it publicly. Remove with the HARNESS_EXTAUTH_* settings if you use no user-mode MCP servers.
  credentials:
    controller: api
    ports: { hook: { port: 8082 } }

route:
  harness:
    hostnames: ["harness.example.com"]
    parentRefs:
      - { name: your-gateway, namespace: your-gateway-namespace, sectionName: https }
    rules:
      - matches: [{ path: { type: PathPrefix, value: /api } }]
        backendRefs: [{ identifier: api, port: http }]
      - backendRefs: [{ identifier: frontend, port: http }]

persistence:
  api-tmp:
    type: emptyDir
    sizeLimit: 256Mi
    advancedMounts: { api: { app: [{ path: /tmp }] } }
  branding:
    type: configMap
    name: harness-branding
    advancedMounts: { api: { app: [{ path: /config/branding, readOnly: true }] } }
  config:
    type: configMap
    name: harness-config
    advancedMounts: { api: { app: [{ path: /config/harness, readOnly: true }] } }
  connected-apps:
    type: configMap
    name: harness-connected-apps
    advancedMounts:
      api:    { app: [{ path: /config/connected-apps, readOnly: true }] }
      worker: { app: [{ path: /config/connected-apps, readOnly: true }] }
  github-app:
    type: secret
    name: harness-github-app
    defaultMode: 0440
    advancedMounts:
      api:    { app: [{ path: /config/github-app, readOnly: true }] }
      worker: { app: [{ path: /config/github-app, readOnly: true }] }
  nginx-cache:
    type: emptyDir
    advancedMounts: { frontend: { app: [{ path: /var/cache/nginx }] } }
  nginx-tmp:
    type: emptyDir
    advancedMounts: { frontend: { app: [{ path: /tmp }] } }
```

### 4.2 Secrets to create first

Create the Secrets referenced by your values in the release namespace **before** installing. Run the `kubectl create secret` commands below with `-n harness` (or your release namespace). In a GitOps setup, create the same Secrets with your secret tooling (SOPS, External Secrets, Sealed Secrets); only the names and keys matter.

| Secret | Keys | How | Lose it and… |
| --- | --- | --- | --- |
| `harness-postgres-app` | `uri` | Created by CloudNativePG (`<cluster>-app`), or `kubectl create secret generic harness-postgres-app --from-literal=uri='postgres://…'` | the app cannot start |
| `harness-oidc` | `client-secret` | Copy from the Keycloak `harness` client's Credentials tab: `kubectl create secret generic harness-oidc --from-literal=client-secret="$OIDC_CLIENT_SECRET"` | regenerate it in Keycloak |
| `harness-session` | `SESSION_KEY` | `kubectl create secret generic harness-session --from-literal=SESSION_KEY="$(openssl rand -base64 32)"` | everyone is signed out; stored webhook secrets become unreadable (rotate each) |
| `harness-credentials-key` | `CREDENTIALS_KEY` | `kubectl create secret generic harness-credentials-key --from-literal=CREDENTIALS_KEY="$(openssl rand -base64 32)"` | **every stored connected-app token is lost** (users reconnect). Keep an offline copy. |
| `harness-extauth` | `HARNESS_EXTAUTH_SECRET` | `kubectl create secret generic harness-extauth --from-literal=HARNESS_EXTAUTH_SECRET="$(openssl rand -hex 32)"` | rotate it in the harness **and** in the gateway policies together |
| `harness-attachments` | `access-key`, `secret-key` | from your S3 provider | attachments stop working |
| `harness-github-app` | `private-key` | the App's PEM file | agent-change PRs stop |
| `harness-clickhouse` | `password` | the `harness_usage` user's password ([section 10](#10-usage-clickhouse)) | usage unavailable |

The example deployment generates the two random keys once with an External Secrets `Password` generator (`refreshInterval: "0"`, `creationPolicy: Orphan`, never regenerated) and keeps a copy in its password manager.

### 4.3 Supporting objects

These are not in `values.yaml` and are easy to forget.

**Postgres.** A recent Postgres (tested on 18) will do; the app needs one database and an owner. With the CloudNativePG operator the minimum is:

```yaml
apiVersion: postgresql.cnpg.io/v1
kind: Cluster
metadata: { name: harness-postgres }
spec:
  instances: 1                 # 2 or 3 for HA
  storage: { size: 10Gi }
  bootstrap:
    initdb: { database: harness, owner: harness }
```

CNPG then creates the Secret `harness-postgres-app` with key `uri` (the DSN) that the values file reads. Add the backup configuration of [14.3](#143-postgres) before you put real data in it.

**ConfigMaps** `harness-branding` ([section 11](#11-branding)), `harness-config` (the price table, [3.11](#311-the-yaml-config-file)) and `harness-connected-apps` ([9.4](#94-the-connected-apps-catalog)). For the latter two, save the YAML under the indicated filename and use `kubectl -n harness create configmap harness-config --from-file=harness.yaml` or `kubectl -n harness create configmap harness-connected-apps --from-file=connected-apps.yaml`. To omit a ConfigMap, remove its mounts and env references.

**Ingress attachment.** Replace `your-gateway`, `your-gateway-namespace` and `https` with the edge Gateway name, namespace and TLS listener name. The listener must allow HTTPRoutes from the `harness` namespace (`allowedRoutes.namespaces`); its certificate and DNS must cover `harness.example.com`. Check that the generated `HTTPRoute` reports `Accepted=True` and `ResolvedRefs=True`.

**NetworkPolicies** (if your namespace is default-deny):

- Ingress to the api and frontend on 8080 **only from your ingress gateway** pods. Kagent push callbacks and webhooks arrive through that same public hostname, so the one rule covers them.
- Ingress to the api on **8082** only from the AgentGateway data-plane pods (the credential hook). It is protected twice: this policy and the shared secret.
- Egress, if restricted: Postgres, Keycloak, `a2a-gw` (and the Kubernetes API from the api and worker), your S3 endpoint from the api and the OTLP collector from api and worker, `api.github.com` from api and worker (GitHub App), the connected apps' provider hosts (for example `github.com` and `api.github.com` for GitHub OAuth and Test) from the api and worker, ClickHouse from the api, and ntfy, Pushover, your SMTP server (its configured port) and the [browser push services](#124-web-push) (port 443) from api and worker. The push-service hosts are `fcm.googleapis.com`, `updates.push.services.mozilla.com`, `*.push.apple.com` and `*.notify.windows.com`.

**Traffic policy on the route.** `/api` carries long-lived streams (Connect server streaming). Nothing in the path may buffer responses, compress them, or time them out sooner than your longest silent tool call. The backend sends `X-Accel-Buffering: no` on every `/api/` response. On Envoy Gateway also set, for the harness route, a `BackendTrafficPolicy` with `timeout.http.requestTimeout: 0s` and `streamIdleTimeout: 0s`, and leave compression off. Other ingresses need the equivalent (for nginx-ingress, `proxy-buffering: off` and long `proxy-read-timeout`).

**Public paths.** The api serves these without a session: `GET /api/config`, `/api/branding/*`, `/api/auth/*`, `POST /api/a2a/push/{token}` (Kagent callbacks, the unguessable path token is the credential), and `POST /api/automations/{id}/webhook` (authenticated by its secret). Everything else is behind the session. `GET /healthz` and `/readyz` are not under `/api` and are for the cluster, not the route.

---

## 5. Keycloak

The harness uses Keycloak for four things: the user's login (OIDC), the user's roles (what they may call), token exchange by agents (so every hop carries the user's identity) and service-account tokens for agents that act as themselves.

The steps are given as console actions with the Keycloak setting names. The example deployment declares the same objects with the hostzero Keycloak operator; ready-made manifests are in [`examples/agentgateway/keycloak/`](../examples/agentgateway/keycloak/) and [`examples/agentgateway/generic-agent/keycloak.yaml`](../examples/agentgateway/generic-agent/keycloak.yaml). Any other way of creating the same objects (Terraform, `kcadm`, realm import) is equivalent.

### 5.1 Realm settings

Use an existing realm or create one; users, groups and every object below live in it. The realm's name is part of the issuer URL (`https://auth.example.com/realms/<realm>`).

- **Tokens.** Keycloak's usual 5-minute access token lifespan is shorter than an 8-minute turn and makes the harness refresh on every authenticated request. Set the `harness` client's Access Token Lifespan above `HARNESS_TOKEN_MIN_REMAINING` (for example 15 minutes with the default 10-minute threshold). Refresh happens before sending; it cannot extend a token already in an agent's turn.
- **Sessions.** Set *SSO Session Idle* and *SSO Session Max* at least as long as `HARNESS_SESSION_IDLE_TIMEOUT` (7 days) and `HARNESS_SESSION_MAX_AGE` (30 days), see [3.2](#32-auth-and-sessions).
- **Standard token exchange.** Needs a Keycloak version with Standard Token Exchange V2 (26.2 or later). It is enabled per client (5.3).

### 5.2 The `basic` scope, `agentgateway-audience` and the `agentgateway` client

1. **`basic` client scope.** In Keycloak 26 the access token's `sub` claim is emitted by the `basic` scope (a `sub` mapper). **Every client that produces a user or agent token must have `basic` as a default scope**: `harness`, the agents' clients, the CLI client. Clients created by old imports or older operators may lack it. Without `sub` the per-user token budget silently stops applying (the policy skips a descriptor whose expression fails) and the credential hook cannot identify the user. Check with a decoded access token: `sub` must be present.
2. **`agentgateway-audience` client scope**: protocol OpenID Connect, with one *Audience* mapper: *Included Client Audience* `agentgateway`, add to access token on, add to ID token off. Create the target client described below before configuring this mapper. Add the scope as a **default** scope to `harness` and to agent clients, including the exchange client. For the optional CLI client use it as an **optional** scope and request it explicitly. The gateway's JWT policy requires `aud: agentgateway` (6.2); without it every call is a 401.
3. **`agentgateway` client.** A bearer-only (or minimal) client that exists only to hold the **client roles** `model.<name>`. Create it with no flows enabled. Leave *Full scope allowed* on for the clients that call the gateway, so `resource_access.agentgateway.roles` appears in their tokens (the model policy in 6.4 reads exactly that claim).

### 5.3 Clients

| Client | Type | Settings |
| --- | --- | --- |
| `harness` | Confidential, standard flow only | Valid redirect URI `https://harness.example.com/api/auth/callback`; valid post-logout redirect URI `https://harness.example.com/`; web origin `https://harness.example.com`; direct access grants **off**; service accounts off. Default scopes: `basic`, `profile`, `email`, `roles`, `web-origins`, `acr`, `agentgateway-audience`. Its secret is `HARNESS_OIDC_CLIENT_SECRET`. |
| `harness` audience mappers | on the `harness` client | One *Audience* mapper per agent client that exchanges the user's token (today: `harness-generic-agent`), *Included Client Audience* = that client id. An agent can only exchange a token whose `aud` contains its own client id; otherwise model chats fail with `token_exchange_failed: Client is not within the token audience`. Users sign in again afterwards. [Example](../examples/agentgateway/keycloak/login-client-audience.yaml). |
| `harness-generic-agent` | Confidential, service account on, standard flow off, direct grants off | Attribute `standard.token.exchange.enabled=true`; default scopes `basic`, `profile`, `roles`, `agentgateway-audience`; **Access Token Lifespan at least 20 minutes** (a turn may last 8 minutes and the agent reuses an exchanged token only with 10 minutes left); the mapper below. [Example](../examples/agentgateway/generic-agent/keycloak.yaml). |
| `kagent-<name>` (one per Kagent agent) | Confidential, service account on, standard flow off, direct grants off | Default scopes `roles` and `agentgateway-audience` (add `basic`); **Access Token Lifespan 86400** (24 h); the agent's own role mappings (5.5). |
| `kagent-<team>-team` (one per team) | as above | A team shares **one** MCP identity; see [7.5](#75-teams-and-the-one-credential-per-origin-constraint). |
| `agentgateway-cli` (optional) | Public, device flow | For `curl` testing only. Enable *OAuth 2.0 Device Authorization Grant*, with `basic` and `roles` as default scopes and `agentgateway-audience` as an optional scope. |

**The `act` mapper** on every client that exchanges tokens (`harness-generic-agent`): a *Hardcoded claim* mapper, claim name `act.sub`, claim value the client id, JSON type String, add to access token on. Keycloak's exchange does not emit `act` itself, and the gateway's on-behalf-of rule (`azp == act.sub`) needs it. Result of an exchange: `sub` = the user, `azp` = the agent's client, `aud` = `agentgateway`, `act.sub` = the agent. Keycloak refuses to exchange a token that already has `act`, so an agent must always exchange the **original** user token.

### 5.4 Roles and groups

The gateway authorizes on role names, matched exactly (there are no wildcards). The harness' Access tab and pickers read the same roles, so what users see is what the gateway enforces.

| Role | Kind | Grants |
| --- | --- | --- |
| `agent.<namespace>.<name>` | realm | May call that agent or team over A2A, and read its card. Same for agents and teams. `agent.ai-agents.generic-agent` is needed for model chats. |
| `model.<alias>` | client role on `agentgateway` | May use that model; `<alias>` is the `AgentgatewayModel` name. |
| `mcp.<target>` | realm | All tools of an MCP server (`<target>` is the target name in the gateway backend). |
| `tool.<target>.<tool>` | realm | One tool. |
| `audio.transcribe`, `audio.speak` | realm | Optional speech-to-text / text-to-speech authorization, enforced only if you apply the optional policy in [`examples/agentgateway/speech/`](../examples/agentgateway/speech/). The homelab's `audio` listener currently accepts any valid user token ([section 13](#13-voice)). |
| `harness-admin` | realm (`HARNESS_ADMIN_ROLE`) | Administrator: cancel any run or approval, edit and delete app-managed agents. Admins never approve for someone else. Assign it to individuals; mapping it to the whole user group makes everyone an admin. |
| `access` | client role on `harness` (optional) | A browser flow that denies login without it keeps strangers out of the app entirely. |

Roles reach users **through groups**: create a group per audience (for example `users` and `operators`), map the role sets onto the groups, add people to the groups. A team lead's members are reached with the **user's** token (the whole tree runs on the caller's identity), so a user who may call a team also needs `agent.<ns>.<member>` for each member the lead calls over the gateway, or the optional `agent.member-calls` rule in the A2A policy ([6.3](#63-a2a-routes-to-kagent)). Native `subAgent` members in Kagent 1.0.2 do not make a separate A2A call; their model calls carry the user's token ([7.5](#75-teams-and-the-one-credential-per-origin-constraint)).

### 5.5 Service-account clients for agents: token refresh and the fresh-install race

A Kagent agent that acts as itself (model call with its own key, MCP calls with a static credential) authenticates with a **service-account token** Keycloak issues to its `kagent-<name>` client by the client-credentials grant. Kagent consumes it as a Kubernetes Secret (`kagent-<name>-token`, keys `token` and `authorization: Bearer <token>`).

- **Cadence.** The token's life is the client's *Access Token Lifespan* (86400 s here). Something must mint a fresh one on a schedule well below that. The templates this repo renders (`gitops/templates`) use an External Secrets `Webhook` generator posting `grant_type=client_credentials` to the token endpoint, an `ExternalSecret` with `refreshInterval: 12h` (the live agents use `1h`), and a `Password`-generated client secret that is never regenerated (`refreshInterval: "0"`, `prune: disabled`). Any scheduler is fine (a CronJob, a sidecar, ExternalSecrets); the rule is: **refresh interval at most half the token lifespan**, because the agent presents whatever token the Secret holds.
- **Fresh-install race.** The first token can be minted before Keycloak finishes applying the new client's default scopes and role mappings. That token lacks the `agentgateway` audience or the model role, the gateway answers 401 or 403 on the model route and the agent's first task fails, and with a 12 h refresh it does not heal for hours. After the Keycloak objects report ready, **force one re-sync** of the token (`gitops/scripts/resync-token.sh <name> [namespace]` in this repo: it waits for the `KeycloakClient` and its role mappings to be Ready, then annotates the token `ExternalSecret` with `external-secrets.io/force-sync`; with another scheduler, trigger one run). Do this once per new agent. The app surfaces the symptom as a merged but not-Ready change with the `ResolvedRefs` message, or `failed` after 30 minutes.
- The user-token path is different and needs none of this: agents that use `tokenPassthrough` carry the **caller's** token, which the harness keeps fresh.

---

## 6. AgentGateway

AgentGateway (v1.8.1, `agentgateway.dev/v1alpha1`) is the single control point: JWT validation, authorization by role, user-credential injection for MCP, per-user token budgets and traces. The reference manifests, validated against a test cluster, are in [`examples/agentgateway/`](../examples/agentgateway/) (its [README](../examples/agentgateway/README.md) has the file map, the apply order and `curl` recipes to try each route type). This section is what you need to know to adapt them.

### 6.1 The Gateway and its three listeners

One `Gateway` (`gatewayClassName: agentgateway`) with three HTTP listeners, each exposed to users through your ingress gateway as its own hostname (a plain `HTTPRoute` to the Service on that port):

| Listener | Port | Public hostname | Serves |
| --- | --- | --- | --- |
| `llm` | 4000 | `llm-gw.example.com` | Model routes (`AgentgatewayModel`). `allowedRoutes` accepts only `AgentgatewayModel` from the **same** namespace, so models must live in the Gateway's namespace. |
| `mcp` | 3000 | `mcp-gw.example.com` | MCP servers (`AgentgatewayBackend` with `mcp`). |
| `a2a` | 3001 | `a2a-gw.example.com` | Kagent agents and teams. |

`HARNESS_GATEWAY_A2A_URL` is the `a2a` hostname; the generic agent's `GENERIC_AGENT_LLM_BASE_URL` and `GENERIC_AGENT_MCP_BASE_URL` are the `llm` and `mcp` hostnames. Streams must not be buffered or cut early between your ingress and the gateway either (no request timeout on these routes).

Create the data-plane Gateway in the namespace that will hold the policies and routes:

```yaml
apiVersion: gateway.networking.k8s.io/v1
kind: Gateway
metadata: { name: agentgateway, namespace: gateway-ns }
spec:
  gatewayClassName: agentgateway
  listeners:
    - name: llm
      port: 4000
      protocol: HTTP
      allowedRoutes:
        namespaces: { from: Same }
        kinds: [{ group: agentgateway.dev, kind: AgentgatewayModel }]
    - name: mcp
      port: 3000
      protocol: HTTP
      allowedRoutes:
        namespaces: { from: Same }
        kinds: [{ group: gateway.networking.k8s.io, kind: HTTPRoute }]
    - name: a2a
      port: 3001
      protocol: HTTP
      allowedRoutes:
        namespaces: { from: Same }
        kinds: [{ group: gateway.networking.k8s.io, kind: HTTPRoute }]
```

In that same namespace, create an edge `HTTPRoute` per hostname. For example, for A2A:

```yaml
apiVersion: gateway.networking.k8s.io/v1
kind: HTTPRoute
metadata: { name: a2a-gw, namespace: gateway-ns }
spec:
  hostnames: [a2a-gw.example.com]
  parentRefs: [{ name: your-gateway, namespace: your-gateway-namespace, sectionName: https }]
  rules:
    - backendRefs: [{ name: agentgateway, port: 3001 }]
```

Repeat with `llm-gw.example.com`:4000 and `mcp-gw.example.com`:3000. Use the actual Service name provisioned for the data plane. As in [4.3](#43-supporting-objects), the edge listener needs certificates and DNS for those hosts and must admit routes from `gateway-ns`. Keep the copied A2A and MCP routes and their backend objects in `gateway-ns`, replacing the examples' namespace references. To attach an MCP route from another namespace, explicitly allow that namespace on the `mcp` listener.

### 6.2 JWT authentication

One Gateway-wide policy validates every call against the realm:

```yaml
apiVersion: agentgateway.dev/v1alpha1
kind: AgentgatewayPolicy
metadata: { name: jwt }
spec:
  targetRefs:
    - { group: gateway.networking.k8s.io, kind: Gateway, name: agentgateway }
  traffic:
    jwtAuthentication:
      mode: Strict
      providers:
        - issuer: https://auth.example.com/realms/example
          audiences: [agentgateway]
          jwks:
            remote: { url: https://auth.example.com/realms/example/protocol/openid-connect/certs }
      mcp:                                     # lets MCP clients discover the authorization server
        provider: Keycloak
        resourceMetadata:
          resource: https://mcp-gw.example.com
          authorizationServers: ["https://auth.example.com/realms/example"]
          scopesSupported: [openid, profile, email, roles, groups]
          bearerMethodsSupported: [header]
```

`Strict` means no token, no entry. A token without `aud: agentgateway` is a 401 (fix: the audience scope, 5.2). After validating, the gateway **strips** the caller's `Authorization` header. Backends see no token unless their policy says `backend.auth.passthrough` (6.5). A discovery route for `/.well-known/oauth-protected-resource` on the `mcp` listener (a bare `HTTPRoute` with no backend) completes the MCP metadata.

### 6.3 A2A routes to Kagent

One backend, one route and three policies serve every agent and team, so a new agent needs no gateway change. Files: [`a2a/`](../examples/agentgateway/a2a/).

| Object | What it does |
| --- | --- |
| `AgentgatewayBackend` `kagent-a2a` | `a2a: { host: kagent-controller.<kagent-ns>.svc.cluster.local, port: 8083 }`. |
| `HTTPRoute` on the `a2a` listener | `PathPrefix /agents/` to that backend; no rewrite (the gateway path equals Kagent's). |
| backend policy | `backend.auth.passthrough: {}` so the validated user token **reaches Kagent** (needed by the generic agent and by `tokenPassthrough` agents, which forward it to models and MCP), and `backend.http.requestTimeout: 30m` (a unary call waits for the task). |
| route policy | `traffic.timeouts`: `request: 30m`, `responseIdle: 10m`. `responseIdle` is what cuts a stalled stream. Keep it above your longest silent tool call. |
| authz policy | CEL: the user needs realm role `agent.<ns>.<name>` for `/agents/<ns>/<name>/…`, including the card. |

**NetworkPolicy.** The gateway data-plane pods must be allowed to reach `kagent-controller:8083`. Kagent's own ingress policy usually does not admit them; without an additive policy every A2A call returns `503 connection timed out` ([`networkpolicy/`](../examples/agentgateway/networkpolicy/)).

### 6.4 Models

Each model is an `AgentgatewayModel` **in the Gateway's namespace**, with the provider key held in a Secret that never reaches clients, and a per-model authorization on the user's `model.<alias>` client role ([`models/example-model.yaml`](../examples/agentgateway/models/example-model.yaml)). Create the Secret `example-token` with key `EXAMPLE_API_KEY` in `gateway-ns` and replace `baseURL` with your provider's OpenAI-compatible endpoint:

```yaml
apiVersion: agentgateway.dev/v1alpha1
kind: AgentgatewayModel
metadata: { name: example-model, namespace: gateway-ns }     # name = the alias clients request
spec:
  provider: Custom                              # any OpenAI-compatible upstream
  baseURL: https://api.example.com/v1
  custom:
    providerOverride: example
    formats: [{ type: Completions }]
  parentRefs: [{ group: gateway.networking.k8s.io, kind: Gateway, name: agentgateway, sectionName: llm }]
  policies:
    auth: { secretRef: { name: example-token, key: EXAMPLE_API_KEY } }
    authorization:
      action: Allow
      policy:
        matchExpressions:
          - request.path == "/v1/models"       # the model list stays open so pickers can list
          - '("model." + llmRequest.model) in jwt.resource_access["agentgateway"].roles'
```

Clients call `https://llm-gw.example.com/v1/chat/completions` with `{"model": "<alias>"}`. For each model you offer in `HARNESS_GENERIC_MODELS` or bind in a Kagent `ModelConfig`, create the `AgentgatewayModel`, the Keycloak client role `model.<alias>` on `agentgateway`, and map it to the groups or service accounts that may use it. The alias is also the key of the price table.

### 6.5 MCP gateway and credential passthrough

MCP servers are `AgentgatewayBackend`s of type `mcp`, one per server, with a route on the `mcp` listener (`/mcp/<name>`) and a policy that authorizes on `mcp.<target>` / `tool.<target>.<tool>` roles. Tools a user may not call are hidden from `tools/list` and refused. Tool names clients see are prefixed `<target>_`.

Who the server acts as is chosen **per server, in Git**, by what that server's policy contains. [Section 9](#9-mcp-servers-and-credential-modes) walks through the three modes; the building blocks:

- **Token passthrough** (`backend.auth.passthrough: {}`) puts the validated caller token back on the call. A2A needs it (6.3). An MCP server that reads the token itself (a fixture that echoes claims, a server that verifies the caller) needs it too. Agent-mode servers (static key) and user-mode servers (credential hook) do not.
- **`backend.auth.secretRef`** adds a static credential to every call.
- **`backend.extAuth.http`** asks the harness credential hook for the calling user's own token first.
- **On-behalf-of rule** ([`auth/on-behalf-of.yaml`](../examples/agentgateway/auth/on-behalf-of.yaml)): a route-level `traffic.authorization` such as `has(jwt.act) && jwt.azp == jwt.act.sub && jwt.azp in ["harness-generic-agent", …]` makes a server callable only by listed agents acting for a user, never by a user token directly.

Token passthrough from agents works because the exchanged token (generic agent) or the caller's token (Kagent `tokenPassthrough` agents) is what reaches the gateway; the gateway authorizes on the **user's** roles.

### 6.6 Per-user token budgets

Budgets are enforced by AgentGateway, not by the app: a remote rate-limit service holds per-user counters, the gateway asks it before each model call and charges the real token count afterwards. Three parts: the policy on the `llm` listener, the limiter and its counter store.

**Prerequisites that make it per-user** (without them budgets key onto the wrong identity or none):

1. Every model call to be counted against a user must carry **the initiating user's token**. Generic-agent calls do (token exchange). Kagent agents must use `ModelConfig.tokenPassthrough: true`, so the caller's bearer is the model key and every call of a team or sub-agent counts against the user who started the chat ([7.3](#73-model-configs-and-token-passthrough)). The example below exempts service-account traffic.
2. The token must carry `sub` (the `basic` scope, 5.2). A token without `sub` makes the descriptor expression fail and the call goes **unbudgeted**, never onto a shared key.

**The policy** on the `llm` listener. Two descriptors give a daily and a monthly window; the expression exempts service-account tokens (no `sid`, since a client-credentials token has no user session) so agent-owned traffic is neither checked nor charged:

```yaml
apiVersion: agentgateway.dev/v1alpha1
kind: AgentgatewayPolicy
metadata: { name: llm-token-budgets }
spec:
  targetRefs:
    - { group: gateway.networking.k8s.io, kind: Gateway, name: agentgateway, sectionName: llm }
  traffic:
    rateLimit:
      global:
        domain: agentgateway                   # must equal `domain` in the limiter's config
        failureMode: FailOpen                  # budgets are a cost guard, not a security boundary
        backendRef: { name: ratelimit, port: 8081 }
        descriptors:
          - unit: Tokens
            entries: [{ name: user,       expression: "has(jwt.sid) ? jwt.sub : null" }]
          - unit: Tokens
            entries: [{ name: user.month, expression: "has(jwt.sid) ? jwt.sub : null" }]
    # The reference limiter returns an empty 429 body, so the harness could not tell a budget from a provider
    # throttle. Rewrite only limiter denials: 429, advisory x-ratelimit-* headers, no content-type.
    transformation:
      response:
        body: >-
          response.code == 429
          && "x-ratelimit-limit" in response.headers
          && !("content-type" in response.headers)
          ? {"error": {"message": "budget_reached: LLM token budget exhausted for this user", "type": "budget_reached", "code": "budget_reached"}}
          : null
```

The harness and generic agent check a 429's **body first**: `budget_reached`, “token budget” or “budget reached” indicates a budget denial; other non-empty responses indicate throttling. For an empty body, a numeric `x-ratelimit-remaining` of zero or less is the fallback. The rewrite gives Kagent a recognizable error body even if it drops the response headers. Keep the descriptor entry names (`user`, `user.month`) and the `domain` identical in the limiter's configuration, which is a ConfigMap read by the Envoy `ratelimit` service:

```yaml
# ConfigMap key config.yaml, mounted at /data/ratelimit/config/
domain: agentgateway
descriptors:
  - key: user                       # default per-user budget per UTC day
    rate_limit: { unit: day, requests_per_unit: 2000000 }
  - key: user.month                 # default per-user budget per calendar month (needs USE_CALENDAR_MONTH_RATE_LIMIT)
    rate_limit: { unit: month, requests_per_unit: 30000000 }
  # Override for one user: an exact key+value descriptor matches before the key-only defaults.
  # The value is the user's Keycloak id (jwt.sub; the harness stores it as users.keycloak_subject). Override both windows.
  # - { key: user,       value: "00000000-0000-0000-0000-000000000000", rate_limit: { unit: day,   requests_per_unit: 10000000 } }
  # - { key: user.month, value: "00000000-0000-0000-0000-000000000000", rate_limit: { unit: month, requests_per_unit: 100000000 } }
```

Administrators get no implicit exemption. To exempt someone, give them a very large override. The limit is soft: tokens are charged after a response completes, so a user can overshoot by one request, and concurrent requests can overshoot further.

**The limiter** is the open-source Envoy [`ratelimit`](https://github.com/envoyproxy/ratelimit) service (a Deployment of `envoyproxy/ratelimit`, port 8081 gRPC, 8080 HTTP), with these environment variables:

| Variable | Value | Why |
| --- | --- | --- |
| `RUNTIME_ROOT` / `RUNTIME_SUBDIRECTORY` | `/data` / `ratelimit` | Config is read from `/data/ratelimit/config/`. |
| `RUNTIME_WATCH_ROOT` | `"false"` | Kubernetes ConfigMap mounts are symlink swaps. |
| **`RUNTIME_IGNOREDOTFILES`** | **`"true"`** | A ConfigMap volume contains `config.yaml -> ..data/config.yaml` plus a timestamped hidden directory. By default the loader follows dot-prefixed entries too, loads the file a second time through `..data/` and rejects everything with `duplicate domain 'agentgateway'`. The limiter then answers every request with an error. |
| `REDIS_SOCKET_TYPE` / `REDIS_URL` | `tcp` / `<counter-store>:6379` | The counter store. |
| `USE_CALENDAR_MONTH_RATE_LIMIT` | `"true"` | True calendar-month windows (UTC). Without it the server uses a fixed 30-day window counted from the Unix epoch. |
| `GRPC_PORT` / `PORT` | `8081` / `8080` | gRPC for the gateway; `/ready` on 8080. |
| `USE_STATSD` / `USE_PROMETHEUS` | `"false"` / `"true"` | Metrics on `:9090/metrics`. |

Run it with a restricted NetworkPolicy: ingress on 8081 only from the gateway pods, egress only to the counter store and cluster DNS.

**The counter store** is any Redis-compatible server; the example uses a single-replica [Dragonfly](https://www.dragonflydb.io/) managed by its operator:

```yaml
apiVersion: dragonflydb.io/v1alpha1
kind: Dragonfly
metadata: { name: ratelimit-dragonfly, namespace: gateway-ns }
spec:
  replicas: 1
  args: ["--proactor_threads=1"]
  resources:
    requests: { cpu: 10m, memory: 128Mi }
    limits: { memory: 256Mi }          # 256Mi is the FLOOR, see below
  snapshot:
    persistentVolumeClaimSpec:
      accessModes: [ReadWriteOnce]
      resources: { requests: { storage: 128Mi } }
```

**The 256Mi floor.** Dragonfly refuses to start below **256 MiB of memory per proactor thread** (`There are 1 threads, so 256.00MiB are required`). If `--maxmemory` is derived from the container limit, a single thread needs at least a 256Mi limit; increase it for more threads or for operator versions that reserve some of the limit. The scheduler's memory request does not set this floor. If your tooling also feeds the memory value to the snapshot volume request, pin the snapshot PVC at its own size, as above. Losing the store resets the current counters.

**Failure behaviour.** `failureMode: FailOpen`: a limiter or counter-store outage leaves chats working and usage still recorded to ClickHouse, with budgets unenforced until it recovers. Use `FailClosed` only if you accept that a limiter outage stops all model calls.

**Verifying.** Set a tiny override for a test user, drive a model chat until it passes the limit, and expect the chat error "budget reached" (the response body `budget_reached`). Then check `kubectl logs` of the limiter for the descriptor key and confirm a service-account-token call is not counted.

### 6.7 Tracing to ClickHouse

AgentGateway, the harness api and worker, and (optionally) the agents export OpenTelemetry traces to a collector that writes `telemetry.otel_traces` in ClickHouse. The usage reports read it ([section 10](#10-usage-clickhouse)).

Gateway side, a Gateway-wide policy. If the collector Service is in another namespace, create a `ReferenceGrant` there allowing `AgentgatewayPolicy` from `gateway-ns` to reference the collector Service (adapt the grant in [9.3](#93-user-mode-with-the-users-own-upstream-key-the-credential-store)):

```yaml
apiVersion: agentgateway.dev/v1alpha1
kind: AgentgatewayPolicy
metadata: { name: agentgateway-tracing }
spec:
  targetRefs: [{ group: gateway.networking.k8s.io, kind: Gateway, name: agentgateway }]
  frontend:
    tracing:
      backendRef: { name: telemetry-collector, namespace: monitoring, port: 4318 }
      protocol: HTTP
      randomSampling: "0.1"                 # only for requests WITHOUT trace context (see Sampling)
      # clientSampling defaults to true: requests that carry a traceparent follow the parent's sampled flag
      resources:
        - { name: service.name, expression: '"agentgateway"' }     # the usage views match this name
      attributes:
        remove: [url.query, client.address, jwt.sub, mcp.session.id, mcp.resource.uri, mcp.error.message, error]
```

- The service name must be exactly `agentgateway`; the gateway span with `gen_ai.*` token counts is what usage counts.
- **Sampling.** Harness traffic must arrive at the gateway **with a sampled parent trace context**; that is the requirement, not the ratio. The gateway's `randomSampling` applies only to requests that arrive *without* trace context. With `clientSampling` at its default (`true`), a request that carries a `traceparent` is sampled according to the parent's sampled flag. The harness api and worker use a parent-based always-on sampler, and Kagent agent runtimes propagate the harness trace, so every harness chat and agent call is traced and attributed whatever `randomSampling` is (a live check found no unattributed harness calls at `"0.1"`). `randomSampling` therefore only governs other traffic, such as CLI clients calling the gateway directly, which usage treats as unattributed anyway. Do not set `clientSampling: false`, and do not replace the harness sampler. Verify with the attribution query in [section 10](#10-usage-clickhouse).
- The `remove` list keeps user ids, query strings and MCP session ids out of stored spans.

Collector side (OpenTelemetry Collector, contrib distribution): an OTLP/HTTP receiver on 4318, a redaction step and the ClickHouse exporter (database `telemetry`, `create_schema: true`, `ttl: 168h`):

```yaml
processors:
  memory_limiter:
    check_interval: 1s
    limit_mib: 256
  transform/redact:
    error_mode: propagate
    trace_statements:
      - context: span
        statements:
          - replace_pattern(span.attributes["http.path"], "[?].*$", "") where IsString(span.attributes["http.path"])
          - delete_matching_keys(span.attributes, "^gen_ai\\.(input\\.messages|output\\.messages|system_instructions|tool\\.call\\.arguments|tool\\.call\\.result)$")
receivers:
  otlp:
    protocols:
      http: { endpoint: "0.0.0.0:4318" }
exporters:
  clickhouse:
    endpoint: tcp://clickhouse.monitoring.svc:9000
    database: telemetry
    username: otel
    password: ${env:CLICKHOUSE_PASSWORD}
    create_schema: true
    ttl: 168h
service:
  pipelines:
    traces: { receivers: [otlp], processors: [memory_limiter, transform/redact], exporters: [clickhouse] }
```

The collector's ClickHouse user needs `CREATE DATABASE, CREATE TABLE, CREATE VIEW, INSERT, SHOW COLUMNS` on `telemetry.*`. The harness's own spans carry user, chat, agent and model as attributes (`harness.owner_id`, `harness.chat_id`, `harness.agent`, `harness.model`) but never message bodies. The redaction step is defence in depth for agent runtimes that attach prompts to spans.

### 6.8 Speech routes

The harness calls an **OpenAI-compatible audio API** on AgentGateway: `POST /v1/audio/transcriptions` (multipart) and `POST /v1/audio/speech`. One server can provide both: [Speaches](https://github.com/speaches-ai/speaches) serves faster-whisper speech-to-text and Kokoro text-to-speech on the same port. The audio gateway base URL is separate from the LLM and A2A ones (`HARNESS_GATEWAY_AUDIO_URL`, [section 13](#13-voice)), and the harness discovers the installed models and voices from `GET /v1/models`, so keep that path routed together with `/v1/audio`.

Shape used in the homelab: a dedicated gateway listener (`audio`) with one `HTTPRoute` for `PathPrefix /v1/audio` and `Exact /v1/models` to an `AgentgatewayBackend` for the speech server, whose policy injects the upstream key (`backend.auth.secretRef`), published on its own hostname, for example `https://audio-gw.example.com`. The harness sends the signed-in user's access token, so the Gateway-wide JWT policy (`jwtAuthentication`, audience `agentgateway`) must cover that listener: a policy whose `targetRef` is the Gateway (no `sectionName`) does. Check it:

```sh
curl -s -o /dev/null -w '%{http_code}\n' https://audio-gw.example.com/v1/models                        # 401 without a token
curl -s -o /dev/null -w '%{http_code}\n' -H "Authorization: Bearer $TOKEN" https://audio-gw.example.com/v1/models   # 200
```

Authorization beyond "any valid user token" is optional, and in the homelab today it is not applied: the Gateway-wide JWT policy is the only gate on the `audio` listener, so **any signed-in user can use speech**. [`examples/agentgateway/speech/`](../examples/agentgateway/speech/) shows a stricter variant (on the `a2a` listener) that requires the realm roles `audio.transcribe` and `audio.speak` per path; it is not applied to the audio routes. If voice should be limited to specific users, apply such a policy to the audio listener or backend in home-ops and grant those roles through groups — a possible follow-up, not a requirement. The harness adds no role check of its own: it forwards the user's token and surfaces the gateway's answer (a 403 becomes `NOT_ALLOWED` in the UI). Keep the request timeout at the gateway long enough for inference (the harness waits up to five minutes). Passthrough audio routes do not emit LLM token counts, so speech does not use chat token budgets and does not appear in the Usage tab. When the gateway answers 429, the harness tells a budget denial from upstream throttling with the same classification as chat.


---

## 7. Kagent agents and teams

The harness lists and chats with Kagent `Agent`s. This guide covers what the harness needs from Kagent; for everything else, use Kagent's documentation. Everything described is **Kagent 1.0.x, API `api.kagent.dev/v1alpha3`**, with agents running in the Substrate sandbox runtime (`Harness` + `WorkerPool` objects).

### 7.1 Install and wire-up

1. Install Kagent into its namespace (the controller serves A2A on 8083). Agents live in `HARNESS_AGENT_NAMESPACES` (default `ai-agents`); the controller must watch that namespace.
2. Agents in this guide run in the **Substrate** sandbox runtime (`WorkerPool` and `Harness` objects, gVisor): install it with Kagent. The generic agent needs it too, since a Kagent BYO `Harness` is a Substrate workload.
3. Run Kagent in its default `insecure` auth mode. The controller does not distinguish users; the harness backend enforces chat ownership and the gateway enforces roles.
4. Add the NetworkPolicy and the A2A objects of [6.3](#63-a2a-routes-to-kagent).
5. Decide the push-callback option ([7.6](#76-push-callbacks)).

### 7.2 An agent, in short

An agent is a bundle of objects, one flat directory in the gitops repository ([7.7](#77-agents-and-teams-from-git)):

| Object | Purpose |
| --- | --- |
| `Agent` (`api.kagent.dev/v1alpha3`) | The agent: description (published in its card), model, system prompt, tools. Annotation `harness.mirceanton.com/kind: agent`. |
| `ModelConfig` | Provider `OpenAI`, `openAI.baseUrl: https://llm-gw.example.com/v1`, the model alias, and either an `apiKeySecret` (the agent's own service-account token) or `tokenPassthrough: true` (7.3). |
| `RemoteMCPServer`s | One per gateway MCP server it uses: `url: https://mcp-gw.example.com/mcp/<target>`, `headersFrom` the agent's token (agent mode) or `tokenPassthrough: true` (user mode). Tools that need approval sit in a **separate** `mcp` binding with `requireApproval: true`. |
| prompt `ConfigMap` | The system prompt. |
| `WorkerPool`, `Harness`, worker `ServiceAccount` | The sandbox runtime. |
| credential-provider `Role` + `RoleBinding` | Lets the sandbox's credential provider read the agent's token Secret. |
| Keycloak client, role mappings, token generator and `ExternalSecret` | The agent's identity ([5.5](#55-service-account-clients-for-agents-token-refresh-and-the-fresh-install-race)). |

On a fresh environment the New agent form is usually off because of the compiled defaults in [7.7](#77-agents-and-teams-from-git). Adapt `gitops/templates/` or a rendered example: from the `gitops/` directory, run `go run ./cmd/render -kind agent -in examples/inputs/agent-media.json -out ./rendered-agent`. Change the generated namespaces, gateway URLs, worker and snapshot settings, and prompts to match your deployment. For an agent with no tools, remove the MCP objects, `tools` bindings and service-account token wiring; with model token passthrough it only needs the user's token and model role.

### 7.3 Model configs and token passthrough

Set `ModelConfig.spec.tokenPassthrough: true` for agents and teams that users chat with. The caller's bearer token, forwarded by the controller to the runtime, is then the model API key: every model call (lead and members of a team) carries the **initiating user's** `sub`, so budgets and usage follow the user, and the agent holds no model credential. The token goes only to the gateway, so a ModelConfig with passthrough must point every `baseUrl` at a gateway host (the repository CI rejects anything else). The A2A backend policy must have `backend.auth.passthrough` (6.3) or the token never reaches Kagent. A model chat's `Authorization` is the user's login token; the Kagent UI has no user token and is not supported for chatting with agents.

An agent that must run unattended or with its own identity (no user) keeps an `apiKeySecret` with its service-account token instead. A limiter without the `sid` exemption in [6.6](#66-per-user-token-budgets) would key those calls by the service account. Usage attribution is separate: it uses the trace from the harness to identify the chat owner.

### 7.4 Teams

A team is a lead `Agent` with members bound as native `subAgent` tools, one level deep (members are always specialized agents, never teams). Each member is an `AgentTemplate` compiled into the lead's runtime that keeps the member's own `ModelConfig`, prompt, tool allowlist, approval flags and `RemoteMCPServer`s. The lead holds no identity of its own. On Kagent 1.0.2 a `subAgent` is a **handoff** (`transfer_to_agent`): the lead passes the conversation to one member, who answers the user directly and may hand back. A lead cannot run members in parallel or merge their answers (that needs `isolation: Session`, Kagent 1.1). Approval pauses from a member surface on the lead's task and are answered there; controller-MCP `invoke_agent` delegation does **not** propagate approvals and must not be used for approval-gated members.

### 7.5 Teams and the one-credential-per-origin constraint

Kagent 1.0.2 compiles the member templates into the lead's runtime and canonicalizes **egress credentials per (origin, header)**. Four members that each present their own service-account token to the same `mcp-gw` origin conflict, and the team never becomes `Ready` (`Compatible=False`). Two consequences:

- **Teams share one MCP identity.** Give the team a single service-account client (`kagent-<team>-team`) whose roles are the **union** of every member's tool roles, and make every member bind team-scoped copies of the `RemoteMCPServer`s that all use that one token. The standalone agents keep their own clients.
- **What that costs.** MCP-side authorization and logging inside the team are team-level: the gateway sees `kagent-<team>-team`, not the member. A member could in principle call a tool another member owns. Per-member tool allowlists and `requireApproval` flags remain enforced **agent-side** by each template's own bindings. Model calls are unaffected (they still carry the user). Revisit when Kagent relaxes the canonicalization (1.1).
- The same rule bites differently for a **single agent**: a `tokenPassthrough` `RemoteMCPServer` and a static-header one on the same origin are rejected (`destination … mixes tokenPassthrough with clients that do not use it`). If an agent uses any user-mode server, every MCP server on that origin must also use `tokenPassthrough: true`, including agent-mode ones (the user token is then what the gateway authorizes against, so the user needs `mcp.<target>` roles for them too).

### 7.6 Push callbacks

Long runs register a push webhook so Kagent wakes the harness on `input-required` and terminal states even with no open stream. Kagent's constraints (all observed): the callback URL must be absolute https (`push.allowHttp: false` by default); a `token` field is rejected, so the harness puts an unguessable token in the **path** (`/api/a2a/push/{token}`) and callbacks carry no `Authorization`; private IPs are accepted at registration but **checked at send time** (`push.allowPrivateNetworks: false` by default). If your app's hostname resolves to a private address (a LAN ingress), Kagent rejects the callback at send time. Options:

| Option | Change | Trade-off |
| --- | --- | --- |
| A (recommended) | Kagent Helm values `config.push.allowPrivateNetworks: true`; keep https. `HARNESS_A2A_PUSH_BASE_URL=https://harness.example.com`. | One boolean; callbacks stay https through your ingress. |
| B | Publish the webhook on a public name. | More exposure for one endpoint. |
| C | `config.push.allowHttp: true` and `allowPrivateNetworks: true`, `HARNESS_A2A_PUSH_BASE_URL=http://harness-api.<ns>.svc:8080`, and admit the Kagent controller pods in the harness NetworkPolicy. | Plaintext in-cluster. |
| none | Unset `HARNESS_A2A_PUSH_BASE_URL`. | Runs still finish. The worker's sweeper reconciles every `HARNESS_A2A_RECONCILE_INTERVAL` (5 m), so approval and terminal wake-ups lag by up to that. |

If push is on and a run takes minutes: a controller log line mentioning a private network means option A was not applied.

### 7.7 Agents and teams from Git

Agent definitions change **only** through Git. The harness never writes to the cluster for this.

- **Repository.** A gitops repository of your own (private is fine) that Flux (or Argo CD) applies. One Kustomization for the whole repository applies plain CRDs together; there is no per-agent Kustomization. Layout:

  ```
  kustomization.yaml            # root: lists ./agents and ./teams
  agents/kustomization.yaml     # aggregator, one line per agent: maintained by the app
  agents/<name>/                # flat: kustomization.yaml, identity.yaml, runtime.yaml, agent.yaml,
                                #       credential-access.yaml, prompt.configmap.yaml
  teams/kustomization.yaml
  teams/<name>/                 # same, without identity.yaml, plus members.yaml (AgentTemplates)
  ```

  Details and the CI checker are in [`gitops/README.md`](../gitops/README.md). Identity and token objects are `prune: disabled`, so deleting an agent's directory leaves its Keycloak client and token objects behind; remove those explicitly for a full cleanup.
- **What the generated bundles require in the cluster.** Each bundle uses: the Kagent CRDs (`api.kagent.dev/v1alpha3`); the **Substrate** sandbox runtime (`ate.dev/v1` `WorkerPool` with a `gvisor-default` sandbox class and its credential provider, whose service account lives in `substrate-system`); **External Secrets** with the `Password` and `Webhook` generators (client secret and token refresh, 5.5); and the **hostzero Keycloak operator** (`KeycloakClient`, `KeycloakRoleMapping`, `KeycloakProtocolMapper`, bound to a `ClusterKeycloakRealm`). If you use a different mechanism for any of these, hand-write the agents (7.2) and leave `HARNESS_GITOPS_REPO` unset: the forms then stay off and listing keeps working.
- **The template values are compiled into the backend. They are not configurable by environment variable.** The renderer uses [`render.DefaultConfig()`](../gitops/render/input.go), which contains the reference deployment's namespaces, Keycloak realm and token endpoint, model and MCP gateway URLs, worker image, snapshot location and default model. **A deployment whose settings differ cannot use the New agent / New team forms as shipped ([#84](https://github.com/mirceanton/a2a-harness/issues/84)):** the previews and PRs would point at hosts and objects that do not exist in your cluster. Until those values become settings, build the backend image from a fork with `DefaultConfig()` edited, or adapt the rendered bundle by hand as in [7.2](#72-an-agent-in-short). The agent catalog, chats and approvals work independently of the forms.
- **CI.** Run the reusable workflow `.github/workflows/gitops-validate.yml@main` of this repository on every PR: it validates against the Kagent CRD schemas and checks that members exist and are not teams, that MCP servers and credential references exist, and that a passthrough `ModelConfig` points only at gateway hosts.
- **GitHub App.** Create a GitHub App with *Repository permissions*: Contents read/write, Pull requests read/write, Metadata read. Install it on the gitops repository. Set `HARNESS_GITOPS_REPO`, `HARNESS_GITHUB_APP_ID`, optionally `HARNESS_GITHUB_APP_INSTALLATION_ID`, and mount the PEM (3.7). The app can write only `agents/<name>/`, `teams/<name>/` and the two aggregator files; the backend enforces that before the first API request, because GitHub Apps cannot be limited by path. Add a repository CI check as defence in depth and keep branch protection on the base branch so nothing merges unreviewed.
- **Who may do what.** Any signed-in user can create. Edit and delete are for admins and only for agents the app created (label `app.kubernetes.io/part-of: harness`); hand-written agents stay Git-only.
- **Status.** The PR card follows the change from `pr_open` to `merged` to `ready` (the Agent is `Ready=True` with a current `observedGeneration`) or `failed` after 30 minutes. A `merged` change that stays not-ready usually means the fresh-install token race (5.5) or a missing reference; the card shows the Agent's `ResolvedRefs` message.
- **Known gaps.** The template defaults above are not settings ([#84](https://github.com/mirceanton/a2a-harness/issues/84), related to [#53](https://github.com/mirceanton/a2a-harness/issues/53)); a team lead's extra instructions cannot be read back from Git; one credential reference per agent; the first token needs the one-time re-sync (5.5).

---

## 8. The generic chat agent

Model chats run on one Kagent BYO agent (Google ADK, Python) that builds the model client and MCP toolsets for each message and calls the gateway **as the signed-in user**. Its contract with the backend, error codes and attachment handling are in [`agents/generic/README.md`](../agents/generic/README.md). Manifests: [`examples/agentgateway/generic-agent/`](../examples/agentgateway/generic-agent/) (copy it into your agents namespace and adapt).

**How it holds identity.** For each turn the agent takes the user's bearer token from the A2A request, checks it carries no `act` claim, and exchanges it at Keycloak (RFC 8693) as its own confidential client `harness-generic-agent` with `audience=agentgateway`. The exchanged token (`sub` = user, `azp` = agent, `act.sub` = agent) is sent on every model and MCP call of the turn, so the gateway authorizes the user's roles and budgets count against the user. The client secret is **not** in the pod: a Kagent `Harness` accepts only literal env values, so the agent sends `Authorization: Basic kagent-credential-injected` to the token endpoint and the sandbox's **egress gateway** replaces the placeholder with the real credential from a Secret.

**What to create** (all in the agents namespace unless noted):

1. **Keycloak** ([5.3](#53-clients)): client `harness-generic-agent` with exchange enabled, the `act` mapper, a generated secret; the audience mapper on the `harness` login client; realm role `agent.<ns>.generic-agent` mapped to the groups that may use model chats. Apply this first and wait until the client is ready.
2. **Secret** `harness-generic-agent-oidc` with `client-id`, `client-secret` from Keycloak and `basic` (= `printf '%s:%s' harness-generic-agent "$CLIENT_SECRET" | openssl base64 -A`). With a manually created Keycloak client and Secret, skip `keycloak.yaml` in the reference kustomization; it is for the hostzero and External Secrets operators.
3. **`EgressPolicy` and credential-provider RBAC** for the sandbox ([`egress-policy.yaml`](../examples/agentgateway/generic-agent/egress-policy.yaml)): allow the Keycloak origin (injecting the `basic` credential on token requests), the `llm-gw` and `mcp-gw` origins, **and your S3 origin with no credential** if using attachments. Update the RoleBinding subject to the Substrate credential provider's service account and namespace, so it can read the Secret. Without the S3 origin, fetching presigned attachments fails.
4. **Worker `ServiceAccount`, `WorkerPool`, `Harness` and `Agent`** from [`kagent.yaml`](../examples/agentgateway/generic-agent/kagent.yaml). The WorkerPool and Harness in the reference are named `harness-generic-agent`; the Agent is `generic-agent` and its `harnessRef` points to the Harness. Replace the image digest (find it with `docker buildx imagetools inspect ghcr.io/mirceanton/a2a-harness/generic-agent:<tag>`; use the top-level digest), worker image and sandbox class as needed, and set `snapshotPolicy.location` to the snapshot storage configured for your Substrate install. Set the env of [3.14](#314-the-generic-agents-variables), for example `GENERIC_AGENT_ALLOWED_MODELS=example-model` for the first model. `GENERIC_AGENT_MCP_BASE_URL` is still required with no MCP servers. Keep the hide-from-catalog label and annotation. Check `kubectl get agent generic-agent -n ai-agents -o yaml` for `Ready=True` and `EgressPoliciesApplied=True`.
5. **Roles for what the agent calls.** The exchanged token carries the user's roles, so the gateway's normal checks apply: `model.<alias>` for each model in `HARNESS_GENERIC_MODELS`, `mcp.<server>` / `tool.<server>.<tool>` for each MCP server. Map them to the right groups.
6. **Gateway policy.** The generic agent needs no additional A2A route; the existing route handles `agent.<ns>.generic-agent` when the harness calls it. Do **not** require `azp == "harness"` on model or MCP routes: calls from the generic agent have `azp` = `act.sub` = `harness-generic-agent`. If you enable the optional on-behalf-of policy for a server the generic agent calls, include `harness-generic-agent`.
7. **The same allowlists in the backend and the agent** (3.5).

**Token life.** Set the `harness` client's lifespan as in [5.1](#51-realm-settings) and the `harness-generic-agent` client's lifespan as in [5.3](#53-clients). A token that expires mid-turn is shown as "session expired, send again".

---

## 9. MCP servers and credential modes

Every MCP server declares in Git which identity it runs as. The backend infers connected-app `user` mode from `extAuth` and static `agent` mode from `secretRef`; a passthrough-only policy has no inferred credential mode. `HARNESS_GENERIC_MCP_SERVERS` also accepts `credentialMode` for the model-chat picker.

| Mode | Who the server sees | Use for | Gateway policy has |
| --- | --- | --- | --- |
| **agent** (bot / service account) | The agent or a bot with one shared credential | Search APIs, clocks, read-only tools, anything with a team credential | `backend.auth.secretRef` |
| **caller-token passthrough** | The user, with the user's own **Keycloak** token | A server that trusts your Keycloak (verifies the JWT itself) | `backend.auth.passthrough: {}` |
| **user, per-user upstream key** | The user, with the user's **own key at the upstream app** | Apps with their own accounts: GitHub, Firefly III, Navidrome | `backend.extAuth.http` to the credential hook |

All three also authorize on the user's roles: `mcp.<target>` (all tools) or `tool.<target>.<tool>` (one).

### 9.1 Agent mode: a bot or service-account credential

1. Deploy the MCP server (anything that speaks streamable HTTP MCP).
2. Store its credential in a Secret in the gateway namespace (`example-agent-mcp-secret`, key `api_key`).
3. Apply an `AgentgatewayBackend` (`mcp.targets[].name` is the `<target>` of the role names, `prefixMode: Always`), an `HTTPRoute` on the `mcp` listener (`/mcp/<target>`) and a policy with `backend.auth.secretRef` plus `backend.mcp.authorization` matching `mcp.<target>` or `tool.<target>.<tool>`. Template: [`mcp/agent-credential.yaml`](../examples/agentgateway/mcp/agent-credential.yaml).
4. Create the Keycloak roles and map them to the groups that may use it.
5. Offer it to model chats: add `{"id":"<target>","name":"…","credentialMode":"agent"}` to `HARNESS_GENERIC_MCP_SERVERS` and the target to `GENERIC_AGENT_ALLOWED_MCP_SERVERS`.
6. Offer it to a Kagent agent: a `RemoteMCPServer` for `https://mcp-gw.example.com/mcp/<target>`. Mind the same-origin rule in [7.5](#75-teams-and-the-one-credential-per-origin-constraint).

### 9.2 Caller-token passthrough

Follow 9.1, skipping the Secret and replacing `secretRef` with `backend.auth.passthrough: {}`. The server receives the caller's validated Keycloak token; use this for servers that verify that token themselves. Omit `credentialMode` in the picker configuration and do not add a connected-app catalog entry. For a Kagent agent, use a passthrough `RemoteMCPServer` as in 9.3.

### 9.3 User mode with the user's own upstream key (the credential store)

Each user connects their own account on **Profile → Connected apps**. The harness stores the token encrypted and, on every MCP request of a user-mode server, the gateway asks the harness credential hook for it and puts it on the call. The user's Keycloak JWT never reaches the server, and no agent ever holds a user's upstream token.

**One-time setup**

1. `HARNESS_CREDENTIALS_KEY` (api and worker) and `HARNESS_EXTAUTH_SECRET` (api): [3.8](#38-credential-store-and-connected-apps), secrets in [4.2](#42-secrets-to-create-first).
2. The hook's Service `harness-credentials` (port 8082, selecting the **api** pods only) and a NetworkPolicy admitting only the gateway pods ([values](#41-valuesyaml) and [`mcp/credential-service.yaml`](../examples/agentgateway/mcp/credential-service.yaml)).
3. A `ReferenceGrant` in the harness namespace letting each namespace that holds a user-mode policy reference that Service ([`mcp/referencegrant-credentials.yaml`](../examples/agentgateway/mcp/referencegrant-credentials.yaml)). Add a `from` entry for every such namespace.
4. The connected-apps catalog (9.4).
5. For each OAuth app, its client id and secret as `HARNESS_CONNECTED_APP_<ID>_CLIENT_ID` / `…_CLIENT_SECRET`, and the redirect URI `https://harness.example.com/api/connected-apps/oauth/callback` registered at the provider.

**Per server** ([`mcp/user-credential.yaml`](../examples/agentgateway/mcp/user-credential.yaml))

1. The backend, route and policy as in agent mode, but with `backend.extAuth` instead of `secretRef`:
   - `backendRef` the `harness-credentials` Service on 8082, `failureMode: FailClosed` (**never** `FailOpen`: the call would reach the server with no user credential);
   - `cache: { key: ['jwt.sub'], ttl: 'duration(extauthz.cache_ttl)' }` with `responseMetadata.cache_ttl` read from the hook's `x-cache-ttl`;
   - `http.path: '"/check/<target>"'` (the target name, which must equal the catalog's `mcpServers` entry);
   - `addRequestHeaders`: `x-secret` (= the shared secret, injected by your tooling, never committed in clear), `x-sub: jwt.sub`, `x-azp`, `x-act`, `x-mcp-method`, `x-mcp-tool`;
   - `allowedRequestHeaders: []`, `allowedResponseHeaders: [authorization]`.
2. The server must accept the token as its `Authorization` header (a Bearer, or the scheme set in the catalog entry).
3. Optionally the on-behalf-of rule ([6.5](#65-mcp-gateway-and-credential-passthrough)) so only listed agents, not a bare user token, may call it.
4. Roles `mcp.<target>`, a catalog entry whose `mcpServers` lists `<target>`, and `{"id":"<target>","credentialMode":"user",…}` in `HARNESS_GENERIC_MCP_SERVERS` (plus the agent allowlist).

**Behaviour users see.** Not connected, or the token expired: the hook answers `403` with `x-harness-error: not_connected` and a JSON body naming the server and the connect URL; the chat shows a Connect prompt that opens Connected apps. Before sending a turn the backend checks the user is connected to every app the target agent or the selected servers act through; if not, the user's message is stored and the prompt offers Retry, so the agent never sees a bare `Forbidden`. An upstream `401` marks the connection **Expired** (the user reconnects). A removed token keeps working for up to the grant TTL (about 30 s) because the gateway caches grants.

**Kagent agents on user-mode servers** use `RemoteMCPServer.spec.tokenPassthrough: true` with the label `kagent.dev/discovery: disabled` (the controller has no caller token to discover with). The runtime forwards the user's Keycloak token to the gateway, the gateway's hook swaps it for the user's own upstream key. This needs the Go Kagent runtime (`Harness` with `kagent: {}`) and the same-origin rule of 7.5. The per-tool `tool.<target>.*` roles of the **agent's** service account stop applying to that server (the user's roles do), so use a route-level tool allowlist where you want to restrict tools.

### 9.4 The connected-apps catalog

Mounted from a ConfigMap, referenced by `HARNESS_CONNECTED_APPS_FILE` on api **and** worker. Strict: unknown keys, duplicate ids, a server listed under two apps, and non-http(s) URLs are startup errors. Client ids and secrets never go in this file.

```yaml
apps:
  - id: firefly                    # [a-z0-9-], max 40 chars; stored with every connection
    name: Firefly III
    description: Your budgets, bills and transactions
    credentialType: TOKEN          # TOKEN (the user pastes a token) or OAUTH (a Connect button)
    mcpServers: [firefly-user]     # user-mode MCP targets this app serves; one server, one app
    authScheme: Bearer             # optional, default Bearer: the Authorization scheme injected
    test:                          # the request that proves a token works
      url: https://firefly.example.com/api/v1/about/user
      # accountField: login        # top-level string field of the JSON reply shown as the account name
      # scopesHeader: X-OAuth-Scopes
      # headers: { Accept: application/json }
  - id: navidrome
    name: Navidrome
    description: >-
      Your music library and playlists. To get a key: in Navidrome open Settings, then Players,
      create a player and copy its API key.
    credentialType: TOKEN
    mcpServers: [subsonic-user]
    test: { url: http://subsonic-mcp.example-mcp.svc:8080/whoami, accountField: username }
  - id: github
    name: GitHub
    credentialType: OAUTH
    mcpServers: [github-user]
    oauth:
      authorizeURL: https://github.com/login/oauth/authorize
      tokenURL: https://github.com/login/oauth/access_token
      pkce: true                   # S256
      # scopes: [repo, read:org]   # OAuth Apps only; a GitHub App ignores scopes (its permissions apply)
    test: { url: https://api.github.com/user, accountField: login, scopesHeader: X-OAuth-Scopes }
```

- **OAuth** (GitHub): create a GitHub App (or OAuth App), register `https://harness.example.com/api/connected-apps/oauth/callback`, enable *Expire user authorization tokens* (an access token then lasts 8 h with a rotating refresh token valid 6 months; the store refreshes a minute before expiry and marks the app Expired if the provider refuses). Do not switch an **existing** GitHub MCP route to user mode: that changes who the server acts as for every caller. Add a second route (`/mcp/github-user`, target `github-user`, role `mcp.github-user`) on the same server instead ([`mcp/user-credential-github.yaml`](../examples/agentgateway/mcp/user-credential-github.yaml)).
- **Paste a token** (Firefly III personal access token, Navidrome player API key): the app's `test.url` must answer 2xx to a valid token and 401 to a bad one. An MCP server that only runs with one fixed account (Navidrome's own MCP server does) cannot be used per user; put a small adapter in front that takes the user's key from the `Authorization` header and forwards it to the app (the Navidrome example in the reference deployment does).
- Tokens are write-only: you can replace a token but never read it back; no API response, log, trace attribute or job argument contains one. Removing a connection deletes the credential.
- Startup logs a warning for each mismatch between the catalog and the gateway's credential modes (a catalog server that does not exist or is not in user mode; a user-mode server no app serves).

### 9.5 Roles checklist when adding a server

For `<target>`: backend, route and policy applied and `Accepted`/`Attached` (`kubectl get agentgatewaypolicy -A`); realm roles `mcp.<target>` (or `tool.<target>.<tool>`) created and mapped to groups; for agent clients that use their own token, role mappings on their service-account clients; for model chats, the entry in both allowlists; for credential-hook servers, the catalog entry. Check as a user: the server appears in the composer picker and a tool call succeeds. With the credential hook, an unconnected user should get the Connect prompt.

### 9.6 The harness MCP endpoint

The harness serves its own management surface as an MCP server (S9, [`docs/spikes/s9.md`](spikes/s9.md)): models, agents, teams, MCP servers, access, usage, an embedded knowledge base, agent/team changes through the GitOps preview→open flow, and the calling user's automations. It runs in **caller-token passthrough** mode (9.2) on its own listener of the API pods, so every call acts as the calling user with exactly that user's permissions. Approving tool approvals and merging PRs are deliberately not exposed.

**Setup**

1. Set `HARNESS_MCP_ADDRESS=:8083` on the api ([3.15](#315-the-platform-management-mcp-endpoint)) and expose the port: the `harness-mcp` Service and NetworkPolicy in [`mcp/harness-service.yaml`](../examples/agentgateway/mcp/harness-service.yaml) (the credential-hook pattern; the public route cannot reach it).
2. Apply the backend, route and policy in [`mcp/harness-mcp.yaml`](../examples/agentgateway/mcp/harness-mcp.yaml): route `/mcp/harness` on the mcp listener, target `harness`, `backend.auth.passthrough: {}`, authorization on `mcp.harness` / `tool.harness.<tool>` realm roles. No Secret, no hook, no connected-app entry.
3. Roles: the example creates `mcp.harness` (every tool) and the six read-only `tool.harness.*` roles. The reference maps `mcp.harness` to the AI user group: agent changes still need `harness-admin` server-side and automations are owner-scoped, so the full surface is safe for ordinary users. For a read-only tier, grant only the `tool.harness.*` roles instead. The gateway hides tools the user has no role for from `tools/list`.
4. External MCP clients (OpenCode, CLI, ...) follow the S7 F2 recipe: the CLI client needs `standardFlowEnabled`, PKCE S256 and redirectUris. Client-visible tool names are prefixed `harness_`.
5. The dedicated assistant (`agents/helmsman/` in the agents repository, firefly template): a **fully passthrough** Kagent bundle — the model and every `RemoteMCPServer` (`harness`, `utils`, `exa`) use `tokenPassthrough: true` with `kagent.dev/discovery: disabled`, so it holds **no service account or token of its own** (a service-account subject could not call the endpoint anyway — it has not signed in). The **calling user** needs `mcp.harness` (plus `mcp.utils` / `mcp.exa` and the model role). Mind the same-origin rule (7.5). Being app-managed (`part-of: harness`), it can propose edits to itself — admin-reviewed; but the renderer currently emits static-header MCP bundles, so self-edits must be hand-adapted to keep passthrough (see the spike).

**Behaviour.** Subjects that never signed in to the web app are refused ("sign in once first"). MCP tool calls are not model calls and cost nothing; automation runs they start meter against the owner as usual, and a test run needs the owner's live web session for the gateway token.

---

## 10. Usage: ClickHouse

The Profile's Usage tab (totals, activity grid, by model, by agent, most used agent, source split and by client) and the price table read ClickHouse. The app counts nothing itself.

**How it works.** The harness api/worker open a `harness.a2a` span for each call of a chat, carrying the owner, chat and dispatch kind (chat or automation). AgentGateway records a span for every model call with the token counts. Two materialized views in the `harness_usage` database copy just those fields out of `telemetry.otel_traces`, a view joins them by trace id and a refreshable materialized view rolls them up by UTC day, user, model and agent every 5 minutes. A model call counts for the user who started the chat and the chat's team, however deep the delegation. Calls from other clients (OpenCode, the CLI client, ...) are attributed by the gateway span's validated `jwt.sub` instead, mapped to the owner through a table the API writes from the signed-in session; trace-owned calls are excluded from that path, so nothing counts twice. Only successful (`2xx`) gateway model calls count. Usage begins at instrumentation: older traces cannot be assigned to chat owners.

**Gateway dependency for other clients.** The live tracing policy removes `jwt.sub` from spans and emits no client (`azp`) attribute, so other-client usage stays unattributed until the gateway owner keeps `jwt.sub` and adds `jwt.azp` (reference: [`examples/agentgateway/observability/tracing-usage.yaml`](../examples/agentgateway/observability/tracing-usage.yaml), a home-ops change). The harness side is ready either way: without the attributes the report simply shows harness traffic only. Budget-exempt (`llm.unmetered`) users are reported like everyone else; the exemption only drops the limiter descriptors.

**Set it up**

1. Run ClickHouse (a single node is fine; the example uses the Altinity operator) and the OpenTelemetry collector that creates `telemetry.otel_traces` ([6.7](#67-tracing-to-clickhouse)).
2. Create the user and its password and give it **exactly** these grants (the API creates the database, tables and views itself):

   ```sql
   CREATE USER harness_usage IDENTIFIED BY '<password>';          -- or your operator's equivalent
   GRANT SELECT, INSERT, CREATE DATABASE, CREATE TABLE, CREATE VIEW, DROP TABLE ON harness_usage.* TO harness_usage;
   GRANT SELECT ON telemetry.otel_traces TO harness_usage;
   ```

   With the Altinity operator these are `users/harness_usage/grants/query` entries and `harness_usage/password` from a Secret (hot-reloadable), plus `networks/ip` limited to your pod CIDR. Restrict the user to that network.
3. Put the password in the Secret `harness-clickhouse` and set `HARNESS_CLICKHOUSE_URL` (HTTP, port 8123), `HARNESS_CLICKHOUSE_USER`, `HARNESS_CLICKHOUSE_PASSWORD` on the **api** (the worker needs none), and `OTEL_SERVICE_NAME` exactly `harness-api` / `harness-worker` (the capture view filters on those names, and on the gateway span's service name `agentgateway`).
4. Optionally set the price table in `HARNESS_CONFIG` ([3.11](#311-the-yaml-config-file)).

**Lazy migration.** The api applies the embedded SQL in [`backend/clickhouse/`](../backend/clickhouse/) on the **first usage request**, not at start, when ClickHouse is configured and automatic migrations are enabled (the same `HARNESS_AUTO_MIGRATE` as Postgres). If ClickHouse is down, or `telemetry.otel_traces` does not exist yet (the collector creates it on its first export), that request answers "unavailable" and the next one retries. A slow or absent ClickHouse never stops the API from starting. The statements are idempotent; new schema changes arrive as new numbered files.

**Check attribution** (should stay near zero once the gateway keeps `jwt.sub` on spans; calls with a subject but no owner mapping — service accounts, users who never opened Usage — are expected):

```sql
SELECT toDate(called_at) AS day, count() AS unattributed
FROM harness_usage.model_calls FINAL
WHERE trace_id NOT IN (SELECT trace_id FROM harness_usage.trace_owners)
  AND (trace_id, span_id) NOT IN (SELECT trace_id, span_id FROM harness_usage.call_subjects)
  AND called_at < now() - INTERVAL 10 MINUTE
GROUP BY day ORDER BY day DESC
```

If it is large, an agent runtime is dropping the `traceparent` it receives, or the gateway ignores the incoming trace context (`clientSampling: false`, see [6.7](#67-tracing-to-clickhouse)). **Retention** is in [section 14](#14-backups-and-retention).

---

## 11. Branding

The app's name, icon and styles are deployment config, served by the backend (the frontend image is the same everywhere), so a change needs **no restart and no rebuild**. Admin-only by construction: only whoever can edit the ConfigMap changes it.

Mount a folder at `HARNESS_BRANDING_DIR` (default `/config/branding`; a ConfigMap works). Files are re-read with a 5 second cache (icons 60 s); allow up to a minute for Kubernetes to sync the volume. Do not add a reloader annotation for this ConfigMap.

| File | Purpose |
| --- | --- |
| `branding.yaml` | `appName` (default `harness`), `shortName` (PWA short name, default `appName`), `themeColor` and `backgroundColor` (PWA, default `#0e1116`), `features` (map of booleans exposed on `/api/config`) |
| `custom.css` | Served at `/api/branding/custom.css` and loaded **after** the app's CSS. The UI is built on CSS variables, so overrides stay small (`:root { --accent: #ff6600; }`). |
| `icon.svg`, `icon.png`, `icon-192.png`, `icon-512.png`, `apple-touch-icon.png` | The sidebar and favicon, the PWA icons and the iOS touch icon. Only these names are served. Missing files fall back to a bundled default. **There is no image processing:** provide correctly sized PNGs. |

```yaml
apiVersion: v1
kind: ConfigMap
metadata: { name: harness-branding }
data:
  branding.yaml: |
    appName: Example Lab
    shortName: Lab
    themeColor: "#0e1116"
    backgroundColor: "#0e1116"
  custom.css: |
    :root { --accent: #ff6600; }
  icon.svg: |
    <svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64"><rect width="64" height="64" rx="12" fill="#0e1116"/></svg>
```

Binary icons do not fit a text ConfigMap's `data`; put them under `binaryData` (base64) or mount a volume that holds them. `features` entries other than `attachments` (set by the backend from the S3 configuration, ignoring your value) are exposed but not read by the current UI. Format and endpoint listing: [`examples/branding/README.md`](../examples/branding/README.md). The manifest, icons and `/api/config` are public (no session) so a signed-out visitor and the installed PWA can render.

---

## 12. Notifications

Notifications are queued in Postgres and delivered by the **worker**; configure the same variables on api and worker. Each channel (ntfy, Pushover, email, Web Push) is enabled by its own variables, independent of the others (Pushover needs none: users bring their own credentials); channels without them are shown as unavailable in Settings, and each available one has a Test button. A retry re-sends only the channels that failed. Users enable channels and route events in **Profile → Settings → Notifications**; quiet hours defer non-urgent notifications, while approvals and failures still go through. With no saved event matrix, approvals and failed runs go to every available destination of the user; other events need a route, and email and Web Push must be enabled explicitly.

### 12.1 ntfy

Run or use an ntfy server; create a private topic and subscribe the owner's device. Set `HARNESS_NTFY_URL` and, as the deployment-wide default, `HARNESS_NTFY_TOPIC` (a user can pick their own). Protect it: topic names are not secrets, so use ntfy access control (`HARNESS_NTFY_TOKEN`, or `HARNESS_NTFY_USERNAME` / `_PASSWORD`). Approval notifications open the app; the owner signs in and decides there.

### 12.2 Pushover

Pushover is **per-user and needs no operator configuration**. Each user creates their own application at pushover.net/apps/build and enters both the **application token** and their **user key** in **Profile → Settings → Notifications → Pushover** (both are 30 letters or digits, write-only secrets: they are never returned by the API, shown again or logged, and an empty field on save keeps the stored value; **Remove saved credentials** deletes both). **Send test** delivers through the user's own application. The operator's Pushover account is not involved.

Credential resolution per user: a user with a key and token of their own uses them; a user with a key but no token uses `HARNESS_PUSHOVER_TOKEN` if the operator set it, otherwise Pushover stays unavailable for them until they add a token. `HARNESS_PUSHOVER_TOKEN` (or `HARNESS_PUSHOVER_TOKEN_FILE`) is an optional fallback application token, and `HARNESS_PUSHOVER_USER_KEY` an optional default recipient used (with that token) only for admins, or for everyone if `HARNESS_PUSHOVER_DEFAULT_FOR_ALL=true`. With none of them set, delivery is entirely per-user. The user key and token are stored in the user's notification settings row (JSON) in Postgres alongside the other settings; no migration is needed, and users who saved only a key before this change must add their token (or rely on the fallback token). Approvals and failed runs use high priority; emergency priority is never used. Messages link to the chat or approval and carry no secrets in URLs. The worker retries 429, 5xx and network errors; other 4xx replies are permanent.

### 12.3 Email (SMTP)

Set `HARNESS_SMTP_HOST` and `HARNESS_SMTP_FROM`; the rest is optional ([3.10](#310-notifications)). Choose the TLS mode deliberately:

- `starttls` (default, port 587): after the SMTP greeting, the connection is upgraded before authentication or sending mail. Delivery **fails** if the server does not offer STARTTLS. The certificate is validated (TLS 1.2 or later).
- `implicit` (port 465): TLS from the first byte, same validation.
- `none` (port 25): plaintext, for a trusted in-cluster relay only. Authentication is refused in this mode, so credentials are never sent in clear.

Credentials: `HARNESS_SMTP_USERNAME` and `HARNESS_SMTP_PASSWORD` (use `HARNESS_SMTP_PASSWORD_FILE` with a mounted Secret). Users get notifications at their sign-in address from Keycloak unless they set another address in **Profile → Settings → Notifications**. Each user must enable email; delivery follows the event routing defaults above until they save a matrix. A failed delivery is retried by the worker only for temporary failures (4xx replies, network errors); permanent rejections (5xx, an invalid address, no STARTTLS) are not. Error replies from the mail server are reduced to a stage and a code in logs, since they can contain addresses.

Email carries the notification text (including run results) and a link back to Harness. Users can point their own notifications, including the Test button, at any mailbox address without verifying it. Harness has no per-user email rate limit; apply recipient restrictions and sending limits at the relay if needed.

### 12.4 Web Push

Browsers receive notifications through their own push service; the backend authenticates to it with a VAPID key pair.

**Generate the key pair once per deployment**, on a workstation with Node.js, `npx` and `jq`. This writes the keys only to files in a private temporary directory and creates the Secret without printing its contents:

```sh
(
  set -eu
  umask 077
  dir=$(mktemp -d)
  trap 'rm -f "$dir/vapid.json" "$dir/public-key" "$dir/private-key"; rmdir "$dir"' EXIT
  npx --yes web-push@3.6.7 generate-vapid-keys --json > "$dir/vapid.json"
  jq -er .publicKey "$dir/vapid.json" > "$dir/public-key"
  jq -er .privateKey "$dir/vapid.json" > "$dir/private-key"
  kubectl -n harness create secret generic harness-vapid \
    --from-file="public-key=$dir/public-key" --from-file="private-key=$dir/private-key"
)
```

Mount that Secret on **api and worker** and set:

```yaml
HARNESS_VAPID_PUBLIC_KEY_FILE: /config/vapid/public-key
HARNESS_VAPID_PRIVATE_KEY_FILE: /config/vapid/private-key
HARNESS_VAPID_SUBJECT: mailto:ops@example.com        # or an https URL; required
```

| Variable | Required | Notes |
| --- | --- | --- |
| `HARNESS_VAPID_PUBLIC_KEY` | with the private key | Unpadded URL-safe base64; served to browsers to subscribe. |
| `HARNESS_VAPID_PRIVATE_KEY` | with the public key | Never logged or returned. Startup fails if the two are not a matching P-256 pair. |
| `HARNESS_VAPID_SUBJECT` | yes, once keys are set | `mailto:` mailbox or an https URL. |

All three accept `_FILE`. Keep the pair across restarts and upgrades: **if it changes, every browser must subscribe again**, because subscriptions are bound to the public key (subscriptions for another key are ignored).

**Requirements**

- The app must be served over **https** (a service worker and push need a secure context).
- The api and worker must reach the browsers' push services over https. Only these hosts are accepted for a subscription (anything else is rejected, so a user cannot make the server call an internal address): `fcm.googleapis.com` (Chrome, Edge, Android), `updates.push.services.mozilla.com` (Firefox), `*.push.apple.com` (Safari, iOS) and `*.notify.windows.com`. Allow outbound 443 to them if egress is restricted. Redirects are not followed.
- **iOS and iPadOS:** Web Push works only after the app is added to the Home Screen and opened from there (Safari: Share, then Add to Home Screen). Settings shows this hint in Safari when the app is not installed. This is the PWA from the same image; there is nothing to configure.

**What users do.** In Settings, enable Web Push, then choose **Subscribe this device** in each browser that should receive notifications (and grant the browser permission); **Unsubscribe this device** removes the current account's server record and the local subscription. The **Test** button sends one to every subscribed device. A subscription endpoint belongs to one account; subscribing from another account replaces the local subscription. Signing out does **not** unsubscribe a browser, so on shared computers users should unsubscribe before signing out.

**What a push contains.** An encrypted payload with a generic title ("Approval needed", "Run failed", ...), a relative path (`/inbox` or `/chat/<id>`; `/profile/settings` for a test) and, for a pending tool approval only, the approval id. No chat text, tool arguments or credentials. The service worker accepts only those path shapes, so a crafted payload cannot navigate elsewhere.

**Approve and Reject actions.** On browsers that show notification actions, they call the existing Inbox RPCs with the browser's same-origin session cookie, passing the normal CSRF check (same-origin fetch metadata) and the owner, pending and expiry checks; nothing is weakened for the service worker. The click also opens or focuses the chat. If the session has expired, the decision is not made and the user lands on the chat or Inbox, where signing in lets them decide. Question prompts (`ask_user`) get no actions. Delivery: temporary push-service failures (429, 5xx, network) are retried by the worker and skip devices already delivered; `404` and `410` remove the device.

---

## 13. Voice

Configure the [AgentGateway audio route](#68-speech-routes), then set `HARNESS_GATEWAY_AUDIO_URL` on the harness **API** deployment. **That is the only required setting**: the speech-to-text model, the text-to-speech model and the voice list are discovered from the gateway. Everything else is an optional override. Each variable accepts the `_FILE` form.

| Variable | Default | Purpose |
| --- | --- | --- |
| `HARNESS_GATEWAY_AUDIO_URL` | unset = voice off | OpenAI-compatible audio gateway **base URL including `/v1`**, e.g. `https://audio-gw.example.com/v1`. Separate from the LLM and A2A URLs. The harness appends `/models`, `/audio/transcriptions` or `/audio/speech`. |
| `HARNESS_VOICE_STT_MODEL` | discovered | Pin the speech-to-text model ID, e.g. `Systran/faster-whisper-small`. |
| `HARNESS_VOICE_TTS_MODEL` | discovered | Pin the text-to-speech model ID, e.g. `speaches-ai/Kokoro-82M-v1.0-ONNX`. |
| `HARNESS_VOICE_VOICES` | all voices of the chosen model | Comma-separated allow-list of voice IDs offered to users (the Settings picker and Sample button use the result). Entries the server does not offer are dropped; if the server lists no voices, this list is used as is. |
| `HARNESS_VOICE_DEFAULT_VOICE` | `af_heart` if offered, else the first voice | Used until a user picks one and when a saved voice is no longer offered. Must be in `HARNESS_VOICE_VOICES` when that is set. |
| `HARNESS_VOICE_LANGUAGES` | the two-letter codes the speech-to-text model reports; none = auto-detect only | Comma-separated base language codes users may choose for dictation. |
| `HARNESS_VOICE_DISCOVERY_TTL` | `10m` | How long the discovered models and voices are reused (10s to 24h). |
| `HARNESS_VOICE_MAX_UPLOAD_BYTES` | `12582912` (12 MiB) | Maximum WAV upload including its header (64 KiB to 32 MiB). Ensure the harness ingress accepts the configured size. |
| `HARNESS_VOICE_MAX_RECORD_SECONDS` | `60` | Maximum audio duration (1 to 120 seconds). The browser stops at whichever upload limit comes first. |

**Discovery.** The harness reads `GET /v1/models` on the audio gateway (Speaches lists every installed model there; each has a `task`, `automatic-speech-recognition` or `text-to-speech`, and text-to-speech models carry their `voices`; `GET /v1/audio/voices` is the fallback). The gateway only accepts user tokens, so the **calling user's access token** is used, on first need (the app's voice capabilities, Settings, or a speech call). The result is shared by all users, reused for the TTL, and refreshed by a single request at a time. If a refresh fails, the last good result keeps being served; with none, voice shows as unavailable with the reason (Dictate, Voice mode, Read aloud and the voice picker are disabled and say why) and is retried after 30 seconds. A failure never stops the API from starting. Only `/v1/models` and `/v1/audio/*` need to be routed; `/v1/models/{id}` is not used.

**Which model is used.** A pinned model is used as configured. Otherwise: speech to text is the first discovered model by ID; text to speech is the first by ID whose ID contains `kokoro` and that lists voices, else the first that lists voices, else the first. Install exactly the models you want on the speech server, or pin them.

Voice routes can be on independently (for example only transcription when no text-to-speech model is installed). The API validates the actual length of mono 16-bit PCM WAV uploads, sends them as multipart to the gateway, and streams MP3 synthesis responses back. The harness keeps audio in memory only, and disables response caching. Voice mode sends the transcript as an ordinary chat message.

In **Profile → Settings → Chat and voice**, choose the dictation language (or auto-detect), choose an available voice, and enable **Read replies aloud in voice mode** if desired. Previously saved language variants are reduced to a supported base code; removed languages fall back to auto-detect. Unavailable saved voices (including old OpenAI presets on a Kokoro deployment) use the configured default; the next Settings save stores the new value.

**Live check:** Sign in over HTTPS (with the audio roles, if you enforce them). Tap **Dictate**, grant microphone access, speak, and tap **Finish dictation**. The transcript should appear at the caret. Send the message, then tap **Read aloud** on the reply and listen for audio. Try **Voice mode** with auto read-aloud enabled: speak, pause until the turn is sent, listen to the answer, then speak again. **Stop voice** releases the microphone and stops playback; an already sent chat turn can be cancelled separately with the chat's **Stop** button. On iOS, repeat from the Home Screen installation: start recording or playback with a tap, and if permission was denied, allow microphone access in browser or device settings and retry.

**Silent recordings.** The app requests that the browser turn off echo cancellation, noise suppression, and automatic gain control. Voice mode waits for playback to finish before recording again. If the peak block RMS stays below −60 dBFS, the app shows "The microphone recorded silence…" without uploading; check the input device and input volume in the OS settings. For each successful transcription response, the API logs model, language, upload bytes, audio seconds, upstream latency, and transcript character count. `text_chars=0` means the speech service returned an empty transcript; `audio_seconds` measures duration and does not indicate signal level. The API does not log the audio or transcript.

---

## 14. Backups and retention

### 14.1 What holds state

| Data | Where | Back it up? | Notes |
| --- | --- | --- | --- |
| Chats, runs, approvals, automations, shares, audit log, notification settings, sessions | **Postgres** | **Yes, this is the primary state** | The Kagent task store keeps the agent's own memory separately. |
| Connected-app tokens | Postgres, ciphertext (envelope-encrypted) | Yes, with the key | A dump alone is unreadable without `HARNESS_CREDENTIALS_KEY`. |
| Webhook secrets, session tokens | Postgres, ciphertext | Yes, with the key | Under `HARNESS_SESSION_KEY`. |
| Attachments | S3 bucket | Per your policy | Bytes live only in S3; metadata in Postgres. |
| Usage | ClickHouse `harness_usage` | Optional | Derived from spans; see below. |
| Agent definitions | Your gitops repository | It is Git | The source of truth. |
| Agent runtime state | Kagent task store and Substrate snapshot storage | If you need to resume existing tasks | A Postgres backup of the harness does not include these; use the backup procedure for your Kagent and snapshot-store installations. |
| Keys and secrets | Your secret store | **Yes, outside the cluster** | See 14.2. |

### 14.2 Keys: back up the ones you cannot regenerate

| Secret | If lost |
| --- | --- |
| `HARNESS_CREDENTIALS_KEY` | **Every stored connected-app token is unrecoverable**; users reconnect. A restored database is useless for credentials without it. Keep an offline copy. |
| `HARNESS_SESSION_KEY` | Everyone is signed out; stored webhook secrets become unreadable (rotate each webhook secret). No data loss otherwise. |
| `HARNESS_EXTAUTH_SECRET` | Regenerate and update the gateway policies together. |
| OIDC client secret, GitHub App key, S3 and ClickHouse credentials | Regenerate at the source. |

### 14.3 Postgres

Use continuous backup with point-in-time recovery. With CloudNativePG: an `ObjectStore` (barman cloud plugin or built-in barman) pointed at an S3 bucket, a `ScheduledBackup`, and WAL archiving through the `Cluster`'s plugin. In the example the database objects (`Cluster`, `Database`, `ObjectStore`, `ScheduledBackup` and the backup credentials) carry `kustomize.toolkit.fluxcd.io/prune: disabled`, so removing the app from Git never deletes the database. Do the same with your tooling.

- **Restore** with CNPG's `bootstrap.recovery` into a new `Cluster`, repoint the `harness-postgres-app` Secret's `uri` (or the DSN) at it, then restart the api and worker. Migrations are idempotent. Test a restore into a scratch namespace before you rely on it.
- Sessions can survive a restore if the rows exist at the restored point, the cookie was retained, the restored tokens are still usable at Keycloak, and the same session key decrypts them.
- Set a backup recovery window (for example `30d`) with `ObjectStore.spec.retentionPolicy` for the Barman Cloud plugin, or `Cluster.spec.backup.retentionPolicy` if using built-in Barman. Verify that both backups and the required WAL archives cover the window.

### 14.4 Retention in the app

Nothing prunes conversation data automatically, so plan for growth:

| Data | Retention |
| --- | --- |
| Threads, messages, runs, shares, audit log | Kept indefinitely. There is no chat delete in the app (users can delete automations and revoke shares) and no automatic expiry; prune with SQL if you need to (deleting a thread cascades to its messages; check the foreign keys for the rest), and take the audit log's compliance needs into account first. |
| Sessions | The worker removes expired sessions every 15 minutes (idle 7 d, absolute 30 d by default). |
| Approvals | A pending approval is rejected after `HARNESS_APPROVAL_TTL` (24 h); the record stays. |
| Credentials | A re-wrap job (every 6 h) only re-encrypts; rows stay until the user removes them. |
| Attachments (S3) | **Set a lifecycle rule on the bucket.** The harness stores no expiry; when S3 has removed an object the chat shows the file as **Expired**, and the Postgres metadata stays. Agent renders (§3.6) share the bucket under `renders/` keys with no Postgres metadata; an expired render simply stops loading in the chat. The example bucket hides objects after 30 days and deletes them a day later. Presigned URL expiry (`HARNESS_S3_PRESIGN_TTL`) is unrelated to object retention. Also add a rule that aborts incomplete multipart uploads. |
| ClickHouse raw spans (`telemetry.otel_traces`) | `ttl: 168h` (7 days) set by the collector's exporter. |
| ClickHouse usage facts (`harness_usage.model_calls`, `trace_owners`) | **400 days**, a `TTL` in the table definitions. The daily rollup is rebuilt from them every 5 minutes, so it ages out the same way. To keep usage longer, change the TTL in a new numbered SQL file or back up the database; to drop history sooner, use `ALTER TABLE … MODIFY TTL`. |
| ClickHouse data itself | A volume with a retain reclaim policy; snapshot it (or use ClickHouse `BACKUP`) if you want to keep usage history beyond a lost node. Usage is derived, so losing it loses reporting history, not the app. |

---

## 15. Operations

### 15.1 First-run checks

Run these in order after the first deploy. Replace the host.

1. **Pods and health.**
   ```sh
   kubectl -n harness get pods
   kubectl -n harness port-forward svc/harness-api 18080:8080 &
   curl -s localhost:18080/healthz; curl -s localhost:18080/readyz     # both ok
   kubectl -n harness logs deploy/harness-api | head                   # migrations applied, OIDC discovered
   ```
2. **Edge.**
   ```sh
   curl -sI https://harness.example.com/healthz                                 # 200 (nginx)
   curl -s https://harness.example.com/api/config | jq .appName                 # your app name
   curl -s -o /dev/null -w '%{http_code}\n' https://harness.example.com/api/auth/login   # 302 to Keycloak
   ```
3. **Login.** Open the app, sign in, check the cookie `__Host-harness_session` (Secure, HttpOnly). A second user sees none of the first user's chats.
4. **Optional gateway check.** With the CLI client from [5.3](#53-clients), obtain a token by device flow. Use a user with `agent.ai-agents.generic-agent` (or the role for the agent you are testing):
   ```sh
   KC=https://auth.example.com/realms/example/protocol/openid-connect
   D=$(curl -fsS "$KC/auth/device" -d client_id=agentgateway-cli -d 'scope=openid agentgateway-audience')
   printf '%s\n' "$D" | jq -r .verification_uri_complete   # open the URL and authorize before continuing
   TOKEN=$(curl -fsS "$KC/token" -d client_id=agentgateway-cli \
     -d grant_type=urn:ietf:params:oauth:grant-type:device_code \
     --data-urlencode "device_code=$(printf '%s\n' "$D" | jq -r .device_code)" | jq -er .access_token)
   curl -fsS -H "Authorization: Bearer $TOKEN" \
     https://a2a-gw.example.com/agents/ai-agents/generic-agent/.well-known/agent-card.json | jq .name
   ```
   Expect 200 (`503`: check the A2A NetworkPolicy; `401`: the audience scope; `403`: the agent role).
   More recipes (streaming turn, model, MCP, speech) are in the [AgentGateway README](../examples/agentgateway/README.md#try-each-route-type).
5. **Model chat.** Needs [section 8](#8-the-generic-chat-agent). Pick a model, send "hello": the reply streams. A `token_exchange_failed` error with "not within the token audience" means the audience mapper is missing.
6. **Agent chat** (if you deployed a catalog agent). Pick the agent, send "hello", close the tab mid-run and reopen to check that the run completed.
7. **Approval** (if the agent has an approval-gated tool). Ask it to call that tool: the approval card appears and only the chat's owner can answer.
8. **Optional features.** Connect an app and call a user-mode tool (the server lists under the picker; an unconnected user gets Connect). Attach a file. Test each notification channel. Open Profile → Usage after a few chats: numbers appear within about five minutes. Drive a test user past an overridden budget: "budget reached".

### 15.2 Decode a token when something is 401 or 403

```sh
echo "$TOKEN" | cut -d. -f2 | tr '_-' '/+' | base64 -d 2>/dev/null | jq '{sub, azp, aud, act, realm_access, resource_access}'
```

You expect `aud` to contain `agentgateway`, `sub` present, the `agent.<ns>.<name>` role in `realm_access.roles`, `model.<alias>` in `resource_access.agentgateway.roles`. Never paste a real token into tickets or chat.

### 15.3 Upgrades

- Pin tags; roll **api, worker and frontend together** to the same version. The api migrates the database at start; the worker needs the new schema, so with a rolling update let the api become ready first (`HARNESS_AUTO_MIGRATE` stays on for the api only).
- Generic agent: pin the new digest in the `Harness`.
- Migrations only go forward by default; a down migration exists per file but may drop data (for example rolling back migration `00008` turns auto-approve automations into read-only ones). Restore from backup to roll back across a destructive migration.

### 15.4 Key rotation

- **`HARNESS_CREDENTIALS_KEY`**: first deploy the new key on api and worker as a decrypt-only entry in `HARNESS_CREDENTIALS_KEY_OLD`. Once every replica can read both keys, deploy the new key as active and keep the previous active key in `HARNESS_CREDENTIALS_KEY_OLD`. The re-wrap job moves each record to the active key by re-wrapping only the data key. Once all replicas use the new active key and `SELECT kek_id, count(*) FROM credentials GROUP BY 1` shows only its key id, remove the old value.
- **`HARNESS_SESSION_KEY`**: New envelopes use `sha256-` followed by the hex SHA-256 of the 32 key bytes as their ID. Legacy `active` envelopes are tried against the active key and all old keys. First upgrade all API and worker replicas to this version without mixing old and new binaries: old binaries cannot read the new envelope IDs, even with the same key. Back up the database and keys and test on a copy.
  1. Generate a new 32-byte base64 key. On every API and worker replica, add it to `HARNESS_SESSION_KEYS_OLD` as `next:<base64>`, keeping the current active key unchanged. IDs are unique, cannot contain `.` and `active` is reserved.
  2. Once every replica can decrypt both keys, set `HARNESS_SESSION_KEY` to the new key and replace `next` with `previous:<old-base64>` in `HARNESS_SESSION_KEYS_OLD` everywhere. Preserve any older keys still in use. Both the supplied ID and the fingerprint are recognized for old keys.
  3. Successful webhook requests lazily re-encrypt their secret; session tokens are re-encrypted on refresh. Inactive webhooks and sessions may still require old keys indefinitely. Keep old keys until all dependent ciphertext (including backups and legacy `active` envelopes) is migrated or expired; there is no complete migration job. Removing an old key early makes remaining ciphertext unreadable. Changing the key also invalidates outstanding agent-change preview signatures.
- **`HARNESS_EXTAUTH_SECRET`**: change the Secret in the harness and in the gateway policies' `x-secret` in the same rollout; user-mode servers fail closed in between.
- **OIDC client secret**: regenerate in Keycloak, update the Secret, roll api and worker.
- **Agent service-account tokens**: they refresh themselves ([5.5](#55-service-account-clients-for-agents-token-refresh-and-the-fresh-install-race)).

### 15.5 Troubleshooting

| Symptom | Cause | Fix |
| --- | --- | --- |
| A2A `503 connection timed out` | Gateway cannot reach the Kagent controller | NetworkPolicy ([6.3](#63-a2a-routes-to-kagent)) |
| A2A or model `401` | Token has no `aud: agentgateway`, or is expired | Audience scope on the client (5.2); sign in again |
| A2A or model `403` | Missing `agent.<ns>.<name>` or `model.<alias>` role | Roles and group mappings (5.4) |
| Login loop, or no cookie | Redirect URL mismatch, or not https on that exact host | Keycloak client redirect URI = `HARNESS_OIDC_REDIRECT_URL`; serve over https |
| Login denied for a valid user | Access flow denies without the `access` role | Group mapping |
| api crash loop at start | Database unreachable, wrong DSN, OIDC discovery failing, or no Kubernetes client in production | `kubectl logs`; DSN; issuer reachable from the pod; the service account is mounted on the api |
| Catalog empty | Agents in a namespace not in `HARNESS_AGENT_NAMESPACES`, or RBAC missing | 3.4 |
| Model chat `token_exchange_failed` | Audience mapper for the generic agent missing on the `harness` client, or the agent's client not exchange-enabled | 5.3, 8 |
| Model chat `model_not_allowed` / `mcp_server_not_allowed` | Backend and agent allowlists differ | 3.5 |
| Model chat `upstream_forbidden` | User lacks `model.<alias>` or `mcp.<target>` | 5.4 |
| Chat shows "budget reached" unexpectedly | Override too low, or the token carries a different `sub` | 6.6 |
| Budgets never apply | No `sub` in tokens, agents not on passthrough, or the policy is not attached to the `llm` listener | 5.2, 7.3, `kubectl get agentgatewaypolicy` |
| Limiter returns errors, `duplicate domain` in its log | `RUNTIME_IGNOREDOTFILES` not `true` | 6.6 |
| Dragonfly crash loop | Memory limit below 256Mi | 6.6 |
| Push deliveries rejected (`private network`) | Kagent `allowPrivateNetworks: false` | 7.6 |
| Runs finish only about 5 minutes after closing the tab | Push disabled or failing; sweeper interval | 7.6, `HARNESS_A2A_RECONCILE_INTERVAL` |
| A stream dies during a silent tool call | `responseIdle` or an ingress idle timeout too short | 6.3, 4.3 |
| Stream arrives all at once | Something buffers or compresses `/api` or the gateway | 4.3 |
| Agent stays not Ready after merge | The first token raced Keycloak, a missing reference, or the team credential constraint | 5.5, 7.5; the PR card's `ResolvedRefs` message |
| Team never becomes Ready | Members present different tokens to the same origin | 7.5 |
| Connect prompt for an app the user connected | Expired token, or `credentialMode`/`mcpServers` mismatch | Reconnect; 9.3, 9.4; check the startup warnings |
| User-mode MCP returns `500` / `-32603` | Hook down or `HARNESS_EXTAUTH_SECRET` unset (fail closed by design) | 3.8, `kubectl logs deploy/harness-api` |
| Files over 1 MiB "could not be passed to the model" | S3 origin missing from the generic agent's egress policy or `GENERIC_AGENT_ATTACHMENT_ORIGINS` | 8 |
| Usage tab empty or "unavailable" | ClickHouse unreachable, `otel_traces` not created yet, or wrong grants; wrong `OTEL_SERVICE_NAME` | 10 |
| Icons are initials despite the annotation | Icon URL is http, resolves to a private address, or failed to fetch | Public https or `data:` URL |
| Branding edit not visible | Volume sync (up to a minute) plus the 5 s cache | Wait; check the ConfigMap key names |

### 15.6 What this guide does not cover

This guide assumes you can operate the surrounding platform itself: install Kubernetes, Keycloak, Kagent and AgentGateway and their CRDs, create a Gateway API ingress with TLS, install CloudNativePG, and use your secret tooling. Each of those has its own documentation ([Kagent](https://kagent.dev/docs), [AgentGateway](https://agentgateway.dev/docs), [Keycloak](https://www.keycloak.org/documentation), [CloudNativePG](https://cloudnative-pg.io/documentation/), [bjw-s app-template](https://bjw-s-labs.github.io/helm-charts/docs/app-template/)). The harness-specific wiring of each is what is covered here.
