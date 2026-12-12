# gitops — agent/team templates and GitOps checks

T27. Renders the full Kagent bundle for an agent or team from the New agent /
New team form payload, and validates `agents/` + `teams/` manifests on every
PR. The app never touches the cluster: it opens PRs against the gitops repo
(`homelab-gitops`), CI validates, Flux applies.

- **Input schema:** [`templates/README.md`](templates/README.md) (matches the forms).
- **Templates:** `templates/agent/`, `templates/team/`, shared `templates/common/`
  (Go `text/template`, embedded in the module). The bundles follow the owner's
  `home-ops/apps/ai-agents/kagent-truenas` layout and the live-proven spike
  bundles S2 (teams), S3 (per-tool approval), S4 (companion set), S5 (token
  exchange + `act` mapper).
- **Library:** `render.Agent` / `render.Team` return `Files` (path → YAML);
  T28 imports `github.com/mirceanton/a2a-harness/gitops/render` for the YAML
  preview and PR bodies. `check.Run` is the semantic checker library.

## Directory convention (owner's gitops repo)

The app's GitHub App may only write under `agents/<name>/`, `teams/<name>/` and
the two aggregators `agents/kustomization.yaml` and `teams/kustomization.yaml`.
The repository has **one Flux Kustomization** for everything (plain CRDs applied
together, `wait: false`, following `main`); the harness tracks each Agent's
`Ready` itself. So an agent or team is plain objects in one flat directory, with
no per-agent Flux Kustomization:

```
agents/kustomization.yaml   # aggregator maintained by the app: - ./<name>
agents/<name>/
  kustomization.yaml        # kustomize config: namespace ai-agents + the files below
  identity.yaml             # agents only: Password+ES oidc, KeycloakClient (+exchange
                            # attr, act mapper), Webhook+ES token, MCP role mappings
  runtime.yaml              # worker SA, WorkerPool (gvisor), Harness
  agent.yaml                # ModelConfig, RemoteMCPServers, Agent
  credential-access.yaml    # credential-provider Role/Binding (+credentialRef)
  prompt.configmap.yaml     # prompt.md
teams/kustomization.yaml    # aggregator, same shape
teams/<name>/               # same without identity.yaml, plus members.yaml (AgentTemplates)
```

There is no `app.ks.yaml`, no `app/` subdirectory and no `targetNamespace` or
`dependsOn` per agent: the namespace is set by the directory's own
`kustomization.yaml`, and cross-Kustomization ordering (Kagent, Substrate,
AgentGateway, the ESO store, Keycloak) is the single Kustomization's concern.
Objects an agent needs that are not ready yet resolve themselves (Kagent reports
`ResolvedRefs`), which the app surfaces in the PR card.

**Owner wiring (one-time):** the repository's root `kustomization.yaml` lists
`./agents` and `./teams`, and the single Flux Kustomization builds the root.
The app maintains the two aggregators; every PR adds or removes one directory
and one aggregator line.

**Pruning:** deleting a directory removes its objects from the single
Kustomization's inventory, so Flux prunes them (Agent, ModelConfig, runtime,
prompt, RBAC). The identity and token objects carry
`kustomize.toolkit.fluxcd.io/prune: disabled` (owner convention), so Flux leaves
the KeycloakClient, role mappings, the OIDC/token ExternalSecrets and generators
in the cluster; remove them explicitly for a full cleanup.

Names: Agent/ModelConfig `<name>`; KeycloakClient/WorkerPool/Harness
`kagent-<name>`; worker SA `kagent-<name>-worker`; prompt `kagent-<name>-prompt`;
secrets `kagent-<name>-oidc` / `-token`; RemoteMCPServer `<name>-<server>`;
credential-provider RBAC `substrate-credential-provider-<name>`; member
templates `<team>-<member>` — exactly the owner's conventions.

## Tools

```sh
cd gitops
go run ./cmd/render -kind agent -in examples/inputs/agent-media.json -out /tmp/media-agent
go run ./cmd/check -repo <gitops-repo> -paths agents,teams -catalog <catalog.json|URL> [-gateway-hosts llm-gw.home.mirceanton.com]
go test ./...        # golden render tests + invalid-case table
```

