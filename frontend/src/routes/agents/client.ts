import { Code, ConnectError } from "@connectrpc/connect";
import { clients } from "#lib/api/clients.ts";
import {
  type Agent,
  type AgentChange,
  type AgentChangeSpec,
  type McpServer,
  type Model,
} from "#lib/gen/harness/v1/agent_pb.ts";
import { AgentKind } from "#lib/gen/harness/v1/common_pb.ts";

/**
 * Typed wrapper over AgentService (backend T28; lib/mock/agents.ts serves the
 * same methods in mock mode). Everything here is read-only catalog data or a
 * Git pull request: the app never writes to the cluster.
 */
export const agentsApi = {
  list: async (): Promise<Agent[]> => {
    const all: Agent[] = [];
    let pageToken = "";
    do {
      const page = await clients.agent.listAgents({ pageSize: 100, pageToken });
      all.push(...page.agents);
      pageToken = page.nextPageToken;
    } while (pageToken);
    return all;
  },
  models: async (): Promise<Model[]> => {
    const all: Model[] = [];
    let pageToken = "";
    do {
      const page = await clients.agent.listModels({ pageSize: 100, pageToken });
      all.push(...page.models);
      pageToken = page.nextPageToken;
    } while (pageToken);
    return all;
  },
  /** catalog: true is the New agent form's source (T28); the chat picker uses false. */
  mcpServers: async (catalog = true): Promise<McpServer[]> => {
    const all: McpServer[] = [];
    let pageToken = "";
    do {
      const page = await clients.agent.listMcpServers({
        pageSize: 100,
        pageToken,
        catalog,
      });
      all.push(...page.servers);
      pageToken = page.nextPageToken;
    } while (pageToken);
    return all;
  },
  credentialReferences: async (): Promise<string[]> => {
    const all: string[] = [];
    let pageToken = "";
    do {
      const page = await clients.agent.listCredentialReferences({
        pageSize: 100,
        pageToken,
      });
      all.push(...page.references);
      pageToken = page.nextPageToken;
    } while (pageToken);
    return all;
  },
  /** The definition as it is in Git, for edit prefill; app_managed gates Edit/Delete. */
  definition: (name: string) => clients.agent.getAgentDefinition({ name }),
  preview: (change: AgentChangeSpec) =>
    clients.agent.previewAgentChange({ change }),
  open: (change: AgentChangeSpec, previewToken: string) =>
    clients.agent.openAgentChange({ change, previewToken }),
  change: (changeId: string) => clients.agent.getAgentChange({ changeId }),
};

/** Error codes from docs/deploy/checkpoint-6.md ("Notes for T29"). */
export function agentError(error: unknown): string {
  const e = ConnectError.from(error);
  if (e.rawMessage) return e.rawMessage;
  switch (e.code) {
    case Code.PermissionDenied:
      return "Only admins can edit or delete agents and teams.";
    case Code.FailedPrecondition:
      return "The change cannot be applied right now.";
    case Code.AlreadyExists:
      return "That name is taken, or a change for it is already open.";
    case Code.NotFound:
      return "Not found in the catalogue.";
    default:
      return "Unable to complete the agent request.";
  }
}

/**
 * AgentChange.state values (documented in the proto): pr_open → merged/closed
 * → ready/failed. A failed change is still tracked and may turn ready.
 */
export const CHANGE_PR_OPEN = "pr_open";
export const CHANGE_MERGED = "merged";
export const CHANGE_READY = "ready";
export const CHANGE_FAILED = "failed";
export const CHANGE_CLOSED = "closed";

/** A change still rolling out: the card keeps polling GetAgentChange for it. */
export function changePending(change?: AgentChange): boolean {
  return (
    !!change &&
    (change.state === CHANGE_PR_OPEN ||
      change.state === CHANGE_MERGED ||
      change.state === CHANGE_FAILED)
  );
}

export type CardState =
  | "ready"
  | "degraded"
  | "waiting"
  | "pr_open"
  | "merged"
  | "failed"
  | "closed";

/** Card badge state: a tracked change wins over the catalog readiness. */
export function cardState(agent: Agent): CardState {
  const change = agent.change;
  if (change && change.state !== CHANGE_READY) {
    if (change.state === CHANGE_MERGED) return "merged";
    if (change.state === CHANGE_FAILED) return "failed";
    if (change.state === CHANGE_CLOSED) return "closed";
    return "pr_open";
  }
  if (agent.status === "ready") return "ready";
  if (agent.status === "degraded") return "degraded";
  return "waiting";
}

/** Badge text; the PR number rides along while a change is tracked. */
export function cardBadge(agent: Agent): string {
  const state = cardState(agent);
  const pr = agent.change?.prNumber;
  switch (state) {
    case "pr_open":
      return pr ? `PR #${pr} open` : "PR open";
    case "merged":
      return "Merged · waiting for Flux";
    case "failed":
      return "Failed";
    case "closed":
      return "PR closed";
    case "waiting":
      return "Waiting";
    case "degraded":
      return "Degraded";
    default:
      return agent.kind === AgentKind.TEAM ? "Git" : "Ready";
  }
}

