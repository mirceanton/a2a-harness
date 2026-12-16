import {
  Code,
  ConnectError,
  createRouterTransport,
  type Transport,
} from "@connectrpc/connect";
import { AutomationService } from "../gen/harness/v1/automation_pb";
import { mockAutomation } from "./automations";
import { mockGetRun, mockListRuns } from "./runs";
import { AgentService } from "../gen/harness/v1/agent_pb";
import { ArchiveFilter, ChatService } from "../gen/harness/v1/chat_pb";
import {
  ApprovalState,
  MessageAuthor,
  Origin,
  PartSchema,
} from "../gen/harness/v1/common_pb";
import { create } from "@bufbuild/protobuf";
import { ConfigService } from "../gen/harness/v1/config_pb";
import { ConnectedAppService } from "../gen/harness/v1/connected_app_pb";
import { InboxService } from "../gen/harness/v1/inbox_pb";
import { ProfileService } from "../gen/harness/v1/profile_pb";
import { ShareService } from "../gen/harness/v1/share_pb";
import { FIXTURES, HISTORY, replyEvents } from "./chat-fixtures";
import { mockAgents } from "./agents";
import { mockApprovals, mockGet, mockDecide } from "./approvals";
import { mockAttachment } from "./attachments";
import { mockConnectedApps } from "./connected-apps";
import { mockShares } from "./shares";

let created = 0;
const chatUpdates = new EventTarget();

function waitForChat(id: string, signal: AbortSignal): Promise<void> {
  if (signal.aborted) return Promise.resolve();
  return new Promise((resolve) => {
    function done() {
      chatUpdates.removeEventListener(id, done);
      signal.removeEventListener("abort", done);
      resolve();
    }
    chatUpdates.addEventListener(id, done);
    signal.addEventListener("abort", done);
  });
}

function pause(ms: number, signal: AbortSignal): Promise<void> {
  return new Promise((resolve) => {
    const t = setTimeout(done, ms);
    function done() {
      clearTimeout(t);
      signal.removeEventListener("abort", done);
      resolve();
    }
    signal.addEventListener("abort", done);
  });
}

/**
 * In-memory backend for `VITE_MOCK_API=1`. Keep it small: add a handler here
 * when a page needs data, using the same sample data as mockups/. Methods
 * without a handler fail with `unimplemented`.
 */
