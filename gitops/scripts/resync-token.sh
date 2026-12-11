#!/usr/bin/env bash
# S3 token-race mitigation: the first token ExternalSecret can sync before
# Keycloak finishes applying the client's scopes and role mappings, leaving a
# token without the agentgateway audience (llm-gw 401, task FAILED) for up to
# the 12h refreshInterval. Run this after the bundle is applied (T28 runs it
# post-merge): wait for the Keycloak CRs to be Ready, then force-sync once.
#
# Usage: KUBECONFIG=~/.kube/configs/home.yaml ./scripts/resync-token.sh <name> [namespace]
#   <name> is the agent/team name (the bundle's objects are kagent-<name>-*).
set -euo pipefail

name=${1:?usage: resync-token.sh <name> [namespace]}
ns=${2:-ai-agents}
kc="kagent-$name"

kubectl wait --for=condition=Ready "keycloakclient/$kc" -n "$ns" --timeout=300s
while read -r rm; do
  [ -n "$rm" ] || continue
  kubectl wait --for=condition=Ready "$rm" -n "$ns" --timeout=300s
done < <(kubectl get keycloakrolemappings -n "$ns" -o name | grep "^keycloakrolemapping/$kc-" || true)

kubectl annotate externalsecret "$kc-token" -n "$ns" \
  "external-secrets.io/force-sync=$(date +%s)" --overwrite
echo "force-synced $kc-token in $ns; verify with: kubectl get externalsecret $kc-token -n $ns"