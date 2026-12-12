# Checkpoint 6: agents and teams from the app (T28)

The Agents page can list agents and teams with their state, preview the exact files of a new agent or team, open the
change as a **pull request** on a private gitops repository, and follow the PR until Kagent reports the agent Ready.
The backend never touches the cluster for this: it writes Git, CI validates, Flux applies.

## How it works

| Step | What happens |
| --- | --- |
| List | `ListAgents` returns the cluster's Agents (identity, tools, membership, model, readiness) and appends agents that so far exist only as an open PR (`status` and `change.state` `pr_open`). `AgentChange` rows of merged or failed changes are attached to the live agent. |
| MCP catalog | `ListMcpServers{catalog: true}` lists the gateway's servers and tools from the cluster's `RemoteMCPServer`s (the tools Kagent discovered; for servers with discovery disabled, such as user-mode servers, the tools agents already bind). `ListCredentialReferences` lists the Secrets that exist in the gitops repository. |
| Preview | `PreviewAgentChange` renders the bundle with `gitops/render`, applies the change to a snapshot of the repository's base branch (adds the aggregator line, deletes replaced files) and runs the `gitops/check` checker. Findings **introduced by this change** come back as `messages` (`ERROR` blocks opening, `WARN` is shown). The response carries a `preview_token`. |
| Open | `OpenAgentChange` verifies the token (HMAC over the caller and the exact spec, valid 30 minutes), repeats the preview, refuses on errors, records the change, pushes branch `harness/<kind>/<name>-<shortid>` as one commit, opens the PR with labels `harness`, `harness/<kind>`, `harness/<operation>`, and returns the change. |
| Follow | A River periodic job (every 30 s, in the worker) polls open PRs and merged changes: `pr_open` → `merged` → `ready`, or `closed` / `failed`. |

States of `AgentChange.state`: `pr_open`, `merged` (Flux has not made the agent Ready yet), `ready` (the Agent is
`Ready=True` **and** `observedGeneration == metadata.generation`; for a delete: the Agent is gone), `failed` (merged
but not Ready after 30 minutes; still followed for 24 hours and turns `ready` if it recovers), `closed` (PR closed
without merging). `message` is the text for the PR-open card tooltip: the first failing condition of the live Agent
(`ResolvedRefs` first, so it names a missing reference), or a short status sentence.

An **edit** is ready once the Agent's generation changed *and* it is Ready; an edit that does not change the Agent
object (only the prompt or a companion) counts as applied 5 minutes after the merge.

## Who may do what

- **Create:** any signed-in user. The requester's harness username is recorded in the database and in the PR body.
- **Edit and delete:** administrators only, and only for agents the app created (their Agent carries
  `app.kubernetes.io/part-of: harness`, stamped by the templates). Hand-written agents (the migrated ones from
  home-ops) cannot be edited or deleted from the app: the templates would drop whatever they do not model. Those
  stay Git-only.
- One open change per name at a time (a unique index); a PR closed without merging frees the name.
- A team's members must be agents that exist in the repository (never teams); an agent that a team uses cannot be
  deleted.
- **What deleting does**: the repository has a single Flux Kustomization, so removing the directory takes its objects out of the
  inventory and Flux prunes them (Agent, ModelConfig, RemoteMCPServers, WorkerPool, Harness, service account, prompt, RBAC).
  The identity and token objects (Keycloak client and role mappings, OIDC and token ExternalSecrets and generators) are
  `prune: disabled`, so they stay in the cluster. The PR body says exactly this.

## Settings

| Environment variable | Where | Purpose |
| --- | --- | --- |
| `HARNESS_GITOPS_REPO` | api, worker | `owner/name` of the repository, `mirceanton/home-ops-agents`. Empty turns agent management off (listing keeps working; preview and open answer `FailedPrecondition`). |
| `HARNESS_GITOPS_BRANCH` | api, worker | Base branch, default `main`. |
| `HARNESS_GITHUB_APP_ID` | api, worker | The GitHub App **mr-borboto**: `900136`. |
| `HARNESS_GITHUB_APP_INSTALLATION_ID` | api, worker | Its installation (org-wide on `mirceanton`): `53131225`. Optional: when unset the installation is discovered from the repository. |
| `HARNESS_GITHUB_APP_PRIVATE_KEY` or `_FILE` | api, worker | The app's PEM (PKCS#1 or PKCS#8). Mount the Secret as a file and use `_FILE`. |
| `HARNESS_GITHUB_API_URL` | optional | Default `https://api.github.com`. |
| `HARNESS_SESSION_KEY` | api | Already set; preview tokens are signed with it (domain-separated). |

