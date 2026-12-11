# Generic chat agent

A Google ADK agent served over A2A v1.0 as a **Kagent BYO harness** (Kagent 1.0.1). The backend (T17) sends model chats to it. Each message carries the model, MCP servers and system prompt to use; the agent builds the model client and MCP toolsets for that turn and calls them through AgentGateway **as the signed-in user**.

## Decision: how the agent gets the user's token (S5, open item 3)

**Kagent forwards the caller's `Authorization` header to a BYO runtime. The backend sends the user's token as the normal `Authorization: Bearer <user JWT>` header of the A2A request, and nothing goes in message metadata.**

Evidence (Kagent source at tag `v1.0.1`, the version the cluster runs):

1. The controller's A2A gateway authenticates each request with the configured provider. In `insecure` mode (the cluster's mode) `InsecureAuthenticator.Authenticate` keeps the request's `Authorization` header (`go/core/internal/httpserver/auth/authn.go`).
2. To call the runtime, `upstreamAuthInterceptor` (`go/core/internal/a2agateway/runtime.go`) asks the provider for `UpstreamAuth`, which is `auth.ForwardCredential`: it sets `Authorization: Bearer <the caller's token>` (and `X-User-Id`) and the gateway copies those headers to the runtime as A2A gRPC metadata.
3. The Python runtime (`kagent-adk`) turns the gRPC metadata into `call_context.state["headers"]`, and `extract_bearer_token` reads it there. `tests/test_byo_headers.py` runs that step.
4. The header is not stored: it is gRPC metadata, not part of the task, message or history, so the token never lands in Kagent's task history (the cost of the metadata alternative).

The path between the backend and Kagent is `a2a-gw` (AgentGateway). The gateway strips `Authorization` after validating it, unless the backend has `backend.auth.passthrough` (S5); `examples/agentgateway/a2a/policy-backend.yaml` has it. If the A2A route does not forward the header, the agent answers `unauthenticated`.

Fallback, not implemented: if live verification (below) shows the header does not arrive, the backend would pass the token in message metadata and the agent would read it there. That is a small change in `executor.py` (`_prepare`), but the token would be stored in Kagent's task history and logs. Do not add it unless needed.

**Limit.** The user token lives 300 s (Keycloak default) and the exchanged token the same. The agent exchanges once per user token and reuses the result until 30 s before it expires, but it cannot renew it: a turn that needs the gateway after the user token's expiry gets `upstream_unauthorized`. The backend sends a fresh user token with each message.

## What T17 sends

One A2A `SendMessage` / `SendStreamingMessage` per turn to `https://a2a-gw.../agents/ai-agents/generic-agent` (the Agent resource name, namespace `ai-agents`), with:

- `Authorization: Bearer <the user's Keycloak access token>`. Its `aud` must contain the agent's client id `harness-generic-agent` (login-client audience mapper, `examples/agentgateway/keycloak/login-client-audience.yaml`) and `agentgateway`. It must be the original user token, not an exchanged one: tokens with an `act` claim are refused.
- `A2A-Version: 1.0`.
- The turn's config in the **message metadata**, under one key:

```json
{
  "message": {
    "messageId": "…",
    "role": "ROLE_USER",
    "parts": [{"text": "What is the weather like?"}],
    "metadata": {
      "harness.mirceanton.com/chat-config": {
        "model": "deepseek-v4.1-flash",
        "mcpServers": ["utils", "exa"],
        "systemPrompt": "You are a concise assistant."
      }
    }
  }
}
```

| Field | Type | Meaning |
| --- | --- | --- |
| `model` | string, required | A model name on `llm-gw`. Must be in the agent's allowlist. |
| `mcpServers` | string array, optional (default none) | Server names; the agent calls `<mcp base URL>/<name>` on `mcp-gw`. Each must be in the allowlist and match `[a-z0-9-]+`. Order is kept, duplicates dropped. Tool names reach the model prefixed `<server>_`. |
| `systemPrompt` | string, optional | Replaces the deployment default prompt. At most 32,000 characters. `{braces}` are literal. |

Send the config on **every** user message: it applies to that turn only, so the model and servers can change between turns. Unknown fields, a missing `model` or wrong types fail the turn with `invalid_request`. The conversation history stays with Kagent's session (`contextId`), so a model change keeps the history.

## Results and errors

Success is a normal A2A task: the reply is in artifact updates and the task ends `TASK_STATE_COMPLETED`.

Every refusal ends the task in **`TASK_STATE_FAILED`**. The status message has two parts: a text part (readable, safe to show) and a data part `{"error": {...}}`:

```json
{"error": {"code": "not_connected", "message": "gh is not connected: connect it in Connected apps first",
           "server": "gh", "connect_url": "https://harness.example/profile/connected-apps?connect=gh"}}
```

The final status update also carries `metadata["harness.mirceanton.com/errors"]`, a list of every structured error seen in the turn. A turn can end `COMPLETED` with entries there: an MCP tool that gets a 401 or 403 in the middle of a turn is reported to the model as a tool error, so the model answers, and the entry is how the backend learns of it.

