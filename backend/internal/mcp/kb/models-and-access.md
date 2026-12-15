# Models and access

## Models

Models are allowlisted at the gateway; the app never talks to providers directly. `list_models` returns the
allowlist: id, display name, description and route. A new agent's `model_id` must be one of these ids (or
empty for the deployment default). Model chats (the generic agent) let the user pick a model and MCP servers
per turn.

## Roles and access

Authorization is role-based, evaluated by the gateway from the user's Keycloak token:

- `model.<id>` — use a model on the llm listener.
- `mcp.<target>` — all tools of an MCP server; `tool.<target>.<tool>` — a single tool.
- A2A routes authorize agent and team calls on the user's roles too.

`get_my_access` evaluates the same gateway policies for the calling user and reports which models, MCP
servers, agents and teams are allowed, which roles grant each, and which items could not be evaluated. It is
the answer to "what can I use". An agent being allowed is not enough if its model is not: the report lists
`unavailable_model_ids` for agents whose model the user may not call.

## Budgets

Per-user token budgets (a daily and a monthly window) are enforced by the gateway on every model call that
carries the user's token. Agents use token passthrough, so a team's calls count against the user who started
the chat. A budget denial arrives as a 429 with `budget_reached`. `get_usage` shows the user's consumption:
totals, by model, by agent, by client and by source (chats, automations, other clients). MCP tool calls
themselves are not model calls and cost nothing; runs they start are metered as usual.