The backend authenticates as the app **installation**: it signs a 9-minute JWT with the PEM, exchanges it for an
installation token and caches that until one minute before it expires. Tokens and the PEM are never logged.

### GitHub App permissions on `home-ops-agents`

Repository permissions: **Contents: read and write**, **Pull requests: read and write**, **Metadata: read**. (Labels
are applied through the pull request, so no Issues permission is needed.) The installation must include
`mirceanton/home-ops-agents`; mr-borboto is installed org-wide.

### The PEM (1Password)

The app's private key must reach the pods as a Secret. Proposal: a new 1Password item **`Harness - GitHub App`** in
vault `kubernetes-home-ops-manual` with field `private_key` (the app's PEM; today it lives in the Renovate operator's
item, which stays untouched), and an ExternalSecret in `apps/ai/harness/app/`:

```yaml
apiVersion: external-secrets.io/v1
kind: ExternalSecret
metadata: { name: harness-github-app }
spec:
  refreshInterval: 1h
  secretStoreRef: { name: onepassword, kind: ClusterSecretStore }
  target: { name: harness-github-app, creationPolicy: Owner }
  data:
    - secretKey: private-key
      remoteRef: { key: "Harness - GitHub App", property: private_key }
```

mounted on the **api and worker** at `/config/github-app/private-key` with
`HARNESS_GITHUB_APP_PRIVATE_KEY_FILE=/config/github-app/private-key`.

### Cluster access (home-ops)

The existing `harness` ClusterRole reads `agents`. This checkpoint also needs, in the agent namespaces,
`get/list/watch` on `remotemcpservers` (the MCP catalog; also needed by the connected-apps pre-flight) and
`modelconfigs` (the model shown for each agent) in `api.kagent.dev`. Without them the lists stay empty and the
catalog degrades quietly (one warning in the log).

### Image

The backend now imports the `gitops` module (`replace ../gitops`), so `backend/Dockerfile` builds from the
**repository root** (`make image-backend`, and `images.yml` with `context: .`). Nothing changes for the image's
contents or its tags.

## The `home-ops-agents` repository

Layout (see [`gitops/README.md`](../../gitops/README.md)): **one Flux Kustomization for the whole repository** (plain
CRDs applied together, `wait: false`, the GitRepository follows `main`). An agent or team is a flat directory
`agents/<name>/` or `teams/<name>/` holding its objects and a `kustomization.yaml` (`namespace: ai-agents`); there is no
per-agent `app.ks.yaml`, `app/` subdirectory, `targetNamespace` or `dependsOn`. The two aggregators
`agents/kustomization.yaml` and `teams/kustomization.yaml` list the directories; the app maintains them (one line per
create or delete, inserted in sorted order, other lines and comments kept). The root `kustomization.yaml` and the Flux
objects are the owner's, not the app's.

With no per-agent Kustomization to wait on, the harness is what tracks readiness: a change is `ready` when the Agent is
`Ready=True` with a current `observedGeneration`, and the PR card shows the Agent's `ResolvedRefs`/`Ready` messages
while it is not. Editing an agent that still has the old layout (`app/` + `app.ks.yaml`) migrates it: the PR deletes
the old files and writes the flat bundle.

GitHub Apps cannot be limited to paths, so the backend enforces it: every path of a commit (writes and deletes) is
validated against the exact allowed set before the first API request, and a violation writes nothing: `agents/<name>/**`,
`teams/<name>/**` (`<name>` a DNS label) and the two aggregator files. Anything else, including other files directly in
`agents/` or `teams/`, the root and `.github/`, is refused. Defence in
depth: let the repository's CI reject PRs from the app that touch anything else, for example:

```yaml
# .github/workflows/harness-paths.yml in home-ops-agents
name: harness-paths
on: { pull_request: { branches: [main] } }
permissions: { contents: read, pull-requests: read }
jobs:
  paths:
    if: startsWith(github.head_ref, 'harness/')
    runs-on: ubuntu-latest
    steps:
      - env: { GH_TOKEN: "${{ github.token }}", PR: "${{ github.event.pull_request.number }}" }
        run: |
          bad=$(gh api "repos/${{ github.repository }}/pulls/$PR/files" --paginate --jq '.[].filename' | grep -vE '^(agents|teams)/' || true)
          [ -z "$bad" ] || { echo "The harness may only change agents/ and teams/:"; echo "$bad"; exit 1; }
```