| `code` | When | Extra fields |
| --- | --- | --- |
| `invalid_request` | metadata missing or malformed | |
| `model_not_allowed` | model not in the allowlist | |
| `mcp_server_not_allowed` | server not in the allowlist | `server` |
| `unauthenticated` | no bearer token reached the agent, or it is not a JWT | |
| `delegated_token_refused` | the token already has an `act` claim | |
| `token_exchange_failed` | Keycloak refused or was unreachable; the message carries Keycloak's `error: description` (for example `Client is not within the token audience`) | |
| `not_connected` | an MCP server answered HTTP 403 with `x-harness-error: not_connected` (S6) | `server`, `connect_url` (from the response body) |
| `upstream_unauthorized` | the gateway or an MCP server answered 401 (an expired upstream token: T25 marks the app Expired) | `server` for MCP; none for the model route |
| `upstream_forbidden` | 403 from the gateway without the not-connected header (missing `model.*` / `mcp.*` role) | `server` for MCP |
| `mcp_unavailable` | an MCP server could not be reached or initialised | `server` |

The agent opens every selected MCP session before it calls the model. Otherwise ADK drops a toolset that fails to load and answers without it, which would hide `not_connected` from the user.

## Identity on every gateway call

For each turn the agent takes the bearer token from the A2A request, checks that it carries no `act` claim, and exchanges it at Keycloak (RFC 8693 Standard Token Exchange) as its own confidential client `harness-generic-agent`, with `audience=agentgateway`. The result has `sub` = the user, `azp` = the agent and, from a hardcoded-claim mapper on the client, `act.sub` = the agent. It is sent as `Authorization: Bearer` on every model and MCP request of the turn. Results are cached per user token (SHA-256 key, bounded to 1024 entries) until 30 s before they expire; concurrent turns share one exchange. Tokens are never logged or put in errors. Keycloak setup: `examples/agentgateway/generic-agent/keycloak.yaml`.

The client secret is not in the pod: a Kagent Harness only takes literal env values. The agent sends `Authorization: Basic kagent-credential-injected` to the token endpoint, and the sandbox's egress gateway replaces it with the real `Basic base64(client_id:client_secret)` from a Secret (`egress-policy.yaml`). `GENERIC_AGENT_CLIENT_AUTH=secret` + `GENERIC_AGENT_CLIENT_SECRET` sends the secret in the form instead (local runs, tests).

## Configuration

Environment variables (see `settings.py`):

| Variable | Required | Meaning |
| --- | --- | --- |
| `GENERIC_AGENT_LLM_BASE_URL` | yes | OpenAI-compatible base URL, e.g. `https://llm-gw.home.mirceanton.com/v1` |
| `GENERIC_AGENT_MCP_BASE_URL` | yes | MCP server `x` is served at `<this>/x`, e.g. `https://mcp-gw.home.mirceanton.com/mcp` |
| `GENERIC_AGENT_ALLOWED_MODELS` | yes | Comma-separated allowlist. Empty is refused at startup. |
| `GENERIC_AGENT_ALLOWED_MCP_SERVERS` | no | Comma-separated allowlist; empty means no MCP servers. |
| `GENERIC_AGENT_TOKEN_URL` | yes | Keycloak token endpoint |
| `GENERIC_AGENT_CLIENT_ID` | yes | This agent's Keycloak client |
| `GENERIC_AGENT_CLIENT_AUTH` | no | `egress` (default) or `secret` |
| `GENERIC_AGENT_CLIENT_SECRET` | with `secret` | |
| `GENERIC_AGENT_GATEWAY_AUDIENCE` | no | default `agentgateway` |
| `GENERIC_AGENT_DEFAULT_SYSTEM_PROMPT` | no | used when a message has no `systemPrompt` |

The allowlists are the agent's own guard. Authorization at the gateway (`model.<name>`, `mcp.<server>` roles of the user) still applies on top, so a model on the allowlist the user may not use answers `upstream_forbidden`.

## Run and test

```sh
make agent-lint agent-test agent-build         # from the repo root: ruff, pytest, uv build
cd agents/generic && uv run pytest
```

`harness-generic-agent local` serves plain A2A JSON-RPC on `/` with in-memory sessions, no Kagent needed (same env variables). `harness-generic-agent serve` is the Kagent BYO mode (`spec.workload.command` of the Harness): it materializes the revision into `/config`, loads the compiled config and card, and serves the private A2A gRPC contract with the Kagent TaskStore, through `kagent-adk`'s `KAgentApp`.

The tests run the whole agent over A2A against a fake Keycloak and a fake gateway served on local ports (`tests/mocks.py`, a scripted OpenAI route and real MCP servers), so the real HTTP clients are exercised: per-request config, allowlists, the exchange (secret and egress modes, caching, `act` refusal, failures), the exchanged token on model and MCP calls, and the error mapping.

`kagent-adk` 1.0.1 needs `kagent-proto`, which Kagent does not publish to PyPI; `pyproject.toml` takes it from the `v1.0.1` git tag (`git` is needed to build the image). Python 3.12.

## Deploy

Manifests: `examples/agentgateway/generic-agent/`. The image is `ghcr.io/mirceanton/a2a-harness/generic-agent`; a Harness needs it pinned by digest. The Agent carries the label and annotation `harness.mirceanton.com/hidden-from-catalog: "true"`, which `backend/internal/agents/catalog` already honours.
