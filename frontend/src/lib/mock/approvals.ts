import { create } from "@bufbuild/protobuf";
import { Code, ConnectError } from "@connectrpc/connect";
import {
  ApprovalKind,
  ApprovalSchema,
  ApprovalState,
} from "../gen/harness/v1/common_pb";

const expires = (seconds: number) => ({
  seconds: BigInt(Math.floor(Date.now() / 1000) + seconds),
  nanos: 0,
});
export const mockApprovals = [
  create(ApprovalSchema, {
    isOwn: true,
    ownerDisplayName: "Mircea Anton",
    id: "approval-1",
    chatId: "c2",
    taskId: "t",
    agentName: "gitops-fixer",
    title: "Open a PR",
    description: "Restore the srcnat exclusion",
    state: ApprovalState.PENDING,
    kind: ApprovalKind.TOOL_APPROVAL,
    expiresAt: expires(3600),
    tools: [
      {
        id: "tool-1",
        name: "open_pull_request",
        args: {
          repository: "homelab-gitops",
          path: "terraform/mikrotik/firewall.tf",
        },
      },
    ],
  }),
  create(ApprovalSchema, {
    isOwn: true,
    ownerDisplayName: "Mircea Anton",
    id: "approval-2",
    chatId: "mock-question",
    taskId: "question",
    agentName: "rca-agent",
    title: "Question",
    state: ApprovalState.PENDING,
    kind: ApprovalKind.ASK_USER,
    expiresAt: expires(7200),
    questions: [
      {
        question: "Which environment?",
        choices: ["Production", "Staging"],
        multiple: false,
      },
      {
        question: "Which checks should run before the deploy?",
        choices: [
          "Smoke tests (fast, covers the critical paths)",
          "Full integration suite (slow, ~20 min)",
          "Manual canary review",
        ],
        multiple: true,
      },
      {
        question: "Anything else the deploy should know?",
        choices: [],
        multiple: false,
      },
    ],
  }),
  create(ApprovalSchema, {
    isOwn: true,
    ownerDisplayName: "Mircea Anton",
    id: "approval-3",
    chatId: "mock-expired",
    state: ApprovalState.EXPIRED,
    title: "Expired request",
    kind: ApprovalKind.TOOL_APPROVAL,
  }),
  create(ApprovalSchema, {
    isOwn: true,
    ownerDisplayName: "Mircea Anton",
    id: "approval-4",
    chatId: "mock-decided",
    state: ApprovalState.APPROVED,
    title: "Approved request",
    kind: ApprovalKind.TOOL_APPROVAL,
  }),
  create(ApprovalSchema, {
    isOwn: true,
    ownerDisplayName: "Mircea Anton",
    id: "approval-run",
    chatId: "rc-alert-0",
    taskId: "t",
    agentName: "homelab-lead",
    title: "Restart the collector",
    description:
      "Restart the monitoring collector pod in the edge cluster (monitoring/collector-0).",
    state: ApprovalState.PENDING,
    kind: ApprovalKind.TOOL_APPROVAL,
    expiresAt: expires(3600),
    tools: [
      {
        id: "run-tool-1",
        name: "restart_pod",
        args: { namespace: "monitoring", pod: "collector-0" },
      },
    ],
  }),
  create(ApprovalSchema, {
    id: "approval-other",
    chatId: "another-chat",
    taskId: "other-task",
    agentName: "gitops-fixer",
    title: "Deploy configuration",
    ownerDisplayName: "Alice Example",
    isOwn: false,
    state: ApprovalState.PENDING,
    kind: ApprovalKind.TOOL_APPROVAL,
    expiresAt: expires(5400),
    tools: [{ id: "other-tool", name: "deploy" }],
  }),
];
export function mockGet(id: string) {
  const a = mockApprovals.find((a) => a.id === id);
  if (!a) throw new ConnectError("approval not found", Code.NotFound);
  return a;
}
export function mockDecide(id: string, state: ApprovalState) {
  const a = mockGet(id);
  if (!a.isOwn && state !== ApprovalState.CANCELED)
    throw new ConnectError("only the owner can decide", Code.PermissionDenied);
  if (
    a.state !== ApprovalState.PENDING ||
    (a.expiresAt && Number(a.expiresAt.seconds) * 1000 <= Date.now())
  )
    throw new ConnectError(
      "approval already decided or expired",
      Code.FailedPrecondition,
    );
  a.state = state;
  return { approval: a };
}