Also keep branch protection on `main` (required reviews or the validate workflow) so nothing merges unreviewed.

## Known gaps

- **Token re-sync after the first merge** (gitops README, S3): the first token can be minted before Keycloak applies
  the client's roles. The app only surfaces the resulting state (`merged`, with the `ResolvedRefs` message, or
  `failed` after 30 minutes); it does not annotate the ExternalSecret because the backend has no write access to the
  cluster. Run `gitops/scripts/resync-token.sh <name>` after the Keycloak CRs are Ready.
- **Team lead instructions** are not recoverable from Git (the lead prompt is generated), so `GetAgentDefinition` of a
  team returns empty `instructions`; an edit that sends none drops the extra lead instructions.
- **Cards** are read only for accepted input types (the existing catalog behaviour); capabilities and protocol version
  are not added to `Agent`.
- Only one credential reference per agent (the template's limit).

## Notes for T29

- New RPC `GetAgentDefinition(name)` prefills the edit form (tools with their approval subsets, model, instructions,
  members); `app_managed` says whether Edit/Delete are available. `Agent.app_managed` and `Agent.model_id` are set on
  list entries.
- `ToolSelection.approval_tool_names` is the approval gate: a subset of `tool_names`.
- `model_id` is checked against the same allowlist `ListModels` serves (the generic-chat pickers): the bundle maps a
  `model.<id>` Keycloak role, so a model outside the list is `InvalidArgument`. Empty takes the renderer's default.
  Model ids and tool names are also shape-checked in the renderer (no whitespace or YAML syntax) before interpolation.
- `ListMcpServers{catalog: true}` is the New agent form's source; without the flag it stays the model-chat picker.
  Preview/Open refuse with `Unavailable` when the cluster catalog cannot be read (fail closed); only a deployment
  without a cluster at all skips the server/tool checks.
- Preview first, then open with the same spec and token; `messages` with `ERROR` disable Open. `deleted_paths` lists
  files an edit or delete removes.
- `AgentChange.message` and `conditions` feed the tooltip of the PR-open card; `state` values are lower-case words.
- Errors: `PermissionDenied` (edit/delete by a non-admin), `FailedPrecondition` (not app-managed, GitOps off, bad
  or expired token, validation errors), `AlreadyExists` (name taken or an open change exists), `NotFound`,
  `InvalidArgument` (bad name, team in team, unknown member, model outside the allowlist, malformed model/tool names),
  `Unavailable` (GitHub or the cluster catalog temporarily unreachable).

## Token budgets (T31, harness side)

Model calls of Kagent agents carry the user's token (`ModelConfig.tokenPassthrough`, S8), so the harness bounds how long
one token must last:

| Variable | Default | Meaning |
| --- | --- | --- |
| `HARNESS_TOKEN_MIN_REMAINING` | `10m` | An access token with less validity left is refreshed before a send or a worker call. Keep it above `HARNESS_A2A_MAX_RUN_DURATION`. |
| `HARNESS_A2A_MAX_RUN_DURATION` | `8m` | A turn running longer is cancelled with a clear chat error (was 30m). |
| `GENERIC_AGENT_EXCHANGE_MIN_REMAINING_SECONDS` | `600` | The generic agent reuses a cached exchanged token only with this much validity left (capped at half its lifetime). Give the `harness-generic-agent` Keycloak client an `access.token.lifespan` of at least 20 minutes. |

A 429 is "budget reached" only when its **body** names the budget (`budget_reached`; the gateway rewrites the limiter's
denial into `{"error":{"code":"budget_reached",...}}`). The gateway adds advisory `x-ratelimit-*` headers to every response while
the limiter is deployed, a provider's 429 included, so headers never decide on their own: any other non-empty 429 body is shown
as "model busy", and a 429 with an empty body counts as a budget only when `x-ratelimit-remaining` is `0`.
Automation runs started with push callbacks are not capped by the harness: they are bounded by the token's validity, so keep
unattended runs under about ten minutes.
