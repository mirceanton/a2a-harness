import type { MessageInitShape } from "@bufbuild/protobuf";
import {
  ChatGroup,
  type ChatEventSchema,
  type ChatSchema,
} from "../gen/harness/v1/chat_pb";
import {
  AgentKind,
  ApprovalKind,
  ApprovalState,
  MessageAuthor,
  TaskState,
  type MessageSchema,
  type PartSchema,
} from "../gen/harness/v1/common_pb";

/** Sample conversations for VITE_MOCK_API=1, mirroring mockups/source/Chat and Threads. */

type Ev = MessageInitShape<typeof ChatEventSchema>;
type Part = MessageInitShape<typeof PartSchema>;

const T0 = 1_797_000_000n;
let tick = 0n;
function ts(): { seconds: bigint; nanos: number } {
  return { seconds: T0 + tick++, nanos: 0 };
}
type EventInit = NonNullable<Ev["event"]>;
type Case = NonNullable<EventInit["case"]>;
function ev(id: number, event: EventInit): Ev;
function ev<C extends Case>(
  id: number,
  name: C,
  value: Extract<EventInit, { case: C }>["value"],
): Ev;
function ev(id: number, a: EventInit | string, value?: unknown): Ev {
  const event = (typeof a === "string" ? { case: a, value } : a) as EventInit;
  return { id: String(id), createdAt: ts(), event };
}
const text = (t: string): Part[] => [{ content: { case: "text", value: t } }];
const msg = (id: string, agentName: string, body: string) => ({
  id,
  author: MessageAuthor.AGENT,
  agentName,
  parts: text(body),
  taskId: "t",
});

export interface Fixture {
  chat: MessageInitShape<typeof ChatSchema>;
  messages: MessageInitShape<typeof MessageSchema>[];
  events: Ev[];
  /** Milliseconds between streamed events; 0 returns them in the snapshot instead. */
  liveDelayMs?: number;
}

const model = {
  case: "model" as const,
  value: { modelId: "Sonnet 5.5", mcpServerIds: ["kubernetes", "prometheus"] },
};
const team = {
  case: "agent" as const,
  value: { name: "homelab-team", kind: AgentKind.TEAM },
};

tick = 0n;
const podsAnswer =
  "1. `loki/loki-0`: 17 restarts, OOMKilled at the 512Mi limit\n2. `media/jellyfin-6d9f…`: 9 restarts, NFS mount denied since 07:42\n3. `home/zigbee2mqtt-0`: 4 restarts, USB adapter reset\n\nLoki is the clearest fix: raise its memory limit to 1Gi and the OOM kills should stop. The Jellyfin errors look like a storage or network problem rather than a pod problem, so a chat with homelab-team is the better place for that one.";

const pods: Fixture = {
  chat: {
    id: "c1",
    title: "Pods restarting the most",
    targetLocked: true,
    target: { target: model },
  },
  messages: [
    {
      id: "m1",
      author: MessageAuthor.USER,
      parts: [
        {
          content: {
            case: "file",
            value: { id: "a1", name: "restarts.png", sizeBytes: 212n * 1024n },
          },
        },
        ...text("Which pods restarted the most in the last 24 hours?"),
      ],
    },
  ],
  events: [
    ev(1, {
      case: "taskStateChange",
      value: { taskId: "t", state: TaskState.WORKING },
    }),
    ev(2, "toolCallStarted", {
      id: "k1",
      serverId: "kubernetes",
      toolName: "list_pods",
      arguments: { sort: "restarts" },
    }),
    ev(3, "toolCallFinished", {
      id: "k1",
      serverId: "kubernetes",
      toolName: "list_pods",
      arguments: { sort: "restarts" },
      result: { count: 42 },
      summary: "42 pods returned",
      durationMs: 180n,
    }),
    ev(4, { case: "messageStarted", value: { message: msg("a1", "", "") } }),
    ev(5, {
      case: "messageDelta",
      value: { messageId: "a1", text: podsAnswer },
    }),
    ev(6, {
      case: "messageCompleted",
      value: { message: msg("a1", "", podsAnswer) },
    }),
    ev(7, {
      case: "taskStateChange",
      value: { taskId: "t", state: TaskState.COMPLETED },
    }),
  ],
};

tick = 100n;
const nfs: Fixture = {
  chat: {
    id: "c2",
    title: "NFS mounts failing in media ns",
    targetLocked: true,
    target: { target: team },
    waitingForApproval: true,
  },
  messages: [
    {
      id: "m2",
      author: MessageAuthor.USER,
      parts: [
        {
          content: {
            case: "file",
            value: {
              id: "a2",
              name: "media-events.txt",
              sizeBytes: 4n * 1024n,
            },
          },
        },
        ...text(
          "Pods in the media namespace can't mount the NFS share from the NAS since this morning. Can you look into it?",
        ),
      ],
    },
  ],
  events: [
    ev(1, {
      case: "taskStateChange",
      value: { taskId: "t", state: TaskState.WORKING },
    }),
    ev(2, {
      case: "messageStarted",
      value: { message: msg("b1", "homelab-lead", "") },
    }),
    ev(3, "messageCompleted", {
      message: msg(
        "b1",
        "homelab-lead",
        "Checking the cluster, the NAS and the network in parallel.",
      ),
    }),
    ev(4, "subAgentFinding", {
      agentName: "rca-agent",
      parts: text(
        "14 pods stuck in ContainerCreating: `access denied by server`",
      ),
    }),
    ev(5, "subAgentFinding", {
      agentName: "truenas-agent",
      parts: text(
        "NFS healthy. Export `/mnt/tank/media` allows 10.0.20.0/24 only",
      ),
    }),
    ev(6, "subAgentFinding", {
      agentName: "mikrotik-agent",
      parts: text(
        "Since 07:42 pod egress is SNATed to 10.0.30.5 (srcnat rule 12)",
      ),
    }),
    ev(7, {
      case: "messageStarted",
      value: { message: msg("b2", "homelab-lead", "") },
    }),
    ev(8, "messageCompleted", {
      message: msg(
        "b2",
        "homelab-lead",
        "Root cause: this morning's firewall change dropped the srcnat exclusion for the storage VLAN, so the NAS sees the wrong source. gitops-fixer has a fix ready.",
      ),
    }),
    ev(9, "approvalRequested", {
      taskId: "t",
      agentName: "gitops-fixer",
      kind: ApprovalKind.UNSPECIFIED,
      state: ApprovalState.PENDING,
      description:
        "Open a PR on `homelab-gitops` restoring the srcnat exclusion in `terraform/mikrotik/firewall.tf` (+4 −1)",
    }),
    ev(10, {
      case: "taskStateChange",
      value: { taskId: "t", state: TaskState.INPUT_REQUIRED },
    }),
  ],
};