/**
 * Tooltip: what the state means, then AgentChange.message (the first failing
 * condition, ResolvedRefs first) and the live conditions behind it.
 */
export function changeTooltip(agent: Agent): string {
  const state = cardState(agent);
  const lines: Record<CardState, string> = {
    ready: "Ready: Flux applied the bundle and the Agent is Ready.",
    degraded:
      "Degraded: the Agent is Ready, but its card could not be fetched through the gateway. Check gateway connectivity and access permissions.",
    waiting: "Waiting: the Agent is not Ready yet.",
    pr_open: "Pull request open: waiting for review, merge and Flux.",
    merged:
      "Merged: waiting for Flux to apply it and the Agent to become Ready.",
    failed:
      "Failed: not Ready after the rollout window. Still tracked; may turn ready.",
    closed: "The pull request was closed without merging.",
  };
  const out = [lines[state]];
  const change = agent.change;
  if (change?.message) out.push(change.message);
  for (const c of change?.conditions ?? [])
    if (c.status !== "True") out.push(`${c.type}: ${c.message || c.reason}`);
  return out.join("\n");
}

/** Chat deep link: the home composer preselects the target from ?agent=. */
export function chatHref(agent: Pick<Agent, "name">): string {
  return `/?agent=${encodeURIComponent(agent.name)}`;
}

/** Edit deep link: the same form, prefilled from GetAgentDefinition. */
export function editHref(agent: Agent): string {
  const base = agent.kind === AgentKind.TEAM ? "/teams/new" : "/agents/new";
  return `${base}?edit=${encodeURIComponent(agent.name)}`;
}

/**
 * Poll cadence; tests shrink it instead of waiting 5s per tick. A failed change
 * is still tracked by the backend (it may recover) but is not worth 5-second
 * polling: it is checked at failedIntervalMs.
 */
export const pollingConfig = { intervalMs: 5000, failedIntervalMs: 30000 };

/** Consecutive transient errors tolerated before a poll gives up. */
const MAX_POLL_ERRORS = 5;

/**
 * Poll GetAgentChange until the rollout settles (ready or closed). Failed keeps
 * polling, slowly, and only reports a changed state. Calls never overlap, a
 * transient error backs off instead of ending the poll, and NotFound stops it.
 * Returns a stop function.
 */
export function pollChange(
  changeId: string,
  onUpdate: (change: AgentChange) => void,
  intervalMs = pollingConfig.intervalMs,
  failedIntervalMs = pollingConfig.failedIntervalMs,
): () => void {
  let stopped = false;
  let timer: ReturnType<typeof setTimeout> | undefined;
  let errors = 0;
  let last = "";
  const stop = () => {
    stopped = true;
    if (timer) clearTimeout(timer);
  };
  const schedule = (ms: number) => {
    if (!stopped) timer = setTimeout(tick, ms);
  };
  async function tick() {
    if (stopped) return;
    try {
      const { change } = await agentsApi.change(changeId);
      if (stopped) return;
      errors = 0;
      if (!change) return stop();
      if (change.state !== last || change.message !== lastMessage) {
        last = change.state;
        lastMessage = change.message;
        onUpdate(change);
      }
      if (change.state === CHANGE_READY || change.state === CHANGE_CLOSED)
        return stop();
      schedule(change.state === CHANGE_FAILED ? failedIntervalMs : intervalMs);
    } catch (e) {
      if (stopped) return;
      if (
        ConnectError.from(e).code === Code.NotFound ||
        ++errors >= MAX_POLL_ERRORS
      )
        return stop(); // the list refresh shows what became of it
      schedule(Math.min(intervalMs * 2 ** errors, 60000));
    }
  }
  let lastMessage = "";
  schedule(intervalMs);
  return stop;
}

/** Only http(s) URLs are ever loaded as images or opened as links. */
export function httpUrl(value: string): string {
  return /^https?:\/\/[^\s<>"']+$/i.test(value) ? value : "";
}

const MUTATING =
  /(^|_)(create|update|delete|remove|add|set|write|put|post|patch|apply|run|exec|execute|call|trigger|restart|reboot|scale|start|stop|kill|move|rename|replace|merge|push|send|reorder|clear|reset|drop|edit|bulk|upload|install|uninstall|enable|disable|revoke|grant|approve|reject|cancel|rollout|rollback|patch|mutate)(_|$)/i;

/**
 * Catalog tools carry no approval metadata, so the form preselects approval
 * for tools whose names look like they change things. A hint, not a guarantee:
 * the owner reviews the list, and the PR shows exactly what was chosen.
 */
export function looksMutating(tool: string): boolean {
  return MUTATING.test(tool);
}

/** Edit/Delete gating: admins only, and only app-managed entries. */
export function canManage(agent: Agent, isAdmin: boolean): boolean {
  return isAdmin && agent.appManaged;
}

/** Why Edit/Delete are unavailable, for the disabled buttons' tooltip. */
export function manageTooltip(agent: Agent, isAdmin: boolean): string {
  if (!isAdmin) return "Only admins can edit or delete agents and teams.";
  if (!agent.appManaged)
    return "This agent was written by hand or migrated; it is read-only in the app. Change it in Git.";
  return "";
}