export function createMockTransport(): Transport {
  return createRouterTransport(({ service }) => {
    service(AutomationService, mockAutomation);
    service(ConnectedAppService, mockConnectedApps);
    service(ShareService, mockShares());
    service(ConfigService, {
      getConfig: () => ({
        appName: "harness",
        featureFlags: { attachments: true },
      }),
    });
    service(ProfileService, {
      getProfile: () => ({
        displayName: "Mircea Anton",
        username: "mircea",
        email: "mircea@example.com",
        realm: "homelab",
        roles: ["user", "admin"],
        initials: "MA",
        isAdmin: true,
      }),
      getSettings: () => ({
        settings: {
          theme: "dark",
          accentColor: "#E0A687",
          density: "comfortable",
          interfaceFont: "system",
          uiScale: "100",
          defaultModelId: "sonnet-5.5",
          dictationLanguage: "en",
          voice: "alloy",
          readAloud: true,
          channels: [
            {
              channel: 1,
              enabled: true,
              destination: "https://ntfy.lab/harness-mircea",
              connected: true,
            },
            {
              channel: 2,
              enabled: true,
              hasPushoverKey: true,
              hasPushoverToken: true,
              connected: true,
            },
            {
              channel: 3,
              enabled: false,
              destination: "mircea@example.com",
              connected: false,
            },
            { channel: 4, enabled: false, destination: "", connected: false },
          ],
          notificationRoutes: [
            { event: 1, channels: [1, 2] },
            { event: 2, channels: [1, 3] },
            { event: 3, channels: [] },
            { event: 4, channels: [1, 3] },
            { event: 5, channels: [3] },
          ],
          quietHours: {
            enabled: true,
            start: "23:00",
            end: "07:00",
            timeZone: "Europe/Bucharest",
          },
        },
      }),
      updateSettings: (req) => ({ settings: req.settings }),
      testNotification: () => ({ sent: true, message: "Delivered" }),
      getNotificationCapabilities: () => ({ availableChannels: [1, 2, 3] }),
      getUsage: () => ({
        totals: {
          inputTokens: 3_200_000n,
          outputTokens: 1_000_000n,
          cost: 38.4,
          requests: 312n,
          chats: 126n,
          agentRuns: 312n,
        },
        activity: Array.from({ length: 365 }, (_, i) => {
          const d = new Date();
          d.setDate(d.getDate() - (364 - i));
          const dateStr = d.toISOString().slice(0, 10);
          const tokens =
            Math.random() < 0.4
              ? 0n
              : BigInt(Math.floor(Math.random() * 50_000));
          return {
            date: dateStr,
            totals: {
              inputTokens: tokens,
              outputTokens: 0n,
              cost: 0,
              requests: 0n,
              chats: 0n,
              agentRuns: 0n,
            },
          };
        }),
        byModel: [
          {
            id: "sonnet-5.5",
            displayName: "Sonnet 5.5",
            totals: {
              inputTokens: 1_800_000n,
              outputTokens: 800_000n,
              cost: 24.1,
              requests: 0n,
              chats: 0n,
              agentRuns: 0n,
            },
          },
          {
            id: "opus-5.5",
            displayName: "Opus 5.5",
            totals: {
              inputTokens: 600_000n,
              outputTokens: 300_000n,
              cost: 14.3,
              requests: 0n,
              chats: 0n,
              agentRuns: 0n,
            },
          },
          {
            id: "qwen3-32b",
            displayName: "Qwen3 32B",
            totals: {
              inputTokens: 500_000n,
              outputTokens: 200_000n,
              cost: 0,
              requests: 0n,
              chats: 0n,
              agentRuns: 0n,
            },
          },
        ],
        byAgent: [
          {
            id: "rca-agent",
            displayName: "rca-agent",
            totals: {
              inputTokens: 0n,
              outputTokens: 0n,
              cost: 0,
              requests: 128n,
              chats: 0n,
              agentRuns: 128n,
            },
          },
          {
            id: "homelab-team",
            displayName: "homelab-team",
            totals: {
              inputTokens: 0n,
              outputTokens: 0n,
              cost: 0,
              requests: 74n,
              chats: 0n,
              agentRuns: 74n,
            },
          },
          {
            id: "truenas-agent",
            displayName: "truenas-agent",
            totals: {
              inputTokens: 0n,
              outputTokens: 0n,
              cost: 0,
              requests: 52n,
              chats: 0n,
              agentRuns: 52n,
            },
          },
          {
            id: "mikrotik-agent",
            displayName: "mikrotik-agent",
            totals: {
              inputTokens: 0n,
              outputTokens: 0n,
              cost: 0,
              requests: 35n,
              chats: 0n,
              agentRuns: 35n,
            },
          },
          {
            id: "gitops-fixer",
            displayName: "gitops-fixer",
            totals: {
              inputTokens: 0n,
              outputTokens: 0n,
              cost: 0,
              requests: 23n,
              chats: 0n,
              agentRuns: 23n,
            },
          },
        ],
        mostUsedAgent: {
          id: "rca-agent",
          displayName: "rca-agent",
          totals: {
            inputTokens: 0n,
            outputTokens: 0n,
            cost: 0,
            requests: 128n,
            chats: 0n,
            agentRuns: 128n,
          },
        },
      }),
      listAccess: (req) => {
        const allEntries = [
          {
            kind: 1,
            id: "sonnet-5.5",
            displayName: "Sonnet 5.5",
            grantingRoles: ["homelab-ops"],
            model: {
              id: "sonnet-5.5",
              displayName: "Sonnet 5.5",
              route: "agentgateway / anthropic",
            },
          },
          {
            kind: 1,
            id: "opus-5.5",
            displayName: "Opus 5.5",
            grantingRoles: ["harness-admin"],
            model: {
              id: "opus-5.5",
              displayName: "Opus 5.5",
              route: "agentgateway / anthropic",
            },
          },
          {
            kind: 1,
            id: "qwen3-32b",
            displayName: "Qwen3 32B",
            grantingRoles: ["homelab-ops"],
            model: {
              id: "qwen3-32b",
              displayName: "Qwen3 32B",
              route: "agentgateway / vllm (local)",
            },
          },
          {
            kind: 2,
            id: "kubernetes",
            displayName: "kubernetes",
            grantingRoles: ["homelab-ops"],
            mcpServer: {
              id: "kubernetes",
              name: "kubernetes",
              tools: [{ name: "get" }, { name: "list" }],
            },
          },
          {
            kind: 2,
            id: "prometheus",
            displayName: "prometheus",
            grantingRoles: ["homelab-ops"],
            mcpServer: {
              id: "prometheus",
              name: "prometheus",
              tools: [{ name: "query" }],
            },
          },
          {
            kind: 2,
            id: "mikrotik",
            displayName: "mikrotik",
            grantingRoles: ["homelab-ops"],
            mcpServer: {
              id: "mikrotik",
              name: "mikrotik",
              tools: [{ name: "get" }],
            },
          },
          {
            kind: 2,
            id: "truenas",
            displayName: "truenas",
            grantingRoles: ["media"],
            mcpServer: {
              id: "truenas",
              name: "truenas",
              tools: [{ name: "list" }],
            },
          },
          {
            kind: 2,
            id: "github",
            displayName: "github",
            grantingRoles: ["harness-admin"],
            mcpServer: {
              id: "github",
              name: "github",
              tools: [{ name: "pr" }],
            },
          },
          {
            kind: 3,
            id: "homelab-team",
            displayName: "homelab-team",
            grantingRoles: ["homelab-ops"],
            agent: {
              name: "homelab-team",
              kind: 1,
              displayName: "homelab-team",
            },
          },
          {
            kind: 3,
            id: "rca-agent",
            displayName: "rca-agent",
            grantingRoles: ["homelab-ops"],
            agent: { name: "rca-agent", kind: 0, displayName: "rca-agent" },
          },
          {
            kind: 3,
            id: "gitops-fixer",
            displayName: "gitops-fixer",
            grantingRoles: ["harness-admin"],
            agent: {
              name: "gitops-fixer",
              kind: 0,
              displayName: "gitops-fixer",
            },
          },
          {
            kind: 3,
            id: "mikrotik-agent",
            displayName: "mikrotik-agent",
            grantingRoles: ["homelab-ops"],
            agent: {
              name: "mikrotik-agent",
              kind: 0,
              displayName: "mikrotik-agent",
            },
          },
          {
            kind: 3,
            id: "truenas-agent",
            displayName: "truenas-agent",
            grantingRoles: ["media"],
            agent: {
              name: "truenas-agent",
              kind: 0,
              displayName: "truenas-agent",
            },
          },
          {
            kind: 3,
            id: "backup-team",
            displayName: "backup-team",
            grantingRoles: ["media"],
            agent: { name: "backup-team", kind: 1, displayName: "backup-team" },
          },
        ];
        const filtered =
          req.kind === 0
            ? allEntries
            : allEntries.filter((e) => e.kind === req.kind);
        return {
          entries: filtered,
          roles: ["harness-admin", "homelab-ops", "media"],
        };
      },
    });
    service(InboxService, {
      listRuns: mockListRuns,
      getRun: mockGetRun,
      listApprovals: (req) => ({
        approvals: mockApprovals.filter(
          (a) =>
            (req.allUsers || a.isOwn) &&
            (!req.chatId || a.chatId === req.chatId) &&
            ((!req.allUsers && req.includeDecided) ||
              a.state === ApprovalState.PENDING),
        ),
        totalPending: mockApprovals.filter(
          (a) =>
            a.state === ApprovalState.PENDING &&
            (req.allUsers || a.isOwn) &&
            (!req.chatId || a.chatId === req.chatId),
        ).length,
      }),
      getApproval: (req) => {
        const approval = mockGet(req.approvalId);
        if (!approval.isOwn)
          throw new ConnectError("approval not found", Code.NotFound);
        return { approval };
      },
      approve: (req) => mockDecide(req.approvalId, ApprovalState.APPROVED),
      reject: (req) => mockDecide(req.approvalId, ApprovalState.REJECTED),
      answerApproval: (req) =>
        mockDecide(req.approvalId, ApprovalState.APPROVED),
      cancelApproval: (req) =>
        mockDecide(req.approvalId, ApprovalState.CANCELED),
    });
    service(ChatService, {
      listChats: (req) => {
        const wantModel = req.filter.case === "modelChats";
        const wantAgent =
          req.filter.case === "agentName" ? req.filter.value : "";
        const wantArchived =
          req.archiveFilter === ArchiveFilter.ALL
            ? undefined
            : req.archiveFilter === ArchiveFilter.ARCHIVED;
        return {
          groups: HISTORY.map(({ group, rows }) => ({
            group,
            chats: rows
              .filter((r) =>
                wantModel ? !r.agent : wantAgent ? r.agent === wantAgent : true,
              )
              .filter(
                (r) =>
                  wantArchived === undefined || !!r.archived === wantArchived,
              )
              .map((r) => ({
                id: r.id,
                title: r.title,
                waitingForApproval: mockApprovals.some(
                  (a) => a.chatId === r.id && a.state === ApprovalState.PENDING,
                ),
                targetLocked: true,
                archived: !!r.archived,
                updatedAt: {
                  seconds: BigInt(r.updatedAt ?? Math.floor(Date.now() / 1000)),
                  nanos: 0,
                },
                origin: r.automationId ? Origin.AUTOMATION_RUN : Origin.CHAT,
                automationId: r.automationId ?? "",
                target: r.agent
                  ? {
                      target: {
                        case: "agent" as const,
                        value: { name: r.agent },
                      },
                    }
                  : {
                      target: {
                        case: "model" as const,
                        value: { modelId: "Sonnet 5.5" },
                      },
                    },
              })),
          })).filter((g) => g.chats.length > 0),
        };
      },
      getChat: (req) => {
        const f = FIXTURES[req.chatId];
        if (!f) throw new ConnectError("chat not found", Code.NotFound);
        const live = !!f.liveDelayMs;
        const events = live ? [] : f.events;
        return {
          chat: f.chat,
          messages: f.messages,
          events,
          lastEventId: events.length ? events[events.length - 1].id : "",
        };
      },
      streamChat: async function* (req, ctx) {
        yield {}; // the keepalive the server sends when a stream opens
        const f = FIXTURES[req.chatId];
        if (!f) throw new ConnectError("chat not found", Code.NotFound);
        let after = Number(req.afterEventId || "0");
        while (!ctx.signal.aborted) {
          const next =
            f.liveDelayMs && f.events.find((event) => Number(event.id) > after);
          if (!next) {
            await waitForChat(req.chatId, ctx.signal);
            continue;
          }
          await pause(f.liveDelayMs!, ctx.signal);
          if (ctx.signal.aborted) return;
          after = Number(next.id);
          yield { event: next };
        }
      },
      createChat: (req) => {
        const id = `n${++created}`;
        FIXTURES[id] = {
          chat: { id, title: "", targetLocked: false, target: req.target },
          messages: [],
          events: [],
        };
        return { chat: FIXTURES[id].chat };
      },
      updateChat: (req) => {
        const f = FIXTURES[req.chatId];
        if (!f) throw new ConnectError("chat not found", Code.NotFound);
        if (req.title === undefined && req.archived === undefined)
          throw new ConnectError("nothing to update", Code.InvalidArgument);
        if (req.title !== undefined) {
          const title = req.title.trim();
          if (!title || [...title].length > 120)
            throw new ConnectError(
              "title must be 1–120 characters",
              Code.InvalidArgument,
            );
          f.chat = { ...f.chat, title };
          for (const { rows } of HISTORY)
            for (const r of rows) if (r.id === req.chatId) r.title = title;
        }
        if (req.archived !== undefined) {
          f.chat = { ...f.chat, archived: req.archived };
          for (const { rows } of HISTORY)
            for (const r of rows)
              if (r.id === req.chatId) r.archived = req.archived;
        }
        return { chat: f.chat };
      },
      deleteChat: (req) => {
        if (!FIXTURES[req.chatId])
          throw new ConnectError("chat not found", Code.NotFound);
        delete FIXTURES[req.chatId];
        for (const g of HISTORY)
          g.rows = g.rows.filter((r) => r.id !== req.chatId);
        return {};
      },
      sendMessage: (req) => {
        const archived = FIXTURES[req.chatId]?.chat.archived;
        if (archived)
          throw new ConnectError(
            "restore this chat from All chats to continue it",
            Code.FailedPrecondition,
          );
        const parts = req.parts.map((part) => {
          if (part.content.case !== "file") return part;
          const file = mockAttachment(req.chatId, part.content.value.id);
          if (!file)
            throw new ConnectError(
              "attachment not found",
              Code.InvalidArgument,
            );
          return create(PartSchema, { content: { case: "file", value: file } });
        });
        const message = {
          id: `m-${req.requestId}`,
          author: MessageAuthor.USER,
          parts,
        };
        const f = FIXTURES[req.chatId];
        if (f && req.chatId.startsWith("n")) {
          // A chat made in this session: remember the message and stream a short reply.
          const text = req.parts
            .map((p) => (p.content.case === "text" ? p.content.value : ""))
            .join("");
          const firstFile = parts.find(
            (p) => p.content.case === "file",
          )?.content;
          const title = (
            text.replace(/^@\S+\s*/, "") ||
            (firstFile?.case === "file" ? firstFile.value.name : "Chat")
          ).slice(0, 60);
          f.chat = { ...f.chat, title, targetLocked: true };
          f.messages.push(message);
          f.liveDelayMs = 250;
          f.events.push(
            ...replyEvents(title, Number(f.events.at(-1)?.id ?? 0)),
          );
          chatUpdates.dispatchEvent(new Event(req.chatId));
          HISTORY[0].rows.unshift({ id: req.chatId, title });
        }
        return { message };
      },
      cancelTurn: () => ({}),
    });
    service(AgentService, mockAgents);
  });
}
