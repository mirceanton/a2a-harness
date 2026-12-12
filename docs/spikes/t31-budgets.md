# T31 · Token budgets: read-only investigation

## Question

Can the deployed AgentGateway enforce per-user LLM token budgets, including
work delegated by the existing Kagent teams, and return a recognizable error?

## Answer

The gateway supports a remote Envoy rate-limit service and token descriptors,
but the required per-user attribution is **not true for all existing agents**.
The generic agent exchanges the user's token, preserving `sub`; the existing
Kagent agents use agent-owned model credentials and the coordinator delegates
through unauthenticated controller MCP. S4 explicitly observed that member
calls run under the member's identity. A global `jwt.sub` policy would therefore
allocate agent-service-account budgets, shared by different users, rather than
the requested budgets. Do not deploy that policy as a per-user solution.

## Evidence

* The live `admin@home` data plane image is
  `cr.agentgateway.dev/agentgateway:v1.8.1`. The live
  `AgentgatewayPolicy.spec.traffic.rateLimit.global` CRD has `backendRef`,
  `domain`, `failureMode`, and `descriptors`; each descriptor has `entries`
  (`name`, CEL `expression`), `unit: Tokens`, optional `cost` and
  `limitOverride`. Local rate limits allow only `Seconds`, `Minutes`, `Hours`
  and are per-process rather than shared.
* The gateway speaks Envoy's v3 rate-limit gRPC protocol. Envoy's reference
  ratelimit server uses Redis; a Dragonfly operator exists in `database-system`,
  but compatibility, persistence and outage behaviour were not tested.
* A candidate descriptor is `{name: user_id, expression: jwt.sub}` with
  `unit: Tokens`. A separate descriptor with both that entry and
  `{name: model, expression: llmRequest.model}` permits a per-user/per-model
  server rule. Existing model authorization uses `llmRequest.model`. Missing
  or invalid CEL entries cause the descriptor to be skipped, not denied.
* Source for gateway v1.8.1 shows token limits checked on request and amended
  after response using model-reported total tokens by default. Without request
  tokenization, a request can overshoot; concurrent requests and asynchronous
  amendments also mean it is not a hard spend cap. The amendment is spawned
  asynchronously and errors are ignored. The API supports dynamic override
  units `second`, `minute`, `hour`, `day`, `month`, `year`; the particular
  server's month semantics and wildcard/user override precedence need tests.
* v1.8.1 maps a remote over-limit response to HTTP 429 using the rate-limit
  server's body and headers. Its source adds `x-ratelimit-limit`,
  `x-ratelimit-remaining`, `x-ratelimit-reset`, and `retry-after` when the
  server supplies the relevant status. Envoy's reference service normally
  returns an empty body. A model provider can also return 429, so status
  alone cannot reliably distinguish a budget from provider throttling.
* S5 verified exchanged tokens with `sub` equal to the initiating user and
  `act.sub` set by a client mapper, not a genuine actor-token delegation
  chain. S4 verified controller-MCP member calls are unauthenticated and use
  the member's credentials. Live `ModelConfig/cluster-doctor` uses
  `kagent-cluster-doctor-token`; `coordinator` uses
  `kagent-coordinator-token` and invokes members through controller MCP.
  The generic-agent tests exercise user-preserving exchange, but do not prove
  the deployed team path preserves a user.

## Decision and owner input

Stop the home-ops enforcement change until the owner chooses and implements a
user-identity propagation mechanism for Kagent model calls and controller-MCP
delegation, and verifies it on lead and member calls. A policy which instead
limits service accounts would impose shared agent quotas and could cause
unrelated users' chats to fail. Decide whether administrators are exempt and
the default daily/monthly quota before enabling a production limiter. A user
override can be an exact descriptor value before the wildcard in the rate-limit
server's config, subject to testing that server's matching behaviour.

The CRD accepts syntactic configuration, but no live limiter, request,
response, budget 429, cross-replica counter, model descriptor, or fail-closed
outage test was run. No cluster resources were created or changed.

## Design and task impact

`docs/design.md`'s assertion that identity and user budgets apply to every
team/sub-agent hop must be qualified as a known gap (S4/S5). T31's live
done-when requires an authenticated user and the owner's identity-propagation
change. Existing A2A 429 classification is best effort, not proof of a budget.

Sources: [AgentGateway rate limiting](https://agentgateway.dev/docs/standalone/latest/documentation/configuration/resiliency/rate-limits/),
[v1.8.1 remote rate limiter](https://github.com/agentgateway/agentgateway/blob/v1.8.1/crates/agentgateway/src/http/remoteratelimit.rs),
[S4](s4.md), [S5](s5.md).
