# Agents and teams

## What they are

An **agent** is a Kagent resource: a system prompt (instructions), one model, and a set of MCP tools it may
call. A **team** is a lead that delegates to member agents, in parallel or sequentially. Both are deployed
from Git by Flux; the app never writes to the cluster directly. `list_agents` shows the catalog with each
entry's kind, description, model, tools, members and status, plus any open change.

## Definition fields

`get_agent_definition` reads one back from Git; the same shape is what a change proposes:

- `name` — DNS-style identifier (lower-case letters, digits, hyphens); the stable catalog name.
- `kind` — `agent` or `team`.
- `description` — short user-facing text for the picker.
- `instructions` — the system prompt: role, behaviour, limits.
- `model_id` — from `list_models`; empty takes the default. Teams usually delegate and leave it empty.
- `tools` — a list of `{server_id, tool_names, approval_tool_names}`. **A server with no `tool_names` is not
  bound.** List the exact tools to enable; list every tool to enable the whole server. `approval_tool_names`
  is a subset of `tool_names` that pauses for human approval before running.
- `credential_references` — Git Secret references from `list_credential_references` the agent may use.
- `member_names`, `team_strategy` — teams only: the member agent names and `parallel` (default) or `sequential`.

## Permissions

Anyone signed in may **propose a new** agent or team. **Edit and delete** need the harness-admin role and only
work on **app-managed** agents (created through the app's flow, `app_managed: true`). Agents created directly
in Git by an operator are not app-managed and cannot be changed here.

## How a change ships

Changes go through the GitOps flow: `preview_agent_change` renders the exact files and runs the checks, then
`open_agent_change` opens a pull request an administrator reviews and merges. See the GitOps change flow
article. Nothing is live until the PR merges and Flux rolls it out and Kagent reports the agent Ready.