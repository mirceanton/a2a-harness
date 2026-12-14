# AgentGateway reference config

Manifests for the AgentGateway (v1.8.1, `agentgateway.dev/v1alpha1`) side of the harness, to copy into home-ops (Flux, Kustomize). **This repo never applies them.** Everything uses the names and conventions of the gateway already running in `ai-system`; adapt the items under [What to adapt](#what-to-adapt).

What it gives the harness (decisions come from the spikes: [S1](../../docs/spikes/s1.md) A2A, [S3](../../docs/spikes/s3.md) per-tool approval, [S5](../../docs/spikes/s5.md) token exchange, [S6](../../docs/spikes/s6.md) credential injection):

- an A2A route to every Kagent agent and team, with stream timeouts and per-agent authorization by Keycloak role;
- the shape of a model route and of speech routes (transcription and text-to-speech), with per-model / per-capability role checks;
- an MCP server in **agent-credential** mode and one in **user-credential** mode (per-user token injected by the harness credential service, T25);
- the gateway half of agent-on-behalf-of-user calls (token forwarding, `azp` / `act.sub` rules), and the matching Keycloak objects.

Token exchange itself is done by the agents (T16); budgets belong to T31.

## Files

| Path | What it is |
| --- | --- |
| `kustomization.yaml` | The gateway objects below, referenceable from home-ops (`kubectl kustomize .` builds it). |
| `networkpolicy/kagent-controller-from-agentgateway.yaml` | Lets the gateway pods reach `kagent-controller:8083`. Without it A2A returns `503 connection timed out` (S1). Additive to `kagent-controller-ingress`. |
| `a2a/backend.yaml` | `AgentgatewayBackend` (`a2a`) to `kagent-controller:8083`. One backend for all agents. |
| `a2a/route.yaml` | `HTTPRoute` on the `a2a` listener for `/agents/`. The public `a2a-gw` route already sends that listener's traffic. |
| `a2a/policy-backend.yaml` | `passthrough` (the validated user token reaches Kagent, S5) and `requestTimeout: 30m`. |
| `a2a/policy-route.yaml` | `traffic.timeouts` (`request` 30m, `responseIdle` 10m) for long streams. |
| `a2a/policy-authz.yaml` | CEL: realm role `agent.<ns>.<name>` required per agent or team (and its card). |
| `models/example-model.yaml` | Shape of an `AgentgatewayModel` with the per-model role check (`model.<name>` on client `agentgateway`). |
| `speech/backend.yaml`, `route.yaml`, `policy.yaml` | OpenAI-compatible `/v1/audio/transcriptions` and `/v1/audio/speech` as passthrough routes, upstream key, roles `audio.transcribe` / `audio.speak`. |
| `speech/optional/envoy-route-llm-gw.yaml` | Optional edge route so speech is reachable on `llm-gw` next to chat (one OpenAI base URL). Not validated. |
| `mcp/agent-credential.yaml` | MCP server with a static agent key (Secret) and role-based tool access (`mcp.<target>`, `tool.<target>.<tool>`). |
| `mcp/user-credential.yaml` | MCP server in user mode: `backend.extAuth.http` to the credential service, fail-closed, response-driven cache TTL, `403 not_connected` contract. |
| `mcp/referencegrant-credentials.yaml` | `ReferenceGrant` letting the user-mode policies (`ai-system`, `development`) reference the credential Service in the harness namespace. |
| `mcp/credential-service.yaml` | Service `harness-credentials` (hook port 8082 of the harness API pods) and the NetworkPolicy admitting only the gateway pods (T25). |
| `mcp/user-credential-github.yaml` | A second route `/mcp/github-user` to the live GitHub MCP server in user mode; the app-token route stays. Not in the kustomization. |
| `mcp/user-echo/` (own kustomization) | User-mode echo MCP server for the live check: returns the scheme and a SHA-256 prefix of the credential it received. |
| `mcp/optional/tool-deny.yaml` | Gateway-level deny of named tools (S3 defense in depth). Not in the kustomization. |
| `auth/on-behalf-of.yaml` | Only listed agents acting for a user (`act.sub` = `azp`) may call the user-mode MCP route. |
| `auth/jwt-reference.yaml` | The Gateway-wide `jwt` policy that already exists. Reference only, **do not apply**. |
| `observability/tracing-usage.yaml` | The tracing change other-client usage attribution needs (#107): keep the `jwt.sub` span attribute and add `jwt.azp`. Reference only, **do not apply**: the live policy is gateway-wide and owned by home-ops. |
| `keycloak/` (own kustomization) | hostzero operator objects: roles, a template agent client with token exchange enabled + `act` mapper, audience mapper on the login client (generic agent). |
| `generic-agent/` (own kustomization) | The generic chat agent (T16): its Keycloak client (token exchange, `act` mapper, role `agent.ai-agents.generic-agent`), egress policy (Keycloak, `llm-gw`, `mcp-gw`; injects the client credential), and the Kagent BYO `Harness` / `WorkerPool` / `Agent` with the hide-from-catalog label. `echo/` is an optional MCP fixture that returns the token claims it sees. See `agents/generic/README.md` for the agent itself. |
| `test/` | How this was verified: `validate.sh`, a stub upstream and test identities. See [Verified](#verified). |

## What to adapt

- **Namespaces:** objects live in `ai-system` (the gateway's namespace; `AgentgatewayModel`s must be there, the `llm` listener only accepts `Same`). The credential hook is the harness API pods' second listener (`HARNESS_EXTAUTH_ADDRESS`, port 8082), exposed by Service `harness-credentials` in the harness namespace (`ai`); see `mcp/credential-service.yaml`. Keycloak objects use `ai-system` / `ai-agents` like the existing ones.
- **Hostnames:** none are set. Routes attach to the existing listeners (`a2a`, `mcp`) and inherit the public hostnames `a2a-gw` / `mcp-gw` from the existing Envoy routes. Edit `speech/optional/` and the examples below if yours differ.
- **Upstreams and secrets:** `models/example-model.yaml` (`baseURL`, secret `example-token`), `speech/backend.yaml` (`host`/`port` of your speech server) and `speech/policy.yaml` (Secret `speech-token`, key `Authorization` holding `Bearer <key>`), `mcp/agent-credential.yaml` (host, Secret `example-agent-mcp-secret`, key `api_key`).
- **Names:** `example-agent`, `example-user`, `example-model` are placeholders; the MCP target name is the `<target>` in the roles `mcp.<target>` / `tool.<target>.<tool>`. One copy of the MCP files per server; each server declares in Git whether it uses agent mode (secretRef) or user mode (extAuth), never both.
- **Role names** (conventions already in the realm, plus new ones): `agent.<ns>.<name>`, `audio.transcribe`, `audio.speak`, `mcp.<target>`, `tool.<target>.<tool>`, client roles `model.<name>` on `agentgateway`. See `keycloak/roles.yaml`.
- **Credential hook (T25):** `x-secret` in the user-mode policies is the placeholder `${HARNESS_EXTAUTH_SECRET}`; Flux substitutes it from a Secret, and the harness reads the same value as `HARNESS_EXTAUTH_SECRET`. `mcp/user-credential-github.yaml` (not in the kustomization) adds a second, user-mode route `/mcp/github-user` to the live GitHub MCP server (the existing `/mcp/github` route is untouched) and `mcp/user-echo/` is a fixture for the live check. Details: `docs/deploy/checkpoint-5.md`.
- **Agent client ids** in `auth/on-behalf-of.yaml` and the agent / login clients in `keycloak/`.
- **`failureMode: FailClosed`** on the credential hook must stay. `FailOpen` would forward the call with no user credential.

## Apply order

1. **Keycloak** (`keycloak/`): roles, then the agent clients / mappers. Re-sync an agent's token secret after its client is `Ready` (S3 found a token race). Assign roles to users or groups with `KeycloakRoleMapping`.
2. **`networkpolicy/`** before anything that depends on A2A.
3. **Gateway objects** (`kustomization.yaml`): backends and routes first or together. Policies attach by `targetRefs`, so order doesn't matter, but `kubectl get agentgatewaypolicy -A` should show `Accepted` and `Attached` for each.
4. **Secrets** (SOPS) referenced above, **before** the policies that use them.
5. **Credential hook (T25)**: the harness release with `HARNESS_EXTAUTH_SECRET`, `mcp/credential-service.yaml` and `mcp/referencegrant-credentials.yaml` in its namespace before using user-mode servers.
6. Optional: `speech/optional/`, `mcp/optional/`.

## Try each route type

Get a token. For a human user, device flow on the existing public client `agentgateway-cli`:

```sh
KC=https://auth.home.mirceanton.com/realms/Homelab/protocol/openid-connect
D=$(curl -s $KC/auth/device -d client_id=agentgateway-cli -d scope="openid agentgateway-audience")
echo "$D" | jq -r '.verification_uri_complete'          # open it, log in
TOKEN=$(curl -s $KC/token -d grant_type=urn:ietf:params:oauth:grant-type:device_code \
  -d client_id=agentgateway-cli -d device_code=$(echo "$D" | jq -r .device_code) | jq -r .access_token)
```

The user needs the matching roles (below). Tokens last 5 minutes. For agent-on-behalf-of calls, exchange the user token as the agent client (S5 recipe: `grant_type=urn:ietf:params:oauth:grant-type:token-exchange`, `audience=agentgateway`).

```sh
A2A=https://a2a-gw.home.mirceanton.com; MCP=https://mcp-gw.home.mirceanton.com; LLM=https://llm-gw.home.mirceanton.com
AUTH="Authorization: Bearer $TOKEN"

# A2A: card (needs role agent.ai-agents.cluster-doctor)
curl -s -H "$AUTH" $A2A/agents/ai-agents/cluster-doctor/.well-known/agent-card.json | jq .name

# A2A: streaming turn (A2A v1.0; header is required by Kagent)
curl -sN -H "$AUTH" -H 'A2A-Version: 1.0' -H 'content-type: application/json' -H 'accept: text/event-stream' \
  $A2A/agents/ai-agents/cluster-doctor \
  -d '{"jsonrpc":"2.0","id":1,"method":"SendStreamingMessage","params":{"message":{"role":"ROLE_USER","messageId":"m1","parts":[{"text":"Say hello"}]}}}'

# model chat completion (needs client role model.deepseek-v4.1-flash on agentgateway)
curl -s -H "$AUTH" -H 'content-type: application/json' $LLM/v1/chat/completions \
  -d '{"model":"deepseek-v4.1-flash","messages":[{"role":"user","content":"hi"}]}' | jq -r '.choices[0].message.content'

# MCP: initialize, then tools/list on the same session (needs realm role mcp.example-agent)
H=(-H "$AUTH" -H 'content-type: application/json' -H 'accept: application/json, text/event-stream')
SID=$(curl -si "${H[@]}" $MCP/mcp/example-agent -d '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"curl","version":"1"}}}' \
  | tr -d '\r' | awk 'tolower($1)=="mcp-session-id:"{print $2}')
curl -s "${H[@]}" -H "mcp-session-id: $SID" $MCP/mcp/example-agent -d '{"jsonrpc":"2.0","method":"notifications/initialized"}'
curl -s "${H[@]}" -H "mcp-session-id: $SID" $MCP/mcp/example-agent -d '{"jsonrpc":"2.0","id":2,"method":"tools/list"}'

# transcription and speech (roles audio.transcribe / audio.speak)
curl -s -H "$AUTH" -F file=@sample.wav -F model=whisper-1 $A2A/v1/audio/transcriptions
curl -s -H "$AUTH" -H 'content-type: application/json' $A2A/v1/audio/speech -o out.wav \
  -d '{"model":"tts-1","input":"Hello","voice":"alloy"}'
# on the llm-gw hostname instead, once speech/optional/envoy-route-llm-gw.yaml is applied: $LLM/v1/audio/...
```

User-mode MCP (`/mcp/example-user`): call it with an **agent's exchanged token**. A plain user token gets `403` from `auth/on-behalf-of.yaml`, and a user without a stored token gets the credential service's `403` with header `x-harness-error: not_connected`.

## Behaviour to know (all observed, see Verified)

- **The gateway strips the caller's `Authorization` after validating it.** Backends see no token unless the backend has `backend.auth.passthrough` (the A2A backend does). Agent-mode MCP servers get only the agent's static key; user-mode servers get the user's own token from the credential service. The user's Keycloak JWT never reaches an MCP server.
- **CEL `request.path` is the original path** (before any `URLRewrite`), so the A2A rule parses `/agents/{ns}/{name}` with `split("/agents/")`, which also works behind a prefix.
- **Refusals happen at the gateway:** `403` for A2A and speech routes without the role, a JSON-RPC error for MCP tools (tools a user may not call are also hidden from `tools/list`). Models use the same pattern as the deployed ones (not exercised, see Not verified).
- **Credential hook:**
  - It runs on every HTTP request of an MCP session (`initialize` included), repeating the client's method (`POST`) on the call to the credential service at `path` (`/check/<server>`); the service must accept any method.
  - It receives only the headers built in `addRequestHeaders` (no `Authorization`, no body): `x-sub`, `x-azp`, `x-act`, `x-mcp-method`, `x-mcp-tool`, `x-secret`.
  - Its answer is passed to the MCP client unchanged when it isn't `200`. If the service is down the client gets `500` with JSON-RPC `-32603 "failed to send message"` (FailClosed).
  - The cache stores denials too, so the service must answer `x-cache-ttl: 0s` for them (and e.g. `30s` for grants; that is also how long a removed token keeps working).
  - The service cannot see the upstream's own 401 (the hook runs before the call). That 401 reaches the MCP client; T25 marks tokens Expired from reports of it or from "Test" calls (S6).
- **Timeouts:** `traffic.timeouts.responseIdle` is what cuts a stalled stream (3 s with 5 s gaps: stream ended after 1 event). `backend.http.requestTimeout` did not cut a 20 s stream (it bounds the wait for response headers, i.e. unary `SendMessage` that waits for the task). Keep both generous: a silent tool call can go minutes without an SSE frame.
- **Tool deny + role allow** can sit on one backend as two policies: both applied (denied tool hidden and refused, allowed tool and the static key still work).
- **A team lead calling a member** carries the user's exchanged token, so the user's roles are checked for the member too: give users `agent.<ns>.<member>` as well, or enable the optional rule in `a2a/policy-authz.yaml`.

## Verified

`test/validate.sh` (needs `KUBECONFIG` for the cluster and `curl`; touches only `harness-spikes`, names `spike-t09-*`, paths `/spike-t09-*`, creates test Keycloak users / roles / clients and deletes them again):

| What | How | Result |
| --- | --- | --- |
| Every manifest in this folder (31 objects, incl. Keycloak CRs, NetworkPolicy, model, ReferenceGrant, optional files) | `test/validate.sh dry-run`: server-side dry-run, namespaces rewritten | pass |
| `kubectl kustomize .` and `keycloak/` build | same | pass |
| A2A card, unary and streaming through the gateway, per-agent authz (role / no role / other agent / no token), SSE not buffered, 20 s stream with 5 s gaps, `passthrough` delivers the token (`sub`, `azp`, `act.sub`) | `test/validate.sh test` against the **stub** upstream (rendered copy of `a2a/`) | pass |
| Speech: transcription (multipart) and speech, role checks, upstream key instead of the user JWT | stub upstream | pass |
| MCP agent mode: initialize, prefixed `tools/list`, static key reaches the server, role denial, denied tool hidden and refused | stub MCP | pass |
| MCP user mode: plain user token refused, not-connected 403 contract, connected user's token reaches the server, a second user stays not connected | stub MCP + stub credential store (S6 contract) | pass |
| `responseIdle` cuts a stalled stream; `requestTimeout` does not cut a streaming body | temporary changes to the test policies | observed |

**Not verified (needs the owner's cluster change or something not available here):**

- **The real Kagent controller through the gateway.** Needs the NetworkPolicy, which the spike rules forbid creating in `ai-system`; the A2A tests ran against the stub. The backend/route are the S1 proposal, which was proven up to the gateway pod. After applying, run the card and streaming curls above and expect the same results.
- **Models.** `AgentgatewayModel` can only live in `ai-system` (listener `llm` accepts `Same`), so the example is dry-run only. Its shape is a copy of the deployed models.
- **Speech with a real speech server**, and the optional Envoy route on `llm-gw`.
- **`ReferenceGrant`** for the cross-namespace credential Service: modelled on the existing `telemetry-collector-agentgateway` grant, not exercised (the stub lived in the policy's namespace).
- **Real MCP clients** (Python ADK, Kagent) reading the `403 not_connected` response; only curl was used (S6).
- **Real token exchange by an agent in the cluster** (T16): the test exchanged with `curl`; the exchanged token's claims and the gateway rules were exercised.
- **Other-client usage attribution (#107).** The harness pipeline is tested against a disposable ClickHouse, but the live gateway tracing policy removes `jwt.sub` and emits no `azp`, so other-client traffic stays unattributed until the owner applies `observability/tracing-usage.yaml` in home-ops. The attribute names are the gateway's documented defaults (`jwt.sub`) and a CEL custom attribute (`jwt.azp`); not exercised against the live gateway.
