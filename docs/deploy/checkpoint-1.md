# Checkpoint 1 deploy guide · Talk to an agent

Deploy the harness (frontend + api + worker) into the home cluster with Flux,
bjw-s `app-template`, CNPG Postgres and a Keycloak login client, so that
**Checkpoint 1** ([tasks.md](../tasks.md)) passes: log in, pick an agent or
team, chat with live streaming, and have runs survive closed tabs and reloads.

Reference manifests live in [`examples/deploy/`](../../examples/deploy/) and
are written against the conventions of `github.com/mirceanton/home-ops`
(app-template **5.4.0**, the version used across that repo). **Nothing in this
repo is ever applied to the cluster by CI or by this guide's author** — you
copy the manifests into home-ops and Flux reconciles them.

What was verified while writing this guide is listed at the
[bottom](#9-what-was-verified-for-this-guide).

---

## 1. What gets deployed

| Controller | Image | Command | Port | Probes |
| --- | --- | --- | --- | --- |
| `frontend` | `ghcr.io/mirceanton/a2a-harness/frontend` | nginx (SPA) | 8080 | `/healthz` |
| `api` | `ghcr.io/mirceanton/a2a-harness/backend` | `/harness api` | 8080 | `/healthz`, `/readyz` (DB ping) |
| `worker` | `ghcr.io/mirceanton/a2a-harness/backend` | `/harness worker` | 8081 | `/healthz`, `/readyz` (River started) |

Images are built by [`.github/workflows/images.yml`](../../.github/workflows/images.yml):
multi-arch (amd64 + arm64), tags `sha-<commit>`, branch names (`main`) and
semver on releases. PRs do not push images. The reference manifests use `main`
as a placeholder — **pin `sha-<commit>` or a semver tag** for a real deployment,
and keep api and worker on the same tag (they share the database schema).

Both images run non-root already: the backend is
`distroless/static-debian12:nonroot` (UID **65532**), the frontend is
`nginxinc/nginx-unprivileged:1.27-alpine` (`USER nginx`, UID **101** — verified
with `docker run --entrypoint id`). The HelmRelease sets matching
`securityContext`s, `readOnlyRootFilesystem: true`, dropped capabilities and
`seccompProfile: RuntimeDefault`. nginx gets emptyDirs for `/var/cache/nginx`
and `/tmp` (its pid file lives there in the unprivileged image).

Traffic: **one HTTPRoute** on `envoy-internal`, hostname
`harness.home.mirceanton.com`:

```
/api/*  →  harness-api:8080        (Connect RPC, auth, branding, icons, push webhook)
/*      →  harness-frontend:8080   (SPA, nginx /healthz + fallback)
```

Everything the backend serves is under `/api/` (`server.go` strips the prefix),
including the Kagent push webhook `POST /api/a2a/push/{token}` — so one prefix
rule is enough. **Nothing buffers the streams**: envoy-internal's
`default-backend-policy` already sets `timeout.http.requestTimeout: 0s`, and
the backend sets `X-Accel-Buffering: no` on every `/api/` response. No extra
traffic policy is needed for SSE/Connect streaming.

Supporting objects:

- **Postgres** — CNPG `Cluster harness-postgres` + `Database harness` via the
  home-ops `components/cnpg/` (S3 backups through the barman plugin, seed Job
  on first boot). The app DSN comes from the auto-created secret
  **`harness-postgres-app`**, key `uri`.
- **Keycloak** — confidential `KeycloakClient harness` via
  `components/keycloak-client/` (standard flow only, no direct grants, no
  service account), auto-creating **`harness-oidc-secret`**
  (`client-id` / `client-secret`). Access control via
  `components/keycloak-access/` + `keycloak-access-flow/`: client role
  `access` granted to the existing `KeycloakGroup ai`, browser flow denies
  everyone else.
- **RBAC** — one ServiceAccount `harness`, mounted **only on the api pod**
  (`automountServiceAccountToken: true` there, `false` on frontend/worker).
  A ClusterRole grants `get/list/watch` on:
  - `agents` in `api.kagent.dev` (catalog + icons read them in
    `HARNESS_AGENT_NAMESPACES`; a namespaced Role would be narrower but
    app-template creates RBAC in the release namespace only),
  - `agentgatewaypolicies`, `agentgatewaybackends`, `agentgatewaymodels` in
    `agentgateway.dev` and `httproutes` in `gateway.networking.k8s.io`
    (the access API lists these cluster-wide — wired in T32/T33, the read
    path exists on main already).
- **Branding** — ConfigMap `harness-branding` mounted at `/config/branding`
  (`HARNESS_BRANDING_DIR`) on the api pod. The backend re-reads files with a
  5 s cache, so branding edits need **no restart and no rebuild**. No reloader
  annotation on purpose.
- **NetworkPolicy** — web ingress (8080) only from the envoy-internal gateway
  pods (the hermes pattern). The worker's 8081 stays closed; kubelet probes
  are exempt from NetworkPolicy. Push callbacks arrive through envoy-internal
  on the public hostname, so they are covered by the same rule.

## 2. Owner decisions before you start

| Decision | Recommendation | Where it lands |
| --- | --- | --- |
| Namespace | `ai` (exists; hermes lives there; `KeycloakGroup ai` exists). A dedicated `harness` namespace is extra home-ops work (namespace dir + group) — if you choose it, also update the credential-service `ReferenceGrant` assumption in `examples/agentgateway/` before Checkpoint 3. | `app.ks.yaml` `targetNamespace`, manifests |
| Hostname | `harness.home.mirceanton.com` (external-dns → envoy-internal, LAN). Must be **https** — the session cookies are `__Host-` prefixed and require Secure. | route, OIDC redirect/web origins, `HARNESS_A2A_PUSH_BASE_URL` |
| Push callbacks | **Option A below** (`config.push.allowPrivateNetworks: true` on kagent, keep https). Genuine decision — see §3.4. | kagent HelmRelease in home-ops |
| `harness-admin` assignment | Assign the realm role to yourself in Keycloak (or a `KeycloakRoleMapping` to a group). Mapping it to the whole `ai` group makes every user an admin. | `app/keycloak.yaml` (role is created; assignment commented) |
| `homelab-team` | Does not exist in `ai-agents` yet. The existing `coordinator` is auto-detected as a team (its `invoke_agent` tool binding). Either run the team check against `coordinator`, or create `homelab-team` per the S4 pattern (§7, check 3). | homelab-gitops / `apps/ai-agents` |
| 1Password item | Create **`Harness - Keys`** with field `session_key` = `openssl rand -base64 32` before the ExternalSecret reconciles. | `app/external-secret.yaml` |
| Image tags | Pin `sha-<commit>`/semver; api and worker identical. | `app/helm-release.yaml` |
| Agent icons | Remote icon URLs must be **https on a public IP** (SSRF guard) — LAN URLs fall back to initials. `data:image/...` annotation URLs work without any hosting. | agent annotations in homelab-gitops |

## 3. Prerequisites, in order

The gateway itself (`agentgateway` in `ai-system`, listeners `llm`/`mcp`/`a2a`,
Gateway-wide Strict JWT policy requiring `aud: agentgateway`) is already
running. The following objects from [`examples/agentgateway/`](../../examples/agentgateway/)
are **not applied yet** (verified live while writing this guide) and must land
before the harness can talk to any agent. Follow that folder's README for the
full apply order; the Checkpoint-1-relevant subset is:

### 3.1 NetworkPolicy — gateway → Kagent controller

Apply `examples/agentgateway/networkpolicy/kagent-controller-from-agentgateway.yaml`
in `ai-system`. Without it every A2A call returns **503 connection timed out**
(S1): the existing `kagent-controller-ingress` policy does not admit the
gateway pods. This is additive to the existing policy.

### 3.2 A2A backend, route and policies

Apply the A2A objects from `examples/agentgateway/` (`a2a/backend.yaml`,
`a2a/route.yaml`, `a2a/policy-backend.yaml`, `a2a/policy-route.yaml`,
`a2a/policy-authz.yaml` — the folder's kustomization builds them):

- one `AgentgatewayBackend` (`a2a`) to `kagent-controller.ai-system:8083`,
  `passthrough` so the validated user token reaches Kagent, `requestTimeout: 30m`;
- an `HTTPRoute` on the `a2a` listener matching `/agents/` (the public
  `a2a-gw` Envoy route already forwards to that listener);
- `traffic.timeouts` `request: 30m`, `responseIdle: 10m` — `responseIdle` is
  what cuts a stalled stream, keep it generous (a silent tool call can go
  minutes without an SSE frame);
- CEL authz: realm role `agent.<ns>.<name>` per agent/team.

Check attachment: `kubectl get agentgatewaypolicy -A` should show
`Accepted`/`Attached` for each.

### 3.3 Keycloak roles and the audience scope

1. **Per-agent call roles** — `agent.ai-agents.<name>` for every agent and
   team users may call, following `examples/agentgateway/keycloak/roles.yaml`,
   assigned to users/groups with `KeycloakRoleMapping`. These belong with the
   agents in homelab-gitops / `apps/ai-agents`, not with the harness app.
   Without the role the gateway returns **403** for that agent's card and calls.
   (Team member calls in the owner's `coordinator` pattern go through the
   controller MCP in-cluster, not the gateway — S4 — so members do not need
   the user's role for that hop.)
2. **Audience** — the gateway's JWT policy requires `aud: agentgateway`. The
   existing client scope **`agentgateway-audience`** (`ai-system`, Ready)
   provides it. The reference `app.ks.yaml` adds it to the login client's
   `defaultClientScopes` via `KEYCLOAK_CLIENT_DEFAULT_SCOPES`, so every harness
   login token carries the audience. **Without it every A2A call is 401.**
   The per-agent audience mappers in `examples/agentgateway/keycloak/` are for
   Checkpoint 2 token exchange, not needed here.
3. **`harness-admin` realm role** — created by `app/keycloak.yaml`
   (`HARNESS_ADMIN_ROLE` default). Assign it to yourself (§2).

### 3.4 Push-callback decision (owner)

Long runs register a push webhook so Kagent wakes the harness on
`INPUT_REQUIRED` / terminal states even with no open stream. Kagent's
constraints (S1, all observed live):

- the callback URL must be **absolute https** (`push.allowHttp: false` today);
- a `token` field in the push config is **rejected** — the harness therefore
  puts an unguessable 16–128 char token in the path
  (`/api/a2a/push/{token}`); callbacks carry no `Authorization` header
  (signing is off);
- private IPs are accepted at registration but **checked at send time**
  (`push.allowPrivateNetworks: false` today);
- every home-ops hostname resolves via external-dns → MikroTik to the LAN IP
  `10.0.10.250` (envoy-internal; there is no public gateway). So
  `https://harness.home.mirceanton.com/api/a2a/push/...` **will be rejected at
  send time** with the deployed kagent config.

Options:

| Option | Change | Trade-off |
| --- | --- | --- |
| **A (recommended)** | kagent HelmRelease: `config.push.allowPrivateNetworks: true`, keep `allowHttp: false`. Harness keeps `HARNESS_A2A_PUSH_BASE_URL=https://harness.home.mirceanton.com`. | One boolean on kagent; callbacks stay https end-to-end through envoy-internal; the webhook path token remains the only auth (as designed). |
| B | Expose the webhook on a public-resolving name (public gateway / tunnel). | New edge infrastructure for one endpoint; larger attack surface; nothing else in home-ops is public. |
| C | `config.push.allowHttp: true` + `allowPrivateNetworks: true`, `HARNESS_A2A_PUSH_BASE_URL=http://harness-api.ai.svc:8080`, and admit the kagent controller pods in `app/network-policy.yaml` (commented block there). | Plaintext callbacks in-cluster; bypasses the edge; two kagent flags instead of one. |

Without any of these, set `HARNESS_A2A_PUSH_BASE_URL=""` (push disabled):
runs still complete — the worker's sweeper reconciles tasks every
`HARNESS_A2A_RECONCILE_INTERVAL` (5 m default) — but wake-ups on
approval-needed/terminal states are delayed by up to that interval.

Option A patch for `apps/ai-system/kagent/app/helm-release.yaml` values:

```yaml
config:
  push:
    allowPrivateNetworks: true
```

### 3.5 Verify the gateway path before deploying the app

Get a user token (device flow on the existing public client, needs the
`agent.<ns>.<name>` role and the audience scope):

```sh
KC=https://auth.home.mirceanton.com/realms/Homelab/protocol/openid-connect
D=$(curl -s $KC/auth/device -d client_id=agentgateway-cli -d scope="openid agentgateway-audience")
echo "$D" | jq -r '.verification_uri_complete'   # open, log in
TOKEN=$(curl -s $KC/token -d grant_type=urn:ietf:params:oauth:grant-type:device_code \
  -d client_id=agentgateway-cli -d device_code=$(echo "$D" | jq -r .device_code) | jq -r .access_token)

A2A=https://a2a-gw.home.mirceanton.com
curl -s -H "Authorization: Bearer $TOKEN" \
  $A2A/agents/ai-agents/cluster-doctor/.well-known/agent-card.json | jq .name
# expect: "cluster-doctor"  (503 → §3.1 missing; 401 → audience; 403 → role)

curl -sN -H "Authorization: Bearer $TOKEN" -H 'A2A-Version: 1.0' \
  -H 'content-type: application/json' -H 'accept: text/event-stream' \
  $A2A/agents/ai-agents/cluster-doctor \
  -d '{"jsonrpc":"2.0","id":1,"method":"SendStreamingMessage","params":{"message":{"role":"ROLE_USER","messageId":"m1","parts":[{"text":"Say hello"}]}}}'
# expect: SSE frames arriving incrementally (task → artifactUpdates → final task)
```

## 4. The reference manifests

Copy [`examples/deploy/`](../../examples/deploy/) into home-ops as
`apps/ai/harness/` and add `- ./harness` to `apps/ai/kustomization.yaml`:

```
apps/ai/harness/
├── kustomization.yaml          # -> ./app.ks.yaml
├── app.ks.yaml                 # Flux Kustomization: components + substitutions
└── app/
    ├── kustomization.yaml      # resources + the cnpg prune-disabled patch
    ├── oci-repository.yaml     # oci://ghcr.io/bjw-s-labs/helm/app-template 5.4.0
    ├── helm-release.yaml       # 3 controllers, route, RBAC, branding mount
    ├── external-secret.yaml    # SESSION_KEY from 1Password ("Harness - Keys")
    ├── branding.configmap.yaml # branding.yaml (hot-reloaded)
    ├── network-policy.yaml     # ingress only from envoy-internal
    ├── keycloak.yaml           # harness-admin realm role
    └── cnpg-patch.yaml         # prune: disabled on all database objects
```

The `components:` in `app.ks.yaml` inject from home-ops:

| Component | What it adds |
| --- | --- |
| `components/cnpg/` | `Cluster harness-postgres` (PostgreSQL 18.7, barman S3 backups, seed Job), `Database harness`, secret `harness-postgres-app` (`uri`/`host`/`port`/`dbname`/`username`/`password`), backup ExternalSecret (existing 1Password item `Garage HomeOps Backups Key`) |
| `components/keycloak-client/` | confidential `KeycloakClient harness`, secret `harness-oidc-secret` |
| `components/keycloak-access/` | client role `access` + `KeycloakRoleMapping` to `KeycloakGroup ai` |
| `components/keycloak-access-flow/` | browser flow that denies login without `access`, patched onto the client |

`cnpg-patch.yaml` (kagent pattern) adds
`kustomize.toolkit.fluxcd.io/prune: disabled` to the Cluster, Database,
ObjectStore, ScheduledBackup and backup ExternalSecret — removing the app
from Git must never delete the database. It is applied at the app-root
kustomization so the `${APP}` names match pre-substitution.

Secrets summary:

| Secret | Source | Keys used |
| --- | --- | --- |
| `harness-postgres-app` | CNPG operator (auto) | `uri` → `HARNESS_DATABASE_URL` |
| `harness-oidc-secret` | Keycloak operator (auto) | `client-id`, `client-secret` |
| `harness-secret` | ExternalSecret ← 1Password `Harness - Keys` | `SESSION_KEY` |

Every `HARNESS_*` setting read through the shared loader also accepts a `_FILE` variant, except `HARNESS_CONFIG`, `HARNESS_AUTO_MIGRATE` and `HARNESS_BRANDING_DIR`, which are read directly (path to a file whose
content is the value; trailing newlines trimmed; `_FILE` wins over the direct
variable) — useful if you later move values into mounted secrets. The
reference manifests use `secretKeyRef` env instead, which is the home-ops
norm.

## 5. Environment variable reference

Everything the backend reads on `main`, grouped by module. All `HARNESS_*`
variables support the `_FILE` variant (§4) except `HARNESS_CONFIG`,
`HARNESS_AUTO_MIGRATE` and `HARNESS_BRANDING_DIR`. "api"/"worker" = which mode reads
it; the frontend reads none of these.

### Core (`internal/config`)

| Variable | Required | Default | Purpose |
| --- | --- | --- | --- |
| `HARNESS_DATABASE_URL` | **yes**, api + worker | — | Postgres DSN. From `harness-postgres-app` key `uri`. |
| `HARNESS_ENVIRONMENT` | no | `production` | `production` or `development`. Production requires the gateway URL and a working kube client; development degrades gracefully. |
| `HARNESS_API_ADDRESS` | no | `:8080` | api listen address. |
| `HARNESS_WORKER_ADDRESS` | no | `:8081` | worker listen address (health + readiness only). |
| `HARNESS_AUTO_MIGRATE` | no | api: on, worker: off | goose migrations at startup. Keep the default: the api migrates before serving; the worker never races it. |
| `HARNESS_CONFIG` | no | unset | Path to a YAML config file (`database_url`, `api_address`, `worker_address`, `environment`, `auto_migrate`). Env overrides YAML. Not needed with the manifests. |

### Auth & sessions (`internal/auth`)

| Variable | Required | Default | Purpose |
| --- | --- | --- | --- |
| `HARNESS_OIDC_ISSUER` | **api**; optional worker | — | `https://auth.home.mirceanton.com/realms/Homelab`. On the worker, setting it enables refresh-capable user tokens for A2A resume work — then all four OIDC settings are required there too. |
| `HARNESS_OIDC_CLIENT_ID` | **api** | — | `harness` (from `harness-oidc-secret`). |
| `HARNESS_OIDC_CLIENT_SECRET` | **api** | — | Confidential client secret (from `harness-oidc-secret`). |
| `HARNESS_OIDC_REDIRECT_URL` | **api** | — | `https://<host>/api/auth/callback`. Must match the Keycloak client exactly. Its scheme+host is also the **CSRF Origin** the backend accepts and the post-logout redirect origin — so it must be the exact public origin. |
| `HARNESS_SESSION_KEY` | **yes**, api + worker | — | base64 (standard, strict) of **exactly 32 bytes** — AES-256-GCM key for the session cookie and stored tokens. `openssl rand -base64 32`. The worker needs the same key to decrypt stored user tokens. |
| `HARNESS_SESSION_KEYS_OLD` | no | unset | Space-separated `id:base64` retired keys for rotation (decrypt-only). IDs must not contain `.`. |
| `HARNESS_OIDC_SCOPES` | no | `openid profile email` | Space-separated **additions** to the base scopes (e.g. `groups` if you want group claims in the token). |
| `HARNESS_SESSION_IDLE_TIMEOUT` | no | `168h` (7 d) | Session idle expiry. |
| `HARNESS_SESSION_MAX_AGE` | no | `720h` (30 d) | Session absolute expiry. |
| `HARNESS_ADMIN_ROLE` | no | `harness-admin` | Realm role whose holders may cancel anyone's runs/approvals. |
| `HARNESS_OIDC_REALM` | no | unset | Display-only realm label in `GET /api/config` (frontend login screen). |

Cookies are `__Host-harness_session` / `__Host-harness_login`: **Secure,
HttpOnly, no Domain, Path=/** — the app must be served over https on the exact
host in `HARNESS_OIDC_REDIRECT_URL`, or login silently fails.

### A2A runs (`internal/a2a`)

| Variable | Required | Default | Purpose |
| --- | --- | --- | --- |
| `HARNESS_GATEWAY_A2A_URL` | **yes in production**, api + worker | — | `https://a2a-gw.home.mirceanton.com`. All agent traffic goes through the gateway (never the card's in-cluster URL, S1). Empty in development disables A2A with a warning. |
| `HARNESS_A2A_PUSH_BASE_URL` | no | unset (push off) | Public https origin Kagent calls back on: `<base>/api/a2a/push/{token}`. Requires the §3.4 decision. |
| `HARNESS_A2A_MAX_RUN_DURATION` | no | `8m` | Hard cap per turn (model calls carry the user token, T31); the sweeper fails tasks past it. |
| `HARNESS_A2A_LEASE` | no | `30s` | Sweeper lease on a task row (multi-replica safety). |
| `HARNESS_A2A_RECONCILE_INTERVAL` | no | `5m` | How often the worker reconciles unfinished tasks (also the fallback wake-up latency without push). |

### Catalog & icons (`internal/agents`, api only)

| Variable | Required | Default | Purpose |
| --- | --- | --- | --- |
| `HARNESS_AGENT_NAMESPACES` | no | `ai-agents` | Comma-separated namespaces scanned for Kagent `Agent` CRDs. |
| `HARNESS_A2A_CARD_TTL` | no | `60s` | Agent-card cache TTL (cards are fetched through the gateway as the user). |
| `HARNESS_ICON_CACHE_TTL` | no | `1h` | Fetched icon bytes cache (T12; failures expire 10× sooner). |
| `HARNESS_KUBECONFIG` | no | unset (in-cluster) | Path to a kubeconfig for dev. Leave unset in the cluster — the api pod uses its ServiceAccount. |

Catalog conventions read off the Agent CRDs (S4/T10/T12):
`harness.mirceanton.com/kind: agent|team` (optional — an agent with
`invoke_agent`/`subAgent` bindings is auto-detected as a team),
`harness.mirceanton.com/hidden-from-catalog: "true"` (annotation or label —
hides the generic chat agent), `harness.mirceanton.com/display-name`,
`harness.mirceanton.com/icon-url` (https public URL or `data:image/...`),
`harness.mirceanton.com/team-members` (JSON `[{namespace,name}]`).

### Branding (`internal/branding`, api only)

| Variable | Required | Default | Purpose |
| --- | --- | --- | --- |
| `HARNESS_BRANDING_DIR` | no | `/config/branding` | Folder with `branding.yaml`, `custom.css`, `icon.svg`, `icon-192.png`, `icon-512.png`, `apple-touch-icon.png`. Re-read with a 5 s cache (icons 60 s) — hot-swap by editing the ConfigMap. Format: [`examples/branding/`](../../examples/branding/). |

### Telemetry (`internal/telemetry`, api + worker)

Standard OpenTelemetry SDK variables — **no `HARNESS_` prefix, no `_FILE`**:

| Variable | Required | Default | Purpose |
| --- | --- | --- | --- |
| `OTEL_EXPORTER_OTLP_ENDPOINT` | no | unset = **tracing off** | OTLP/HTTP endpoint. `http://telemetry-collector.monitoring-system.svc.cluster.local:4318` (the existing collector; `http://` scheme selects insecure transport). |
| `OTEL_EXPORTER_OTLP_TRACES_ENDPOINT` | no | unset | Traces-only override of the above; either one enables the exporter. |
| `OTEL_SERVICE_NAME` | no | `unknown_service:harness` | `service.name` resource attribute — set `harness-api` / `harness-worker` per controller. |
| other `OTEL_EXPORTER_OTLP_*` (`HEADERS`, `TIMEOUT`, `COMPRESSION`, …) | no | SDK defaults | Honored by the OTLP HTTP exporter. |

## 6. Deploy steps

1. **1Password**: create item `Harness - Keys`, field `session_key` =
   `openssl rand -base64 32`. (The CNPG backup item already exists.)
2. **Prerequisites** §3.1–3.4 in home-ops (NetworkPolicy, A2A objects, agent
   roles, push decision), reconciled and verified with §3.5.
3. **Copy** `examples/deploy/` → `apps/ai/harness/`, register in
   `apps/ai/kustomization.yaml`, adapt §2 decisions (namespace/host/tags).
4. **Commit & push** home-ops; Flux reconciles:
   ```sh
   flux reconcile kustomization flux-system -n flux-system --with-source
   flux get kustomization harness -n ai
   ```
5. **Wait for the database** (first boot runs the seed Job, then recovery):
   ```sh
   kubectl -n ai get cluster harness-postgres -w   # "Cluster in healthy state"
   kubectl -n ai get job harness-postgres-seed     # Completed (first boot only)
   kubectl -n ai get secret harness-postgres-app   # exists
   ```
6. **Wait for the Keycloak client**:
   ```sh
   kubectl -n ai get keycloakclient harness        # Ready=True
   kubectl -n ai get secret harness-oidc-secret    # exists
   kubectl -n ai get keycloakauthenticationflow harness-browser  # Ready
   ```
7. **Wait for the pods**:
   ```sh
   kubectl -n ai get deploy harness-frontend harness-api harness-worker
   kubectl -n ai logs deploy/harness-api | head    # migrations applied, OIDC discovered
   ```
   The api runs goose migrations at startup (`HARNESS_AUTO_MIGRATE` default);
   the worker starts River and runs its own idempotent River migrations.
8. **Smoke-test from inside** (no login needed for health):
   ```sh
   kubectl -n ai port-forward svc/harness-api 18080:8080 &
   curl -s localhost:18080/healthz   # ok
   curl -s localhost:18080/readyz    # ok (DB reachable)
   kubectl -n ai port-forward svc/harness-worker 18081:8081 &
   curl -s localhost:18081/healthz   # ok
   curl -s localhost:18081/readyz    # ok
   ```
9. **Smoke-test through the edge**:
   ```sh
   curl -sI https://harness.home.mirceanton.com/healthz        # 200 (nginx)
   curl -s https://harness.home.mirceanton.com/api/config | jq .appName
   curl -s -o /dev/null -w '%{http_code}\n' https://harness.home.mirceanton.com/api/auth/login
   # 302 → Keycloak (Location starts with https://auth.home.mirceanton.com/realms/Homelab/...)
   ```
10. Run the **Checkpoint 1 live checks** (§7).

## 7. Checkpoint 1 live checks

Exact steps and expectations for the six boxes in
[tasks.md](../tasks.md#checkpoint-1--talk-to-an-agent). Browser steps assume
`https://harness.home.mirceanton.com`; users are Keycloak users in the `ai`
group (the access flow denies everyone else).

### Check 1 · Log in with Keycloak; another user sees none of your chats

1. Open the app in a private window → redirected to Keycloak → log in as
   user A (must be in group `ai`; a user outside it gets the flow's deny page).
2. Expect: back at `https://<host>/` signed in; DevTools → Application →
   Cookies shows `__Host-harness_session` (Secure, HttpOnly).
3. Start a chat with any ready agent (e.g. `cluster-doctor`), send "hello".
4. Log in as user B in a second private window (or another browser).
   Expect: **empty chat list** — none of A's threads.
5. Server-side proof of isolation (threads are owner-scoped in SQL):
   ```sh
   kubectl -n ai exec -it harness-postgres-1 -c postgres -- \
     psql -U postgres -d harness -c \
     "SELECT owner_id, count(*) FROM threads GROUP BY owner_id;"
   # two distinct owner_ids, one row each
   ```
6. Negative check: a user **not** in group `ai` cannot log in at all
   (deny flow), and `curl -s https://<host>/api/...` without a cookie returns
   401 from `auth.Require`.

If login loops: redirect URL mismatch (Keycloak client vs
`HARNESS_OIDC_REDIRECT_URL`), or the app is not https on that exact host
(`__Host-` cookie rejected). If A2A calls 401: audience scope missing (§3.3).

### Check 2 · Picker lists agents and teams, with icons; generic agent hidden

1. Open the agent picker in a new chat. Expect: the 9 agents in `ai-agents`
   (cluster-doctor, coordinator, firefly, home-assistant, mikrotik, navidrome,
   repo-engineer, streamarr, truenas — live list at the time of writing),
   with `coordinator` shown as a **team** (auto-detected from its
   `invoke_agent` binding).
2. Icons: every entry shows an icon tile. With no `icon-url` annotations yet,
   these are the generated initials tiles (name-derived colour) — that is the
   designed fallback. To check real icons, annotate one agent in
   homelab-gitops:
   ```yaml
   metadata:
     annotations:
       harness.mirceanton.com/icon-url: "data:image/svg+xml,..."   # or a public https URL
   ```
   Expect: the icon appears within ~60 s (resolution cache) without a restart.
   LAN-resolving https URLs fall back to initials (SSRF guard, §2).
3. API proof:
   ```sh
   # with a browser session cookie, or port-forward + login:
   curl -s https://<host>/api/harness.v1.AgentService/ListAgents -X POST \
     -H 'content-type: application/json' -H "Cookie: __Host-harness_session=<...>" -d '{}' | jq '.agents[] | {name, kind, iconUrl}'
   curl -s -o /dev/null -w '%{http_code}\n' https://<host>/api/agents/cluster-doctor/icon  # 200 (with cookie)
   ```
4. Hidden check: annotate any agent with
   `harness.mirceanton.com/hidden-from-catalog: "true"` → it disappears from
   the picker within seconds (list cache 5 s) and its icon URL returns 404.
   This is the mechanism that will hide the generic chat agent when it lands
   (T13, Checkpoint 2 — it does not exist in the cluster yet). Remove the
   annotation afterwards.

### Check 3 · A chat with homelab-team streams sub-agent findings live

`homelab-team` does not exist yet (§2). Either run this check against
`coordinator` (the existing gitops-domain team), or create `homelab-team`
first: a lead Agent with a `RemoteMCPServer` binding to
`http://kagent-controller.ai-system:8083/mcp` (tools `invoke_agent`,
`get_task`), a delegation prompt, and the
`harness.mirceanton.com/team-members` annotation — the exact pattern validated
in [S4](../spikes/s4.md) (`docs/spikes/s4/02-team.yaml`). Give users
`agent.ai-agents.homelab-team` (and `agent.ai-agents.coordinator` if using it).

1. New chat → pick the team → ask something that needs a member, e.g.
   "Check the cluster's node health and summarize" (coordinator delegates to
   `cluster-doctor`).
2. Expect **live streaming**: the lead's tokens arrive incrementally; the
   delegation appears as a tool-call part (`invoke_agent` with the member's
   `{namespace,name}`), then the member's findings arrive as the tool result
   and the lead synthesizes — all in the same open stream, no reload.
   Member calls run in-cluster through the controller MCP (S4), so findings
   stream as part of the lead's A2A stream.
3. Wire-level proof (same call the backend makes):
   ```sh
   curl -sN -H "Authorization: Bearer $TOKEN" -H 'A2A-Version: 1.0' \
     -H 'content-type: application/json' -H 'accept: text/event-stream' \
     https://a2a-gw.home.mirceanton.com/agents/ai-agents/coordinator \
     -d '{"jsonrpc":"2.0","id":1,"method":"SendStreamingMessage","params":{"message":{"role":"ROLE_USER","messageId":"m1","parts":[{"text":"Check node health"}]}}}'
   # frames arrive over minutes; function_call / function_response parts carry
   # metadata.kagent.dev/a2a/part-type (S4 evidence)
   ```
4. If the stream stalls and dies: check `responseIdle` on the A2A route policy
   (§3.2) — it must exceed the longest silent tool call.

Note (S2): approvals inside a team only propagate to the chat with the native
`subAgent` binding style; the controller-MCP style has the lead ask itself.
That is Checkpoint 3 territory, not a Checkpoint 1 failure.

### Check 4 · Closing the tab mid-run: the run finishes and shows on return

1. Start a run that takes a while (a team diagnosis, or ask an agent for a
   long multi-step task). While it is streaming, **close the tab**.
2. Expect: the task keeps running server-side — aborting the client stream
   does not cancel the Kagent task (S1, observed). The tracker keeps the
   projection updated; with push enabled (§3.4) Kagent wakes the harness on
   terminal/input-required states, otherwise the worker sweeper reconciles
   within 5 m.
3. Reopen the app after a minute → the thread shows the completed reply (or
   the live state if still running, resubscribed via `SubscribeToTask`).
4. Server-side proof while the tab is closed:
   ```sh
   kubectl -n ai exec -it harness-postgres-1 -c postgres -- \
     psql -U postgres -d harness -c \
     "SELECT id, state, updated_at FROM tasks ORDER BY updated_at DESC LIMIT 3;"
   # state advances to COMPLETED without any browser connected
   kubectl -n ai logs deploy/harness-worker | grep -i sweep | tail
   ```
5. Push-path proof (option A): `kubectl -n ai-system logs deploy/kagent-controller | grep -i push`
   shows deliveries to `https://harness.home.mirceanton.com/api/a2a/push/...`
   with 204 responses. A `private network` rejection there means §3.4 was not
   applied.

### Check 5 · History survives a reload and shows on a second device

1. With a few chats from check 1/3/4, hard-reload the page (Cmd-Shift-R).
   Expect: the thread list and full message history render from the database
   (history is server-side, not localStorage).
2. Log in as the same user on a second device/browser → same threads, same
   messages.
3. Proof:
   ```sh
   kubectl -n ai exec -it harness-postgres-1 -c postgres -- \
     psql -U postgres -d harness -c \
     "SELECT t.id, count(m.id) AS messages FROM threads t LEFT JOIN messages m ON m.thread_id=t.id GROUP BY t.id;"
   ```
4. Sessions survive pod restarts too (they are DB rows, the cookie only holds
   an encrypted session ID): `kubectl -n ai rollout restart deploy/harness-api`,
   reload → still signed in, history intact.

### Check 6 · Branding changes name, icon and CSS without a rebuild

1. Edit the ConfigMap in home-ops (`app/branding.configmap.yaml`), e.g.
   `appName: HomeLab Chat`, add a `custom.css` key (e.g.
   `:root { --accent: #ff6600; }`) and an `icon.svg` key. Commit → Flux
   reconciles the ConfigMap.
2. Wait for the kubelet to sync the mounted volume (up to ~1 min; ConfigMap
   volumes swap symlinks) plus the 5 s re-read cache. **No pod restart, no
   image rebuild.**
3. Reload the app → new name in the header/tab title, new icon, CSS applied.
   ```sh
   curl -s https://<host>/api/config | jq '{appName, customCssUrl}'
   curl -s https://<host>/api/branding/custom.css | head
   kubectl -n ai get deploy harness-api -o jsonpath='{.status.conditions[?(@.type=="Progressing")].lastUpdateTime}'
   # unchanged — no rollout happened
   ```
4. Direct proof of the hot-reload: the curl checks above are the proof — the
   api Deployment's rollout timestamp stays unchanged while the served config
   changes. (The distroless image has no shell or coreutils, so there is no
   `kubectl exec` file-level check; use `kubectl debug` with an ephemeral
   container if you ever need one.)

## 8. Troubleshooting quick table

| Symptom | Cause | Fix |
| --- | --- | --- |
| A2A 503 connection timed out | gateway → controller NetworkPolicy missing | §3.1 |
| A2A 401 | token lacks `aud: agentgateway` | audience scope on the login client (§3.3) |
| A2A 403 | user lacks `agent.<ns>.<name>` | role + mapping (§3.3) |
| Login redirect loop / no cookie | redirect URL mismatch, or not https on the exact host | §5 auth notes |
| Login denied for a valid user | not in `KeycloakGroup ai` | access component mapping |
| Push deliveries rejected (private network) | kagent `allowPrivateNetworks: false` | §3.4 option A |
| Runs finish only after ~5 m with tab closed | push disabled/failing; sweeper interval | §3.4, `HARNESS_A2A_RECONCILE_INTERVAL` |
| Stream dies during a silent tool call | `responseIdle` too short on the A2A route policy | §3.2 |
| Icons are initials despite annotation | icon URL is http, LAN-resolving, or fetch failed | public https or `data:` URL (§2); failures fall back by design |
| api CrashLoop at startup | DB not ready / wrong DSN / OIDC discovery failing | `kubectl logs`, §6 steps 5–7 |
| Branding edit not visible | volume sync (≤1 min) + 5 s cache; or edited the wrong key | wait, then §7 check 6 |

## 9. What was verified for this guide

Read-only against the live cluster (`admin@home` context) and public sources;
**no cluster writes** — server-side dry-runs only, in the throwaway
`harness-spikes` namespace (dry-run persists nothing):

- `helm pull oci://ghcr.io/bjw-s-labs/helm/app-template --version 5.4.0` +
  `helm template` of the reference values: **pass** (schema-validated; renders
  3 Deployments, 3 Services, SA + ClusterRole + ClusterRoleBinding, HTTPRoute,
  branding/emptyDir mounts; api automounts its SA token, frontend/worker do
  not; UIDs 65532/101 as rendered).
- `helm template --api-versions gateway.networking.k8s.io/v1/HTTPRoute` (Flux
  supplies cluster capabilities; without it the chart defaults to v1alpha2) +
  `kubectl apply --dry-run=server` of all 10 rendered objects: **pass**.
- Full render (app + the four home-ops components + cnpg prune patch +
  keycloak-access-flow client patch, Flux-style `${VAR}` substitution
  emulated) → `kubectl apply --dry-run=server`: **all 17 objects pass**,
  including `KeycloakClient` (confidential, standard flow, audience scope in
  `defaultClientScopes`, deny-flow alias), `KeycloakRole`/`RoleMapping`,
  CNPG `Cluster`/`Database`/`ObjectStore`/`ScheduledBackup`, both
  ExternalSecrets, HelmRelease, OCIRepository, NetworkPolicy, ConfigMaps and
  the seed Job. Only warning: CNPG's own `enablePodMonitor` deprecation
  (pre-existing in the home-ops component).
- Live reads: gateways + listeners, CRDs present, realm `homelab-utils` Ready,
  `agentgateway-audience` scope Ready, kagent 1.0.1 healthy, 9 agents in
  `ai-agents` (no team named `homelab-team`, no generic agent), prerequisites
  §3.1–3.2 **not yet applied**, `telemetry-collector.monitoring-system:4318`
  exists, envoy-internal `requestTimeout: 0s`.
- Image facts: frontend `USER nginx` → UID 101 (`docker run --entrypoint id`),
  backend distroless nonroot → 65532; kagent 1.0.1 chart `config.push` defaults
  (`allowHttp: false`, `allowPrivateNetworks: false`).
- Env surface: every `config.String` / `os.Getenv` reader on `main`
  (post-T12 merge) is in §5.

**Not verified here** (needs the owner's cluster changes): the real
Kagent-through-gateway path after §3.1–3.2 (the T09 spike validated it against
a stub), actual push delivery after §3.4, and the six live checks themselves —
they need the app deployed.
