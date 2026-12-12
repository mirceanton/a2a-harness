#!/usr/bin/env bash
# Validates the reference config on a cluster WITHOUT touching anything that exists: renders the shipped
# manifests through test/kustomization.yaml (names spike-t09-*, namespace harness-spikes, paths /spike-t09-*,
# upstreams replaced by test/stub.py), applies them, and curls every route type with a real Keycloak token.
#
#   test/validate.sh dry-run   server-side dry-run of every manifest (needs only kubectl access)
#   test/validate.sh up        create test identities + rendered manifests (waits for Keycloak)
#   test/validate.sh test      run the curl checks
#   test/validate.sh down      delete everything `up` created
#
# Needs: KUBECONFIG pointing at the cluster, curl, python3. Keycloak is the realm the gateway's jwt policy trusts.
set -euo pipefail
cd "$(dirname "$0")"
NS=harness-spikes
LABEL=app.kubernetes.io/part-of=harness-spikes
KC=https://auth.home.mirceanton.com/realms/Homelab/protocol/openid-connect/token
A2A=https://a2a-gw.home.mirceanton.com
MCP=https://mcp-gw.home.mirceanton.com
TMP=$(mktemp -d)
trap 'rm -rf "$TMP"' EXIT
PASS=0
FAIL=0

render() { kubectl kustomize --load-restrictor LoadRestrictionsNone . ; }

