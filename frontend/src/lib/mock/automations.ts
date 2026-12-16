import { create } from "@bufbuild/protobuf";
import { Code, ConnectError } from "@connectrpc/connect";
import {
  AutomationPolicy,
  AutomationSchema,
  type Automation,
} from "../gen/harness/v1/automation_pb";
import { AgentKind } from "../gen/harness/v1/common_pb";
import type { ListAutomationRunsRequest } from "../gen/harness/v1/automation_pb";
import { addTestRun, filterRuns, latestRun, runsForAutomation } from "./runs";
const rows = [
  create(AutomationSchema, {
    id: "alert",
    name: "Alertmanager triage",
    trigger: { case: "webhook", value: { url: "/api/hooks/alert" } },
    target: { name: "homelab-team", kind: AgentKind.TEAM },
    promptTemplate: "Investigate the alert",
    policy: AutomationPolicy.APPROVAL_REQUIRED,
    lastRun: latestRun("alert"),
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
    lastRun: latestRun("nightly"),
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
    lastRun: latestRun("backup"),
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
    a.lastRun = addTestRun(a);
    return { run: a.lastRun };
  },
  listAutomationRuns: (req: ListAutomationRunsRequest) => {
    get(req.automationId);
    const runs = filterRuns(runsForAutomation(req.automationId), req);
    const size = req.pageSize > 0 ? req.pageSize : 50;
    const offset = req.pageToken ? Number(req.pageToken) : 0;
    return {
      runs: runs.slice(offset, offset + size),
      nextPageToken: offset + size < runs.length ? String(offset + size) : "",
    };
  },
};
