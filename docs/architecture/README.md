# Architecture

This describes a2a-harness v0.8.1 (`87548eb`) and the reference deployment. Use the [as-built design](../design.md) for scope and design history, the [operator guide](../operations.md) for configuration, and the [implementation tasks](../tasks.md) for checkpoint history.

```mermaid
flowchart LR
    Browser["Browser / installed PWA"]
    Front["nginx · SvelteKit SPA · service worker"]
    API["Harness API · Go / Connect RPC"]
    Worker["Harness worker · Go / River"]
    PG[("Postgres")]
    S3[("S3 attachments")]
    KC["Keycloak"]
    Browser --> Front
    Browser -->|same-origin /api| API
    Browser -->|OIDC redirects| KC
    API --> KC
    Worker -->|owner token refresh| KC
    API --> PG
    Worker --> PG
    API --> S3
    subgraph AG["AgentGateway listeners"]
      A2A["a2a"]
      LLM["llm"]
      MCP["mcp"]
      Audio["audio"]
    end
    API --> A2A
    Worker --> A2A
    API --> Audio
    A2A --> Kagent["Kagent controller"]
    Kagent --> Runtime["Substrate runtimes: generic agent, agents, teams"]
    Runtime --> Egress["Substrate egress gateway"]
    Egress --> LLM
    Egress --> MCP
    Egress -->|generic token exchange| KC
    Egress -->|presigned downloads| S3
    LLM --> Providers["Model providers"]
    LLM --> Limit["Envoy ratelimit"] --> DF[("Dragonfly")]
    MCP --> Servers["MCP servers"]
    MCP -->|external auth for user-key routes| API
    MCP -->|harness management endpoint| API
    Audio --> Speaches["Speaches STT / Kokoro TTS"]
    API --> OTel["OTel collector"]
    Worker --> OTel
    AG --> OTel --> CH[("ClickHouse")]
    API -->|usage queries| CH
    Worker --> Notify["ntfy · Pushover · SMTP · Web Push"]
    Notify -.-> Browser
    Cloud["cloud-terraform · cloud resources"] --> Vault["1Password"]
    Vault <-->|ExternalSecrets / PushSecrets| ESO["ESO"]
    ESO --> API
    ESO --> Worker
    ESO --> Egress
    AppRepo["a2a-harness · images"] --> Flux["Flux"]
    Ops["home-ops · cluster configuration"] --> Flux
    AgentsRepo["home-ops-agents · runtime bundles"] --> Flux
    API -->|GitHub App PR| AgentsRepo
    Flux --> Front
    Flux --> API
    Flux --> Worker
    Flux --> AG
    Flux --> Kagent
```

The browser uses one origin (for example `https://harness.example.com`). The reference HTTPRoute sends `/api` to Go and `/` to nginx; the browser reaches Keycloak as a redirect during sign-in. API and worker run the same binary in different modes. Postgres backs user-owned state, event streams and jobs; the API serves the browser and the worker runs scheduled work and deliveries. Kagent owns agent task and conversation state. The API does not host inference: even model-picker turns go through A2A to the generic runtime, which calls the LLM listener. Speech is a separate API-to-audio-listener path.

The API also serves a **platform-management MCP endpoint** (`backend/internal/mcp`, S9) on its own listener, exposed through the gateway's mcp listener as `/mcp/harness` in caller-token passthrough mode. It verifies the caller's Keycloak token itself, maps the subject to a harness user and wraps the same services the web app uses — introspection, agent/team changes through the GitOps preview→open flow, and owner-scoped automations — so an external assistant or the dedicated platform assistant can manage the platform as the calling user. Approvals and PR merges are deliberately not exposed. See [Identity and authorization](identity-and-auth.md) and the [operator guide 9.6](../operations.md#96-the-harness-mcp-endpoint).

| Repository                                                                                                       | Owns                                                                                                                                                                                                                                                                                          |
| ---------------------------------------------------------------------------------------------------------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `a2a-harness`                                                                                                    | SPA, protobuf/Connect APIs, Go backend, generic Python runtime, migrations, renderer/checker and OCI image builds. See [Contributing](../../CONTRIBUTING.md) and [`backend/internal/modules/modules.go`](../../backend/internal/modules/modules.go).                                          |
| [`home-ops`](https://github.com/mirceanton/home-ops/tree/2296b045b9ee5ff3e05da68f2e0749c6e84cf55b)               | Flux and release wiring (`apps/ai/harness/app/helm-release.yaml`), routes, gateway policy, Keycloak access, ratelimit, Kagent/Substrate infrastructure, OTel/ClickHouse and secret references. Registers the agent source in `apps/ai-agents/home-ops-agents.yaml`.                           |
| [`home-ops-agents`](https://github.com/mirceanton/home-ops-agents/tree/fa735cfb7ff22383277daed5fe7220d665bb2e6e) | Deployed agent and team bundles, prompts, MCP bindings, identities and egress policies; includes the deployment of the generic agent image.                                                                                                                                                   |
| [`cloud-terraform`](https://github.com/mirceanton/cloud-terraform/tree/49877f7d5c96c89e43073c8174529804e4ee8256) | Provisions the Backblaze attachments bucket/lifecycle and its application key, and the Migadu mailbox/send-as identity. Publishes cloud-side credentials to 1Password (`infrastructure/backblaze/terragrunt.hcl`, `infrastructure/migadu/terragrunt.hcl`, `modules/migadu/onepassword.tofu`). |

## Topics

- [Identity and authorization](identity-and-auth.md)
- [Chat and agents](chat-and-agents.md)
- [Approvals and automations](approvals-and-automations.md)
- [MCP credentials and Connected apps](credentials.md)
- [Usage and budgets](usage-and-budgets.md)
- [Notifications](notifications.md)
- [Sharing](sharing.md)
- [Voice](voice.md)
- [PWA and mobile](pwa-and-mobile.md)
- [Data model and retention](data-model.md)
- [Request flows](request-flows.md)
- [Architecture decisions](decisions.md)
- [Known limitations](known-limitations.md)
