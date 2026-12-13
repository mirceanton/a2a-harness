import { create } from "@bufbuild/protobuf";
import { Code, ConnectError } from "@connectrpc/connect";
import {
  AutomationPolicy,
  AutomationSchema,
  type Automation,
} from "../gen/harness/v1/automation_pb";
import { AgentKind, RunSchema, TaskState } from "../gen/harness/v1/common_pb";
const run = (id: string, state: TaskState) =>
  create(RunSchema, {
    id: `run-${id}`,
    automationId: id,
    chatId: "c2",
    state,
    error: state === TaskState.FAILED ? "Backup failed" : "",
    startedAt: {
      seconds: BigInt(Math.floor(Date.now() / 1000) - 120),
      nanos: 0,
    },
  });
const rows = [
  create(AutomationSchema, {
    id: "alert",
    name: "Alertmanager triage",
    trigger: { case: "webhook", value: { url: "/api/hooks/alert" } },
    target: { name: "homelab-team", kind: AgentKind.TEAM },
    promptTemplate: "Investigate the alert",
    policy: AutomationPolicy.APPROVAL_REQUIRED,
    lastRun: run("alert", TaskState.INPUT_REQUIRED),
  }),
  create(AutomationSchema, {
    id: "nightly",
    name: "Nightly cluster health",
    trigger: {
      case: "schedule",
      value: { cron: "0 6 * * *", timeZone: "UTC" },
    },
    target: { name: "rca-agent", kind: AgentKind.AGENT },
    promptTemplate: "Check cluster health",
    policy: AutomationPolicy.READ_ONLY,
    lastRun: run("nightly", TaskState.COMPLETED),
  }),
  create(AutomationSchema, {
    id: "backup",
    name: "RouterOS config backup",
    paused: true,
    trigger: {
      case: "schedule",
      value: { cron: "0 3 * * *", timeZone: "UTC" },
    },
    target: { name: "mikrotik-agent", kind: AgentKind.AGENT },
    promptTemplate: "Check backup",
    policy: AutomationPolicy.READ_ONLY,
    lastRun: run("backup", TaskState.FAILED),
  }),
];
let counter = 0;
function get(id: string) {
  const row = rows.find((a) => a.id === id);
  if (!row) throw new ConnectError("Automation not found", Code.NotFound);
  return row;
}
export const mockAutomation = {
  listAutomations: () => ({ automations: rows }),
  getAutomation: (req: { automationId: string }) => ({
    automation: get(req.automationId),
  }),
  createAutomation: (req: { automation?: Automation }) => {
    if (!req.automation)
      throw new ConnectError("Missing automation", Code.InvalidArgument);
    const a = create(AutomationSchema, {
      ...req.automation,
      id: `new-${++counter}`,
    });
    if (a.trigger.case === "webhook")
      a.trigger.value.url = `/api/hooks/${a.id}`;
    rows.push(a);
    return {
      automation: a,
      webhookSecret:
        a.trigger.case === "webhook" ? `whsec_mock-${counter}` : "",
    };
  },
  updateAutomation: (req: { automation?: Automation }) => {
    if (!req.automation)
      throw new ConnectError("Missing automation", Code.InvalidArgument);
    const previous = get(req.automation.id);
    if (previous.trigger.case !== req.automation.trigger.case)
      throw new ConnectError(
        "Trigger type cannot change",
        Code.InvalidArgument,
      );
    const index = rows.indexOf(previous);
    rows[index] = req.automation;
    return { automation: rows[index] };
  },
  deleteAutomation: (req: { automationId: string }) => {
    rows.splice(rows.indexOf(get(req.automationId)), 1);
    return {};
  },
  pauseAutomation: (req: { automationId: string; paused: boolean }) => {
    const a = get(req.automationId);
    a.paused = req.paused;
    return { automation: a };
  },
  rotateWebhookSecret: (req: { automationId: string }) => {
    get(req.automationId);
    return { secret: `whsec_mock-${++counter}` };
  },
  testAutomation: (req: { automationId: string }) => {
    const a = get(req.automationId);
    a.lastRun = run(a.id, TaskState.SUBMITTED);
    return { run: a.lastRun };
  },
  listAutomationRuns: (req: { automationId: string }) => {
    const a = get(req.automationId);
    return { runs: a.lastRun ? [a.lastRun] : [] };
  },
};

// Use the same runs in the Inbox and automation detail views.
export function mockInboxRuns() {
  return {
    runs: rows.flatMap(({ name, lastRun, target, trigger }) =>
      lastRun
        ? [
            {
              ...lastRun,
              title: name,
              target,
              triggerDescription:
                trigger.case === "schedule"
                  ? `Cron · ${trigger.value.cron}`
                  : "Webhook · Alertmanager",
            },
          ]
        : [],
    ),
  };
}