`cmd/check` verifies (with actionable `ERROR file: message` lines, exit 1): the
single-Kustomization layout (no Flux `Kustomization` object or `app.ks.yaml` in
an agent or team directory; every directory is listed in its root's aggregator,
has a `kustomization.yaml`, and that file lists every YAML file of the
directory, since an unlisted file would never be applied); members exist in the repo and are agents, never teams (≤1 level; an agent with
`subAgent` tools or a template nesting another template also fails); every
`subAgent` templateRef, mcp server ref, modelConfig and harnessRef resolves in
the repo; catalog servers exist and unknown tools warn-and-skip; credential
secrets exist in Git (SOPS metadata is plaintext, values are never read);
a ModelConfig with `tokenPassthrough: true` must point every `baseUrl` at a gateway host (`-gateway-hosts`; the caller's token is sent there as the API key) and must set one; Agent names are unique and match their directory; `kind`/`icon-url`/
`team-members`/`credential-ref` annotations are well-formed and consistent
with the subAgent bindings.

The MCP catalog is the owner's server/tool inventory (T28 builds it from the
cluster); `examples/catalog.json` is a fixture. Without `-catalog` the tool
checks are skipped with a warning.

## kubeconform schemas

`schemas/` holds JSON schemas generated from the live CRDs (Kagent v1alpha3,
ate.dev WorkerPool, hostzero Keycloak, external-secrets + generators, Flux
Kustomization). Refresh after CRD upgrades (read-only cluster access):

```sh
KUBECONFIG=~/.kube/configs/home.yaml ./scripts/refresh-schemas.sh
```

`cmd/schemagen` mirrors kubeconform's openapi2jsonschema behaviour
(`additionalProperties: false` on nested objects, int-or-string expansion) and
additionally drops defaulted fields from `required` (the API server defaults
them before validation; offline validation cannot — e.g. Password `noUpper`).

Validate a repo (built-in kinds come from the default registry; kustomize
build configs are skipped):

```sh
kubeconform -summary \
  -schema-location default \
  -schema-location 'gitops/schemas/{{.Group}}/{{.ResourceKind}}_{{.ResourceAPIVersion}}.json' \
  -skip kustomize.config.k8s.io/v1beta1/Kustomization \
  agents teams
```

Run without `-strict`: SOPS secrets carry a `sops` block that strict built-in
schemas reject; the generated CRD schemas still enforce
`additionalProperties: false` inside specs.

## CI

- `.github/workflows/gitops-validate.yml` — reusable (`workflow_call`) for the
  gitops repo: `uses: mirceanton/a2a-harness/.github/workflows/gitops-validate.yml@main`
  with inputs `paths`, `schema-location`, `catalog`, `harness-ref`. It checks
  out this repo, runs `cmd/check` + kubeconform.
- This repo's `ci.yml` runs the same workflow on `gitops/examples/valid`
  (must pass) and `go test ./...` runs the invalid-case table (each
  `examples/invalid/<case>/` must fail with its expected message).

## Known race: first token vs Keycloak propagation (S3)

The token ExternalSecret can sync before Keycloak finishes applying the
client's default scopes and role mappings; the first token then lacks the
`agentgateway` audience/model role → llm-gw 401 → task FAILED, and
`refreshInterval: 12h` will not self-heal quickly. Mitigation (proven in S3/S2):
after the Keycloak CRs are Ready, force-sync the token once:

```sh
KUBECONFIG=~/.kube/configs/home.yaml ./scripts/resync-token.sh <name> [namespace]
```

T28 runs this (or the equivalent API call) after merge, once
`KeycloakClient kagent-<name>` and its role mappings report Ready; until then
the app should surface the FAILED state with a retry. The bundle keeps the
owner's proven `refreshInterval: 12h`.

## Notes for later tasks

- **T28:** import `render` (inputs above; fill team member behaviour from the
  catalog), write PRs only under `agents/`/`teams/` incl. the aggregator line,
  run the resync script post-merge, and track `Ready=True` **and**
  `observedGeneration == metadata.generation` (S4 Q6).
- **T18:** approval pauses from compiled members arrive flat on the lead's
  task (`tool_approval_request`, no `nested` in v1alpha3); approve/reject on
  the lead's task routes to the member (S2).
- Skills with git/bucket sources never become Ready (S4) — templates emit none.