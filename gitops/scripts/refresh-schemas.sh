#!/usr/bin/env bash
# Refresh gitops/schemas/ from the live cluster's CRDs (read-only).
# Usage: KUBECONFIG=~/.kube/configs/home.yaml ./scripts/refresh-schemas.sh
# Commit the regenerated schemas; CI validates against the committed copies.
set -euo pipefail
cd "$(dirname "$0")/.."

CRDS=(
  agents.api.kagent.dev
  agenttemplates.api.kagent.dev
  modelconfigs.api.kagent.dev
  remotemcpservers.api.kagent.dev
  harnesses.api.kagent.dev
  workerpools.ate.dev
  keycloakclients.keycloak.hostzero.com
  keycloakrolemappings.keycloak.hostzero.com
  keycloakprotocolmappers.keycloak.hostzero.com
  externalsecrets.external-secrets.io
  passwords.generators.external-secrets.io
  webhooks.generators.external-secrets.io
  kustomizations.kustomize.toolkit.fluxcd.io
)

tmp=$(mktemp)
trap 'rm -f "$tmp"' EXIT
kubectl get crd "${CRDS[@]}" -o json >"$tmp"
go run ./cmd/schemagen -out schemas "$tmp"