# Server-side dry-run of EVERYTHING shipped (including the files the overlay can't run: NetworkPolicy, model,
# ReferenceGrant, Keycloak CRs, optional and reference-only files), with the namespaces rewritten to harness-spikes
# so nothing needs to exist. Creates nothing; also checks that the plain `kubectl kustomize` of both folders builds.
dry_run() {
  render | kubectl apply --dry-run=server -f - >/dev/null && echo "ok   overlay (a2a, speech, mcp, auth) with test names"
  {
    kubectl kustomize ..; echo '---'
    kubectl kustomize ../keycloak
    for f in ../speech/optional/*.yaml ../mcp/optional/*.yaml ../auth/jwt-reference.yaml; do echo '---'; cat "$f"; done
  } | sed -E 's/namespace: (ai-system|ai-agents|ai|harness)([,}]|$)/namespace: '$NS'\2/' \
    | kubectl apply --dry-run=server -f - | sed 's/ (server dry run)//'
}

up() {
  kubectl apply -f keycloak.yaml >/dev/null
  render | kubectl apply -f - >/dev/null
  kubectl create secret generic spike-t09-speech-token -n $NS --from-literal=Authorization="Bearer upstream-speech-key" --dry-run=client -o yaml | kubectl apply -f - >/dev/null
  kubectl create secret generic spike-t09-example-agent-mcp-secret -n $NS --from-literal=api_key="agent-static-key" --dry-run=client -o yaml | kubectl apply -f - >/dev/null
  kubectl label secret -n $NS spike-t09-speech-token spike-t09-example-agent-mcp-secret $LABEL --overwrite >/dev/null
  kubectl rollout status -n $NS deploy/spike-t09-stub --timeout=120s
  echo "waiting for Keycloak objects (the operator syncs them one by one)"
  sleep 5
  kubectl wait --for=condition=Ready --timeout=240s -n $NS -l $LABEL \
    keycloakuser,keycloakusercredential,keycloakclient,keycloakrole,keycloakrolemapping,keycloakprotocolmapper
  sleep 15 # scopes and role mappings reach the token endpoint a moment after Ready (S3's token race)
}

down() {
  render | kubectl delete --ignore-not-found --wait=false -f - >/dev/null || true
  # Keycloak objects one kind at a time: deleting a client while its mappers, roles and users are being deleted
  # concurrently made the operator's client delete fail with a Keycloak 500 and leave the client behind.
  for kind in keycloakrolemapping keycloakprotocolmapper keycloakusercredential keycloakuser keycloakrole keycloakclient; do
    kubectl delete "$kind" -n $NS -l $LABEL --ignore-not-found --timeout=120s >/dev/null
  done
  kubectl delete secret -n $NS -l $LABEL --ignore-not-found >/dev/null
  kubectl delete secret -n $NS spike-t09-speech-token spike-t09-example-agent-mcp-secret spike-t09-alice-credentials spike-t09-bob-credentials spike-t09-agent-oidc --ignore-not-found >/dev/null
  sleep 10
  echo "left over in the cluster:"
  kubectl get all,cm,secret,agentgatewaypolicy,agentgatewaybackend,httproute,keycloakclient,keycloakuser,keycloakrole,keycloakrolemapping,keycloakprotocolmapper,keycloakusercredential -n $NS -o name 2>/dev/null | grep t09 || echo "  none"
  for c in spike-t09-frontend spike-t09-agent; do
    r=$(curl -s $KC -d grant_type=password -d client_id=$c --data-urlencode client_secret=x -d username=x -d password=x)
    echo "$r" | grep -q invalid_client && echo "  keycloak client $c: gone" || echo "  keycloak client $c: STILL THERE"
  done
}

# --- test helpers -----------------------------------------------------------------------------------------
secret() { kubectl get secret -n $NS "$1" -o jsonpath="{.data.$2}" | base64 -d; }
mint() { # user -> $TMP/<user>.tok (user token) and $TMP/<user>.agent.tok (exchanged by spike-t09-agent)
  curl -s $KC -d grant_type=password -d client_id=spike-t09-frontend -d username=spike-t09-$1 --data-urlencode "password=$(secret spike-t09-$1-credentials password)" -d scope=openid \
    | python3 -c "import json,sys;print(json.load(sys.stdin)['access_token'],end='')" > "$TMP/$1.tok"
  curl -s $KC -d grant_type=urn:ietf:params:oauth:grant-type:token-exchange -d client_id=spike-t09-agent --data-urlencode client_secret="$(secret spike-t09-agent-oidc client-secret)" \
    --data-urlencode subject_token="$(cat "$TMP/$1.tok")" -d subject_token_type=urn:ietf:params:oauth:token-type:access_token -d audience=agentgateway \
    | python3 -c "import json,sys;print(json.load(sys.stdin)['access_token'],end='')" > "$TMP/$1.agent.tok"
}
check() { # name, ok|bad (condition result)
  if [ "$2" = ok ]; then PASS=$((PASS+1)); printf 'PASS  %s\n' "$1"; else FAIL=$((FAIL+1)); printf 'FAIL  %s\n' "$1"; fi
}
code() { curl -s -o "$TMP/body" -w '%{http_code}' "$@"; }          # body in $TMP/body
want() { # name, expected status, curl args...
  local name=$1 exp=$2; shift 2; local got; got=$(code "$@")
  [ "$got" = "$exp" ] && check "$name ($got)" ok || { check "$name (want $exp, got $got)" bad; head -c 300 "$TMP/body"; echo; }
}
has() { grep -q -- "$2" "$TMP/body" && check "$1" ok || { check "$1 (missing: $2)" bad; head -c 400 "$TMP/body"; echo; }; }
bearer() { printf 'Authorization: Bearer %s' "$(cat "$TMP/$1")"; }

mcp() { # route tokenfile tool -> status of tools/call in $TMP/mcp_status, body in $TMP/body ; initialize status in $TMP/init_status
  local H=(-H "$(bearer "$2")" -H 'content-type: application/json' -H 'accept: application/json, text/event-stream')
  curl -si "${H[@]}" "$MCP/$1" -d '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"1"}}}' > "$TMP/init"
  tr -d '\r' < "$TMP/init" > "$TMP/init.txt"; head -1 "$TMP/init.txt" | cut -d' ' -f2 > "$TMP/init_status"
  local sid; sid=$(grep -i '^mcp-session-id' "$TMP/init.txt" | cut -d' ' -f2 || true)
  if [ -z "$sid" ]; then cp "$TMP/init.txt" "$TMP/body"; echo none > "$TMP/mcp_status"; return; fi
  curl -s "${H[@]}" -H "mcp-session-id: $sid" "$MCP/$1" -d '{"jsonrpc":"2.0","method":"notifications/initialized"}' -o /dev/null
  curl -s "${H[@]}" -H "mcp-session-id: $sid" "$MCP/$1" -d '{"jsonrpc":"2.0","id":2,"method":"tools/list"}' > "$TMP/tools"
  curl -s -o "$TMP/body" -w '%{http_code}' "${H[@]}" -H "mcp-session-id: $sid" "$MCP/$1" -d "{\"jsonrpc\":\"2.0\",\"id\":3,\"method\":\"tools/call\",\"params\":{\"name\":\"$3\",\"arguments\":{}}}" > "$TMP/mcp_status"
}

run_tests() {
  mint alice; mint bob
  adm() { kubectl exec -n $NS deploy/spike-t09-stub -- python -c "import urllib.request as u;u.urlopen(u.Request('http://localhost:8080/admin/token/$1',data=b'{\"token\":\"$2\"}',method='POST'))"; }
  ALICE_SUB=$(python3 -c "import json,base64;t=open('$TMP/alice.tok').read().split('.')[1];t+='='*(-len(t)%4);print(json.loads(base64.urlsafe_b64decode(t))['sub'])")

  echo "== A2A (stub upstream; the real controller is behind a NetworkPolicy)"
  want "card, user with role agent.ai-agents.stub" 200 -H "$(bearer alice.tok)" $A2A/spike-t09-a2a/agents/ai-agents/stub/.well-known/agent-card.json
  want "card, user without the role" 403 -H "$(bearer bob.tok)" $A2A/spike-t09-a2a/agents/ai-agents/stub/.well-known/agent-card.json
  want "card, other agent the user has no role for" 403 -H "$(bearer alice.tok)" $A2A/spike-t09-a2a/agents/ai-agents/other/.well-known/agent-card.json
  want "card, no token" 401 $A2A/spike-t09-a2a/agents/ai-agents/stub/.well-known/agent-card.json
  want "unary SendMessage with the agent's exchanged token" 200 -H "$(bearer alice.agent.tok)" -H 'A2A-Version: 1.0' -H 'content-type: application/json' $A2A/spike-t09-a2a/agents/ai-agents/stub \
    -d '{"jsonrpc":"2.0","id":1,"method":"SendMessage","params":{"message":{"role":"ROLE_USER","messageId":"1","parts":[{"text":"hi"}]}}}'
  has "stub saw sub, azp and act.sub (passthrough keeps the token)" 'spike-t09-agent.*act'
  curl -sN -H "$(bearer alice.tok)" -H 'A2A-Version: 1.0' -H 'content-type: application/json' -H 'accept: text/event-stream' $A2A/spike-t09-a2a/agents/ai-agents/stub \
    -d '{"jsonrpc":"2.0","id":1,"method":"SendStreamingMessage","params":{"message":{"role":"ROLE_USER","messageId":"1","parts":[{"text":"hi"}]}}}' \
    | python3 -c "
import sys,time
t0=time.time();ts=[round(time.time()-t0,1) for l in sys.stdin if l.startswith('data:')]
open('$TMP/sse','w').write(' '.join(map(str,ts)))"
  read -ra ts < "$TMP/sse" || true; echo "      SSE event times (s): ${ts[*]}"
  [ "${#ts[@]}" -eq 4 ] && python3 -c "import sys;t=list(map(float,sys.argv[1:]));sys.exit(0 if t[-1]-t[0]>=2.5 else 1)" "${ts[@]}" && check "streaming arrives incrementally, not buffered" ok || check "streaming arrives incrementally" bad
  curl -sN -m 30 -H "$(bearer alice.tok)" -H 'content-type: application/json' $A2A/spike-t09-a2a/agents/ai-agents/stub/slow -d '{}' | python3 -c "
import sys,time
t0=time.time();n=0
for l in sys.stdin:
    if l.startswith('data:'): n+=1
print('      slow stream: %d events in %.0fs'%(n,time.time()-t0)); open('$TMP/slow','w').write(str(n))"
  [ "$(cat "$TMP/slow")" = 4 ] && check "20 s stream with 5 s gaps survives the timeouts" ok || check "slow stream" bad

  echo "== speech (OpenAI-compatible, passthrough)"
  printf 'RIFFfake' > "$TMP/a.wav"
  want "transcription, user with audio.transcribe" 200 -H "$(bearer alice.tok)" -F file=@"$TMP/a.wav" -F model=whisper-1 $A2A/spike-t09-speech/v1/audio/transcriptions
  has "transcription response" 'hello from the stub'
  has "upstream got its own key, not the user's JWT (opaque token, no sub)" '"opaque": true'
  want "transcription, user without the role" 403 -H "$(bearer bob.tok)" -F file=@"$TMP/a.wav" -F model=whisper-1 $A2A/spike-t09-speech/v1/audio/transcriptions
  want "speech, user with audio.speak" 200 -H "$(bearer alice.tok)" -H 'content-type: application/json' $A2A/spike-t09-speech/v1/audio/speech -d '{"model":"tts-1","input":"hi","voice":"alloy"}'
  want "speech, user without the role" 403 -H "$(bearer bob.tok)" -H 'content-type: application/json' $A2A/spike-t09-speech/v1/audio/speech -d '{"model":"tts-1","input":"hi","voice":"alloy"}'

  echo "== MCP, agent credential mode"
  mcp spike-t09-mcp/example-agent alice.tok example-agent_whoami
  [ "$(cat "$TMP/init_status")" = 200 ] && check "initialize (200)" ok || check "initialize ($(cat "$TMP/init_status"))" bad
  grep -q 'example-agent_whoami' "$TMP/tools" && check "tools/list shows prefixed tools" ok || check "tools/list" bad
  has "tools/call: server got the static agent key, not the user's token" 'agent-static-key'
  mcp spike-t09-mcp/example-agent alice.tok example-agent_danger
  grep -qi 'denied\|error\|unauthorized\|forbidden' "$TMP/body" && ! grep -q 'agent-static-key' "$TMP/body" && check "tools/call of a denied tool is refused" ok || check "denied tool call" bad
  mcp spike-t09-mcp/example-agent bob.tok example-agent_whoami
  ! grep -q 'agent-static-key' "$TMP/body" && check "user without mcp.example-agent cannot call tools" ok || check "role check on MCP" bad

  echo "== MCP, user credential mode (extAuth to the credential store)"
  mcp spike-t09-mcp/example-user alice.tok example-user_whoami
  [ "$(cat "$TMP/init_status")" = 403 ] && check "plain user token is refused (agents only, 403)" ok || check "agents-only rule ($(cat "$TMP/init_status"))" bad
  mcp spike-t09-mcp/example-user alice.agent.tok example-user_whoami
  [ "$(cat "$TMP/init_status")" = 403 ] && grep -qi 'x-harness-error: not_connected' "$TMP/init.txt" && grep -q 'not_connected' "$TMP/init.txt" \
    && check "not connected -> 403, x-harness-error: not_connected, JSON body" ok || { check "not-connected contract" bad; cat "$TMP/init.txt" | head -12; }
  adm "$ALICE_SUB" "ghu_alice_personal_token"
  mcp spike-t09-mcp/example-user alice.agent.tok example-user_whoami
  has "connected -> the server receives the user's own token" 'ghu_alice_personal_token'
  mcp spike-t09-mcp/example-user bob.agent.tok example-user_whoami
  [ "$(cat "$TMP/init_status")" = 403 ] && check "another user without a token is still not connected" ok || check "per-user isolation" bad
}

case "${1:-}" in
  dry-run) dry_run ;;
  up) up ;;
  test) run_tests; echo; echo "passed $PASS, failed $FAIL"; [ "$FAIL" = 0 ] ;;
  down) down ;;
  *) echo "usage: $0 dry-run|up|test|down"; exit 2 ;;
esac
