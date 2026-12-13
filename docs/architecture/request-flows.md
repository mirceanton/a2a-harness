# Request flows

These diagrams abbreviate the reference deployment. The API endpoints are same-origin with the SPA. The gateway columns represent AgentGateway listeners; “via egress” means the Substrate egress gateway.

## Login

```mermaid
sequenceDiagram
    actor B as Browser
    participant A as Harness API
    participant K as Keycloak
    participant P as Postgres
    B->>A: GET /api/auth/login
    A-->>B: Login-state cookie and authorization redirect
    B->>K: Authorize with PKCE challenge, state and nonce
    K-->>B: Redirect with authorization code and state
    B->>A: GET /api/auth/callback
    A->>K: Exchange code with PKCE verifier
    K-->>A: OIDC tokens
    A->>A: Verify ID token, nonce and subject
    A->>P: Upsert user and store sealed session
    A-->>B: Opaque cookie and local return redirect
    B->>A: Authenticated profile request
```

See [Identity and authorization](identity-and-auth.md).

## Model chat turn, budget and trace attribution

```mermaid
sequenceDiagram
    actor B as Browser
    participant A as Harness API / tracker
    participant P as Postgres
    participant K as Keycloak
    participant G as A2A listener / Kagent
    participant R as Generic runtime
    participant L as LLM listener
    participant E as ratelimit / Dragonfly
    participant M as Model provider
    participant C as OTel collector / ClickHouse
    B->>A: SendMessage and StreamChat
    A->>A: Check owner, target and connected apps
    A->>P: Store user message
    A->>G: A2A stream, original bearer, new sampled trace, model/MCP config
    G->>R: Dispatch with caller bearer and trace context
    R->>K: Exchange original user bearer if needed
    K-->>R: Delegated bearer with user's sub
    R->>L: LLM call via egress, delegated bearer and traceparent
    L->>L: Validate JWT and model role
    opt Metered session
        L->>E: Check day and month token budgets by sub
        E-->>L: Allow or deny
    end
    alt Allowed or limiter unavailable under FailOpen
        L->>M: Inference
        M-->>L: Output and usage
        opt Metered session with limiter available
            L->>E: Charge usage
        end
        L-->>R: Response
        L--)C: Gateway model span with token counts
    else Budget exhausted
        L-->>R: 429 with budget_reached body
    end
    R-->>G: Artifacts or error
    G-->>A: A2A events
    A->>P: Persist normalized events and task state
    A-->>B: Replay and tail from event cursor
    A--)C: harness.a2a owner span
    Note over C: Capture views join successful model calls to owners by trace ID
```

See [Chat and agents](chat-and-agents.md) and [Usage and budgets](usage-and-budgets.md).

## Agent/team turn with tool approval

```mermaid
sequenceDiagram
    actor O as Chat owner
    participant A as Harness API / tracker
    participant P as Postgres
    participant G as A2A listener / Kagent
    participant T as Team lead and native member runtime
    participant M as MCP listener / upstream
    O->>A: SendMessage
    A->>G: A2A SendStreamingMessage with HITL extension
    G->>T: Start in owned context, then lead hands off to member
    T-->>G: Input required with tool_approval_request
    G-->>A: Pause on lead task
    A->>P: Persist pending approval and chat event
    A-->>O: Inline and Inbox approval
    O->>A: Approve with valid session
    A->>P: Check owner and claim pending decision
    A->>G: Resume same task with tool_approval_response
    G->>T: Resume waiting member
    T->>M: Approved tool call via egress
    M-->>T: Tool result
    T-->>G: Artifacts / terminal status
    G-->>A: A2A stream
    A->>P: Store decision, audit and resulting chat events
    A-->>O: Updated chat and Inbox
```

See [Approvals and automations](approvals-and-automations.md) for rejection, expiry and questions.

## Automation run and Web Push approval

```mermaid
sequenceDiagram
    participant Q as Postgres / River
    participant W as Harness worker
    participant K as Keycloak
    participant G as A2A listener / Kagent
    participant P as Browser push service
    participant S as PWA service worker
    actor O as Automation owner
    participant A as Harness API
    W->>Q: Cron firing: create run and job with trigger key
    W->>Q: Pick up run and load owner's session
    opt Token needs refresh
        W->>K: Refresh as owner
        K-->>W: Access token
    end
    W->>Q: Create owned automation chat
    W->>G: Stream agent turn with owner's bearer
    G-->>W: Input required on approval-required run
    W->>Q: Record approval and enqueue notification
    W->>P: Deliver VAPID Web Push for subscribed device
    P-->>S: Push event
    S-->>O: Show notification with Approve if supported
    O->>S: Click Approve
    S->>A: InboxService.Approve with same-origin cookie
    S-->>O: Focus or open app
    A->>Q: Check owner and claim pending approval
    A->>G: Resume task with owner's token
    G-->>A: Artifacts and terminal status
    A->>Q: Persist events, audit and final run state
```

See [Notifications](notifications.md) and [Approvals and automations](approvals-and-automations.md).

## Voice dictation

```mermaid
sequenceDiagram
    actor U as User
    participant B as Composer / AudioWorklet
    participant A as Harness voice API
    participant G as Audio listener
    participant S as Speaches
    U->>B: Tap Dictate, unlock audio and grant mic access
    B->>B: Record and build mono PCM WAV
    alt Effectively silent
        B-->>U: Show microphone guidance
    else Audio present
        B->>A: POST WAV and optional language
        opt Inventory refresh due
            A->>G: GET /v1/models using user bearer
            G->>S: Discover installed models
            S-->>A: Model inventory via gateway
        end
        A->>A: Validate WAV and limits
        A->>G: POST multipart transcription with user bearer
        G->>S: Forward with upstream auth
        S-->>A: Transcript via gateway
        A-->>B: Transcript JSON
        B-->>U: Insert into editable draft
    end
```

See [Voice](voice.md).

## Share create, view and revoke

```mermaid
sequenceDiagram
    actor O as Chat owner
    actor V as Signed-in viewer
    participant A as Harness API
    participant P as Postgres
    participant S as S3
    O->>A: CreateShare with chat ID and options
    A->>P: Read owned chat and store snapshot, grants and audit
    A-->>O: /share/id
    O-->>V: Send link
    V->>A: GetSharedView with session
    A->>P: Read active snapshot
    A-->>V: Read-only projection
    opt Shared attachment
        V->>A: GET share-scoped file with session
        A->>P: Check active link and file grant
        A->>S: Fetch original object
        A-->>V: File if still available
    end
    O->>A: RevokeShare
    A->>P: Mark revoked, remove grants, audit
    V->>A: Request snapshot or file again
    A-->>V: Not found
```

See [Sharing](sharing.md).
