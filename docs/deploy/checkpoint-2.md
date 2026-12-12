# Checkpoint 2 deploy guide · Chat with models

Start with the [Checkpoint 1 deployment](checkpoint-1.md).

## Attachments (T13)

Set these variables on the API. If either the endpoint or bucket is unset,
the API still starts and the composer disables Attach.

The API container needs a writable `/tmp` (for example, an `emptyDir` mount)
for multipart uploads larger than 1 MiB.

| Environment variable | Value or default |
| --- | --- |
| `HARNESS_S3_ENDPOINT` | `https://s3.eu-central-003.backblazeb2.com` |
| `HARNESS_S3_REGION` | `eu-central-003` |
| `HARNESS_S3_BUCKET` | `mirceanton-harness-attachments` |
| `HARNESS_S3_ACCESS_KEY` | Backblaze application key ID |
| `HARNESS_S3_SECRET_KEY` | Backblaze application key secret |
| `HARNESS_S3_PATH_STYLE` | `true` (default); `false` uses a bucket-prefixed hostname |
| `HARNESS_S3_INLINE_LIMIT_BYTES` | `1048576` (1 MiB); larger files use presigned GET URLs |
| `HARNESS_S3_UPLOAD_LIMIT_BYTES` | `33554432` (32 MiB) per file |
| `HARNESS_S3_PRESIGN_TTL` | `15m` |

Every setting also accepts a `_FILE` variant that takes precedence. Mount the
credentials from the 1Password vault `kubernetes-home-ops-cloud`, item
`Backblaze - Harness Attachments`: `username` is the access key ID and
`password` is the secret.

Cloud-terraform PR #77 provisions the bucket with a lifecycle that hides
objects after 30 days and deletes them one day after hiding. Chat history
retains the file metadata and shows **Expired** once the object is no longer
available. Presigned URL expiry is separate from object retention.

With storage enabled, model chats can attach files. An agent card must
advertise a mode other than `text` or `text/plain` to accept files; Kagent
v1alpha3 cards advertise only `text`.

## Generic chat agent (T16)

Model chats run on the generic agent, a Kagent BYO agent that builds the model
client and MCP toolsets for each message and calls the gateway as the signed-in
user. Its contract is `agents/generic/README.md`.

1. **Image.** `images.yml` pushes `ghcr.io/mirceanton/a2a-harness/generic-agent`.
   A Kagent Harness needs the image pinned by digest.
2. **Manifests.** Copy `examples/agentgateway/generic-agent/` into
   `apps/ai-agents/` (home-ops) and adapt it: the image digest in `kagent.yaml`,
   the model and MCP allowlists in its `env` (`GENERIC_AGENT_ALLOWED_MODELS`,
   `GENERIC_AGENT_ALLOWED_MCP_SERVERS`), and the hostnames in `egress-policy.yaml`.
   It creates the `harness-generic-agent` Keycloak client (token exchange on, the
   `act.sub` mapper, a generated secret), the egress policy that lets the sandbox
   reach Keycloak, `llm-gw` and `mcp-gw` (and puts the client credential on token
   requests), and the `Harness` / `WorkerPool` / `Agent` named `generic-agent`
   in `ai-agents`. Apply `keycloak.yaml` first and wait until the client is `Ready`.
3. **The Agent is hidden from the catalog** by the
   `harness.mirceanton.com/hidden-from-catalog` label and annotation. Check
   `kubectl get agent generic-agent -n ai-agents` is `Ready` and its
   `EgressPoliciesApplied` condition is `True`.

**Attachments need the B2 origin in the egress policy.** The backend sends files over
1 MiB as presigned B2 URLs, and kagent-adk's model wrapper forwards only text and
inline images, so the agent downloads each URL itself (`attachments.py`). In the live
`EgressPolicy` (`apps/ai-agents/kagent-generic-agent/…` in home-ops) add one
destination, with no `authentication` (the URL is signed):

```yaml
  - origin: https://s3.eu-central-003.backblazeb2.com
```

It must be the endpoint the backend presigns against. Without it, files over 1 MiB
are reported to the model and the user as "could not
be passed to the model: downloading it failed", not dropped.

## Generic chat in the backend (T17)

New settings on the **api** pod (each also accepts `_FILE`):

| Environment variable | Meaning |
| --- | --- |
| `HARNESS_GENERIC_MODELS` | The models on offer. Comma-separated IDs, or a JSON array `[{"id","name","description"}]` for display names. Model chats are off while it is empty. |
| `HARNESS_GENERIC_MCP_SERVERS` | The MCP servers on offer, same format, plus `credentialMode` (`agent` or `user`) per entry. |
| `HARNESS_GENERIC_AGENT` | `namespace/name` of the Agent, default `ai-agents/generic-agent`. |
| `HARNESS_GENERIC_SYSTEM_PROMPT` | Optional system prompt sent with every turn; the agent's default applies when empty. |

