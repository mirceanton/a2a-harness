import { create } from "@bufbuild/protobuf";
import { Code, ConnectError } from "@connectrpc/connect";
import type { Automation } from "../gen/harness/v1/automation_pb";
import {
  AgentKind,
  MessageAuthor,
  Origin,
  RunSchema,
  TaskState,
  type Run,
} from "../gen/harness/v1/common_pb";
import type { ListRunsRequest } from "../gen/harness/v1/inbox_pb";
import { addRunChat, FIXTURES } from "./chat-fixtures";

/**
 * In-memory run history for VITE_MOCK_API=1. Each run owns a chat fixture
 * (addRunChat) so run detail can derive its transcript and activity from
 * GetChat, the same way it does against the real backend.
 */

// Mirrors the automations in automations.ts; kept here so runs.ts has no
// import cycle with it.
const META: Record<
  string,
  { name: string; target: string; kind: AgentKind; trigger: string }
> = {
  alert: {
    name: "Alertmanager triage",
    target: "homelab-team",
    kind: AgentKind.TEAM,
    trigger: "Alertmanager webhook",
  },
  nightly: {
    name: "Nightly cluster health",
    target: "rca-agent",
    kind: AgentKind.AGENT,
    trigger: "Schedule 2026-12-17 06:00 UTC",
  },
  backup: {
    name: "RouterOS config backup",
    target: "mikrotik-agent",
    kind: AgentKind.AGENT,
    trigger: "Schedule 2026-12-17 03:00 UTC",
  },
};

const now = Math.floor(Date.now() / 1000);
/** Always in the past: daysAgo days back, minus a per-run offset. */
const start = (daysAgo: number, offsetHours: number) =>
  now - daysAgo * 86400 - offsetHours * 3600;

interface Spec {
  id: string;
  automation: string;
  daysAgo: number;
  offsetHours: number;
  state: TaskState;
  activeSeconds?: number;
  error?: string;
  prompt: string;
  tool?: { server: string; name: string; args: string; result: string };
  answer: string;
  approval?: { id: string; description: string; toolName: string };
}

