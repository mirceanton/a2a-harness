# The GitOps change flow

Agent and team definitions change only through Git. The app renders the change, checks it, and opens a pull
request with its own GitHub App identity; a human administrator reviews and merges; Flux deploys; Kagent
reports the agent Ready. The app follows the PR and the rollout.

## Two steps: preview, then open

1. **`preview_agent_change`** — renders the exact Git files the change would write, runs the GitOps checker,
   and returns:
   - `files` — each path and its full YAML,
   - `messages` — findings, `ERROR` or `WARN`. **A change with an ERROR cannot be opened.**
   - `deleted_paths` — files a delete or replacement removes,
   - `preview_token` — a signed token binding this exact change to the calling user.
   Show the user the files and findings. Previewing writes nothing.
2. **`open_agent_change`** — pass the **identical** change plus the `preview_token`. The token must match the
   change and the user; a mismatch or an edited change is refused. This opens the PR and returns the change
   `id` and `pr_url`. Report the PR URL to the user.

The preview token is short-lived and single-purpose: it authorizes opening exactly what was previewed, not a
different change. Re-preview if the change is edited.

## Validation

The checker runs against the repository with the change applied and reports only findings the change
introduces (pre-existing problems elsewhere never block it). It checks paths stay under `agents/` and
`teams/`, the model is allowlisted, and server/tool references exist in the cluster catalog. References are
checked fail-closed: if the catalog cannot be read, the change is refused.

## Tracking

`get_agent_change` reports the state:

- `pr_open` — PR waiting for an administrator to merge.
- `merged` — merged; Flux has not made the agent Ready yet.
- `ready` — the Agent is Ready (or removed, for a delete).
- `failed` — merged but not Ready after 30 minutes; still tracked, may turn ready.
- `closed` — PR closed without merging.

It also carries the live Agent's conditions (Accepted, ResolvedRefs, Compatible, Ready) and a `message`
explaining why it is not ready yet.

## What the assistant must not do

Never approve or merge the pull request, and never approve tool approvals. Those are human decisions. The
assistant proposes and reports; an administrator decides. Deleting an agent prunes its cluster objects but
leaves identity/token objects (they carry prune-disabled); a full cleanup removes the Keycloak client too.