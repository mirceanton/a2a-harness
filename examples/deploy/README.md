# Checkpoint 1 reference deployment (home-ops)

Reference manifests for deploying the harness at **Checkpoint 1 · Talk to an
agent**, written against the owner's home-ops conventions (Flux + bjw-s
`app-template` **5.4.0**, CNPG component, hostzero Keycloak operator,
1Password ExternalSecrets, envoy-internal). The full walkthrough — including
the environment-variable reference, the ordered prerequisites and the live
checks — is [`docs/deploy/checkpoint-1.md`](../../docs/deploy/checkpoint-1.md).

**This repo never applies these.** Copy the folder into home-ops as
`apps/ai/harness/` and register it in `apps/ai/kustomization.yaml`.

## Layout (mirrors home-ops exactly)

```
apps/ai/harness/
├── kustomization.yaml          # -> ./app.ks.yaml
├── app.ks.yaml                 # Flux Kustomization: components + substitutions
└── app/
    ├── kustomization.yaml      # resources + the cnpg prune-disabled patch
    ├── oci-repository.yaml     # app-template 5.4.0
    ├── helm-release.yaml       # frontend / api / worker, route, RBAC, branding mount
    ├── external-secret.yaml    # SESSION_KEY from 1Password
    ├── branding.configmap.yaml # branding.yaml, hot-reloaded by the backend
    ├── network-policy.yaml     # web ingress only from envoy-internal
    ├── keycloak.yaml           # harness-admin realm role
    └── cnpg-patch.yaml         # never prune the database objects
```

The `components:` in `app.ks.yaml` inject, from home-ops:

- `components/cnpg/` — `Cluster harness-postgres` (PostgreSQL 18.7, S3
  backups via the barman plugin, seed Job for first boot), `Database harness`,
  and the app secret **`harness-postgres-app`** whose `uri` key is the DSN.
- `components/keycloak-client/` — confidential `KeycloakClient harness`
  (clientId `harness`), auto-creating **`harness-oidc-secret`**
  (`client-id` / `client-secret`).
- `components/keycloak-access/` + `keycloak-access-flow/` — the `access`
  client role granted to `KeycloakGroup ai`, and a browser flow that denies
  login without it.

## What to adapt

- **Namespace / host** — `ai` and `harness.home.mirceanton.com` throughout
  (app.ks.yaml, helm-release.yaml, network-policy.yaml). A dedicated namespace
  is a separate task in home-ops (namespace dir + group); if you create
  `harness`, also update the credential-service ReferenceGrant assumption in
  `examples/agentgateway/` when Checkpoint 3 lands.
- **Image tags** — `main` is a placeholder; pin `sha-<commit>` or semver tags
  from `.github/workflows/images.yml`. Keep api and worker identical.
- **1Password item** — create `Harness - Keys` with `session_key` =
  `openssl rand -base64 32` before the ExternalSecret reconciles.
- **`KEYCLOAK_ACCESS_GROUP`** — `ai` (the existing `KeycloakGroup` in
  `apps/ai/keycloak-group.yaml`).
- **Push callbacks** — `HARNESS_A2A_PUSH_BASE_URL` assumes the owner enables
  `config.push.allowPrivateNetworks: true` on the kagent HelmRelease (the
  hostname resolves to the LAN). See the guide's decision section.
- **OTEL** — points at the existing `telemetry-collector.monitoring-system`
  (4318). Remove both `OTEL_*` vars to disable tracing.

## Verified

- `helm template` against app-template 5.4.0 (the chart home-ops uses):
  values pass the chart's JSON schema; renders 3 Deployments, 3 Services,
  SA + ClusterRole + ClusterRoleBinding, HTTPRoute, ConfigMap mounts.
- Server-side dry-run of the rendered objects and the Keycloak/CNPG CRs
  (throwaway namespace, nothing persisted) — results in the guide.