const SPECS: Spec[] = [
  {
    id: "run-alert-0",
    automation: "alert",
    daysAgo: 0,
    offsetHours: 2,
    state: TaskState.INPUT_REQUIRED,
    prompt:
      "Investigate the TargetDown alert for the monitoring collector in the edge cluster. Check current metrics and recommend the next step.",
    tool: {
      server: "prometheus",
      name: "get_targets",
      args: 'cluster="edge", job="collector"',
      result: "Target down; the last three scrapes timed out.",
    },
    answer:
      "The collector stopped responding after the edge node rebooted, while the other monitoring targets stayed healthy. I requested approval to restart just the collector. No restart has been issued.",
    approval: {
      id: "approval-run",
      description:
        "Restart the monitoring collector pod in the edge cluster (monitoring/collector-0).",
      toolName: "restart_pod",
    },
  },
  {
    id: "run-nightly-0",
    automation: "nightly",
    daysAgo: 0,
    offsetHours: 5,
    state: TaskState.COMPLETED,
    activeSeconds: 54,
    prompt:
      "Check cluster health and report anything that changed since the previous run.",
    tool: {
      server: "kubernetes",
      name: "list_pods",
      args: "all namespaces",
      result:
        "46 pods running across three active nodes; the spare node has no scheduled workloads.",
    },
    answer:
      "Three nodes are online and all 46 pods are running. The spare node is still cordoned from yesterday's maintenance. There are no workload changes to report.",
  },
  {
    id: "run-backup-0",
    automation: "backup",
    daysAgo: 0,
    offsetHours: 8,
    state: TaskState.COMPLETED,
    activeSeconds: 68,
    prompt:
      "Check the RouterOS config backup and flag missed jobs or checksum errors.",
    tool: {
      server: "mikrotik",
      name: "export_config",
      args: "router rb5009",
      result: "Export completed; checksum verification passed.",
    },
    answer:
      "The config export finished and its checksum matches. No overnight jobs were missed. The next verification run is tomorrow at 03:00.",
  },
  {
    id: "run-backup-1",
    automation: "backup",
    daysAgo: 4,
    offsetHours: 6,
    state: TaskState.FAILED,
    activeSeconds: 120,
    error: "RouterOS API unreachable: connection timed out",
    prompt:
      "Check the RouterOS config backup and flag missed jobs or checksum errors.",
    tool: {
      server: "mikrotik",
      name: "export_config",
      args: "router rb5009",
      result: "Connection timed out. A retry also timed out.",
    },
    answer:
      "The RouterOS API did not respond, so the backup could not be verified. I did not change any configuration.",
  },
  {
    id: "run-nightly-1",
    automation: "nightly",
    daysAgo: 1,
    offsetHours: 4,
    state: TaskState.COMPLETED,
    activeSeconds: 45,
    prompt:
      "Check cluster health and report anything that changed since the previous run.",
    tool: {
      server: "kubernetes",
      name: "get_events",
      args: "all namespaces",
      result:
        "The spare node was marked unschedulable during planned maintenance.",
    },
    answer:
      "The spare node is now cordoned. All active workloads stayed healthy, with no pending pods.",
  },
  {
    id: "run-alert-1",
    automation: "alert",
    daysAgo: 2,
    offsetHours: 3,
    state: TaskState.COMPLETED,
    activeSeconds: 95,
    prompt:
      "Investigate the HighCPU alert on server-1. Check current metrics and recommend the next step.",
    tool: {
      server: "prometheus",
      name: "query_range",
      args: 'instance="server-1", job="node"',
      result: "CPU returned to baseline after the batch job finished.",
    },
    answer:
      "The alert resolved on its own once the nightly batch job finished. No action was needed and nothing was changed.",
  },
  {
    id: "run-backup-2",
    automation: "backup",
    daysAgo: 11,
    offsetHours: 7,
    state: TaskState.COMPLETED,
    activeSeconds: 81,
    prompt:
      "Check the RouterOS config backup and flag missed jobs or checksum errors.",
    tool: {
      server: "mikrotik",
      name: "export_config",
      args: "router rb5009",
      result: "Both overnight exports passed verification.",
    },
    answer: "Both overnight exports passed verification. No jobs were missed.",
  },
  {
    id: "run-nightly-2",
    automation: "nightly",
    daysAgo: 14,
    offsetHours: 5,
    state: TaskState.COMPLETED,
    activeSeconds: 38,
    prompt:
      "Check cluster health and report anything that changed since the previous run.",
    tool: {
      server: "kubernetes",
      name: "list_pods",
      args: "all namespaces",
      result: "All pods running; node-2 memory pressure eased.",
    },
    answer:
      "No workload changes. Memory pressure on node-2 eased after the Loki limit raise.",
  },
  {
    id: "run-backup-3",
    automation: "backup",
    daysAgo: 20,
    offsetHours: 6,
    state: TaskState.COMPLETED,
    activeSeconds: 72,
    prompt:
      "Check the RouterOS config backup and flag missed jobs or checksum errors.",
    tool: {
      server: "mikrotik",
      name: "export_config",
      args: "router rb5009",
      result: "The weekly export completed; checksum matched.",
    },
    answer: "The weekly export completed and its checksum matched.",
  },
  {
    id: "run-nightly-3",
    automation: "nightly",
    daysAgo: 35,
    offsetHours: 4,
    state: TaskState.FAILED,
    activeSeconds: 60,
    error: "Cluster API unavailable during the maintenance window",
    prompt:
      "Check cluster health and report anything that changed since the previous run.",
    answer:
      "The cluster API was unavailable during the maintenance window, so health could not be checked. No changes were made.",
  },
];