**One allowlist, two places.** The lists above are what users see and what the
backend accepts (anything else is `InvalidArgument`). The agent keeps its own
copy as a guard. Everything in the harness lists must also be in the agent's
`GENERIC_AGENT_ALLOWED_MODELS` / `GENERIC_AGENT_ALLOWED_MCP_SERVERS`, or the turn
fails with `model_not_allowed` / `mcp_server_not_allowed`. Keep both in the same
home-ops change. The backend does not read AgentGateway's CRDs: a gateway model
is not necessarily one the owner wants offered in chat, and the lists need display
names.

The backend sends each turn to `/agents/ai-agents/generic-agent` through `a2a-gw`
with the user's token as the bearer and the turn's config in the message
metadata. Nothing else changes in the harness deployment: the api service account
already reads Agents, and the generic agent is hidden from the agent catalog.

### Keycloak changes (home-ops)

1. **Audience mapper on the harness login client.** The agent can only exchange a
   token whose `aud` contains its own client id (`Client is not within the token
   audience` otherwise; every model chat then fails with `token_exchange_failed`).
   Add `examples/agentgateway/keycloak/login-client-audience.yaml` next to the
   `harness` `KeycloakClient` (`clientRef: harness`, namespace `ai`, the same namespace
   as that client), with `included.client.audience: harness-generic-agent`. Users
   must sign in again to get the new token.
2. **Role to call the agent.** `agent.ai-agents.generic-agent` (created in
   `generic-agent/keycloak.yaml`) is required by the A2A authorization policy.
   Map it to the `ai` group with a `KeycloakRoleMapping`, like the other agent roles.
3. **Roles for what the agent calls.** The exchanged token carries the user's
   roles, so the gateway's existing checks apply as for any user: `model.<name>`
   (client roles on `agentgateway`) for each model in `HARNESS_GENERIC_MODELS`, and
   `mcp.<server>` / `tool.<server>.<tool>` for each MCP server. Map them to `ai`
   (or the groups that may use them). A model chat on a model the user lacks the
   role for fails with `upstream_forbidden`.

### Gateway policy

- **A2A authorization (`a2a/policy-authz.yaml`).** The generic agent is called by
  the harness login client only, so a rule requiring `jwt.azp == "harness"` on the
  `/agents/` route stays correct. The agent itself never calls `a2a-gw` (it calls
  `llm-gw` and `mcp-gw`), so nothing in that policy needs to allow
  `harness-generic-agent`. Do not add the agent's client to it.
- **Model and MCP routes.** They authorize on the user's roles in the token, which
  the exchanged token still carries. Do **not** require `azp == "harness"` there:
  every call from a model chat has `azp` = `act.sub` = `harness-generic-agent`.
  User-mode MCP servers' `auth/on-behalf-of.yaml` already lists
  `harness-generic-agent`.
- **MCP servers that read the token** (the echo fixture, any server verifying the
  caller) need `backend.auth.passthrough: {}`; agent-mode servers (static key) and
  user-mode servers (credential service) do not.

### Checkpoint 2 live checks

1. Deploy as above; sign out and in. Decode a token with `jwt` or similar and
   check `aud` includes `agentgateway` and `harness-generic-agent`.
2. **Agent reachable.** `GET /agents/ai-agents/generic-agent/.well-known/agent-card.json`
   through `a2a-gw` with your token returns the card. 403: role in step 2 missing;
   503: the NetworkPolicy of Checkpoint 1.
3. **Pickers.** The composer lists the configured models and MCP servers.
4. **Chat with a model, no tools.** A reply streams. A failure `token_exchange_failed`
   with "not within the token audience" means the audience mapper is missing.
5. **Tools run as you.** Deploy `generic-agent/echo/`, add `echo` to both
   allowlists, create the `mcp.echo` role and map it to yourself. Ask a model chat
   with the echo server to call `echo_whoami`: the result shows `sub` = your user id and
   `azp` = `act.sub` = `harness-generic-agent`. Check the same claims carry your
   realm roles (`realm_access`) and `resource_access.agentgateway` roles; the gateway's
   role checks depend on them.
6. **Allowlist.** Send a model or MCP server ID outside the lists (for example
   with the Connect RPC directly): refused, nothing reaches the agent. Also add one
   to the backend list only and confirm the turn fails with `model_not_allowed`.
7. **Change the model between turns** in one chat; both replies come, history is kept.
8. **Not connected.** Select a user-mode MCP server you have not connected: the chat
   shows the Connect notice (`not_connected`, with the app id). An expired upstream
   token shows "Reconnect" (`upstream_unauthorized`).
9. **`@agent`.** `@cluster-doctor hi` as the first message of a new chat targets that
   agent; a leading `@` later in a started chat is plain text.
10. **Attachments.** Attach a file in a model chat (it reaches the agent as a file
    part). Attach is disabled for an agent whose card accepts only text.
    Also try an image over 1 MiB and a text file or PDF: the model must read them (a
    notice "could not be passed to the model" means the egress policy lacks B2).