tick = 200n;
const fluxText =
  "That error means the `Kustomization` can't find the path you gave it. Check that `./apps/media` exists in the source revision, then run:\n\n```sh\nflux reconcile kustomization media --with-source\n```\n\nIf the path is right, the **GitRepository** probably hasn't synced yet.";
const flux: Fixture = {
  chat: {
    id: "c3",
    title: "Explain this Flux error",
    targetLocked: true,
    target: {
      target: {
        case: "model",
        value: { modelId: "Sonnet 5.5", mcpServerIds: [] },
      },
    },
  },
  messages: [
    {
      id: "m3",
      author: MessageAuthor.USER,
      parts: text(
        "kustomize build failed: no such file or directory ./apps/media. What does it mean?",
      ),
    },
  ],
  liveDelayMs: 350,
  events: [
    ev(1, {
      case: "taskStateChange",
      value: { taskId: "t", state: TaskState.WORKING },
    }),
    ev(2, { case: "messageStarted", value: { message: msg("f1", "", "") } }),
    ...fluxText.match(/[\s\S]{1,28}/g)!.map((part, i) =>
      ev(3 + i, "messageDelta", {
        messageId: "f1",
        text: part,
        append: true,
      }),
    ),
    ev(40, {
      case: "messageCompleted",
      value: { message: msg("f1", "", fluxText) },
    }),
    ev(41, {
      case: "taskStateChange",
      value: { taskId: "t", state: TaskState.COMPLETED },
    }),
  ],
};

export const FIXTURES: Record<string, Fixture> = {
  c1: pods,
  c2: nfs,
  c3: flux,
};

export interface HistoryRow {
  id: string;
  title: string;
  agent?: string;
  waiting?: boolean;
}
export const HISTORY: { group: ChatGroup; rows: HistoryRow[] }[] = [
  {
    group: ChatGroup.TODAY,
    rows: [
      { id: "c1", title: "Pods restarting the most" },
      {
        id: "c2",
        title: "NFS mounts failing in media ns",
        agent: "homelab-team",
        waiting: true,
      },
    ],
  },
  {
    group: ChatGroup.YESTERDAY,
    rows: [
      {
        id: "c4",
        title: "Why is sfp-plus3 flapping?",
        agent: "mikrotik-agent",
      },
      { id: "c3", title: "Explain this Flux error" },
    ],
  },
  {
    group: ChatGroup.THIS_WEEK,
    rows: [
      { id: "c5", title: "Bump Jellyfin chart", agent: "gitops-fixer" },
      { id: "c6", title: "Draft VLAN plan for IoT" },
    ],
  },
  {
    group: ChatGroup.EARLIER,
    rows: [
      { id: "c7", title: "ZFS recordsize for media" },
      { id: "c8", title: "Replication to backup NAS", agent: "truenas-agent" },
    ],
  },
];

export const AGENTS = [
  {
    name: "homelab-team",
    kind: AgentKind.TEAM,
    memberNames: [
      "rca-agent",
      "truenas-agent",
      "mikrotik-agent",
      "gitops-fixer",
    ],
  },
  { name: "rca-agent", kind: AgentKind.AGENT, teamNames: ["homelab-team"] },
  { name: "gitops-fixer", kind: AgentKind.AGENT, teamNames: ["homelab-team"] },
  {
    name: "mikrotik-agent",
    kind: AgentKind.AGENT,
    teamNames: ["homelab-team"],
  },
  { name: "truenas-agent", kind: AgentKind.AGENT, teamNames: ["homelab-team"] },
];

/** A short streamed answer, for chats created in a mock session. */
export function replyEvents(question: string, after: number): Ev[] {
  const answer = `You asked: "${question}". This is a mocked reply, streamed in pieces.`;
  const taskId = `t${after}`;
  const messageId = `r${after}`;
  return [
    ev(after + 1, "taskStateChange", { taskId, state: TaskState.WORKING }),
    ev(after + 2, "messageStarted", { message: msg(messageId, "", "") }),
    ...(answer.match(/[\s\S]{1,16}/g) ?? []).map((part, i) =>
      ev(after + 3 + i, "messageDelta", {
        messageId,
        text: part,
        append: true,
      }),
    ),
    ev(after + 90, "messageCompleted", { message: msg(messageId, "", answer) }),
    ev(after + 91, "taskStateChange", { taskId, state: TaskState.COMPLETED }),
  ];
}