export const RUNS: Run[] = SPECS.map((spec) => {
  const meta = META[spec.automation];
  const startedAt = start(spec.daysAgo, spec.offsetHours);
  const chatId = `rc-${spec.id.slice(4)}`;
  addRunChat({
    id: chatId,
    automationId: spec.automation,
    title: meta.name,
    agentName: meta.target,
    agentKind: meta.kind,
    prompt: spec.prompt,
    tool: spec.tool,
    answer: spec.answer,
    state: spec.state,
    startSeconds: startedAt,
    approval: spec.approval,
  });
  const finished =
    spec.state === TaskState.COMPLETED || spec.state === TaskState.FAILED;
  return create(RunSchema, {
    id: spec.id,
    automationId: spec.automation,
    chatId,
    title: meta.name,
    target: { name: meta.target, kind: meta.kind },
    state: spec.state,
    triggerDescription: meta.trigger,
    startedAt: { seconds: BigInt(startedAt), nanos: 0 },
    finishedAt: finished
      ? {
          seconds: BigInt(startedAt + (spec.activeSeconds ?? 0) + 30),
          nanos: 0,
        }
      : undefined,
    error: spec.error ?? "",
    activeSeconds: BigInt(finished ? (spec.activeSeconds ?? 0) : 0),
  });
});

/** Shared filter semantics for ListRuns and ListAutomationRuns. */
export function filterRuns(
  list: Run[],
  req: {
    state?: TaskState;
    startedAfter?: { seconds: bigint };
    chatId?: string;
  },
): Run[] {
  return list.filter(
    (run) =>
      (!req.state || run.state === req.state) &&
      (!req.startedAfter ||
        (run.startedAt && run.startedAt.seconds > req.startedAfter.seconds)) &&
      (!req.chatId || run.chatId === req.chatId),
  );
}

const byNewest = (a: Run, b: Run) =>
  Number((b.startedAt?.seconds ?? 0n) - (a.startedAt?.seconds ?? 0n));

export function mockListRuns(req: ListRunsRequest) {
  const filtered = filterRuns(RUNS, req).sort(byNewest);
  const size = req.pageSize > 0 ? req.pageSize : 50;
  const offset = req.pageToken ? Number(req.pageToken) : 0;
  const page = filtered.slice(offset, offset + size);
  return {
    runs: page,
    nextPageToken: offset + size < filtered.length ? String(offset + size) : "",
  };
}

export function mockGetRun(req: { runId: string }) {
  const run = RUNS.find((r) => r.id === req.runId);
  if (!run) throw new ConnectError("run not found", Code.NotFound);
  return { run };
}

export function runsForAutomation(automationId: string): Run[] {
  return RUNS.filter((r) => r.automationId === automationId).sort(byNewest);
}

export function latestRun(automationId: string): Run | undefined {
  return runsForAutomation(automationId)[0];
}

let testCounter = 0;

/** A manual test run: queued, with a fresh chat carrying the prompt. */
export function addTestRun(a: Automation): Run {
  const id = `run-test-${++testCounter}`;
  const chatId = `rc-test-${testCounter}`;
  const seconds = BigInt(Math.floor(Date.now() / 1000));
  FIXTURES[chatId] = {
    chat: {
      id: chatId,
      title: a.name,
      targetLocked: true,
      origin: Origin.AUTOMATION_RUN,
      automationId: a.id,
      updatedAt: { seconds, nanos: 0 },
      target: {
        target: {
          case: "agent",
          value: {
            name: a.target?.name ?? "",
            kind: a.target?.kind ?? AgentKind.AGENT,
          },
        },
      },
    },
    messages: [
      {
        id: `${chatId}-u`,
        author: MessageAuthor.USER,
        parts: [{ content: { case: "text", value: a.promptTemplate } }],
        createdAt: { seconds, nanos: 0 },
      },
    ],
    events: [],
  };
  const run = create(RunSchema, {
    id,
    automationId: a.id,
    chatId,
    title: a.name,
    target: a.target,
    state: TaskState.SUBMITTED,
    triggerDescription: "Manual test",
    startedAt: { seconds, nanos: 0 },
  });
  RUNS.unshift(run);
  return run;
}
