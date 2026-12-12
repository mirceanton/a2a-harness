import {
  Code,
  ConnectError,
  createRouterTransport,
  type Transport,
} from "@connectrpc/connect";
import { AutomationService } from "../gen/harness/v1/automation_pb";
import { mockAutomation } from "./automations";
import { AgentService } from "../gen/harness/v1/agent_pb";
import { ChatService } from "../gen/harness/v1/chat_pb";
import {
  ApprovalState,
  MessageAuthor,
  PartSchema,
} from "../gen/harness/v1/common_pb";
import { create } from "@bufbuild/protobuf";
import { ConfigService } from "../gen/harness/v1/config_pb";
import { ConnectedAppService } from "../gen/harness/v1/connected_app_pb";
import { InboxService } from "../gen/harness/v1/inbox_pb";
import { ProfileService } from "../gen/harness/v1/profile_pb";
import { FIXTURES, HISTORY, replyEvents } from "./chat-fixtures";
import { mockAgents } from "./agents";
import { mockApprovals, mockGet, mockDecide } from "./approvals";
import { mockAttachment } from "./attachments";
import { mockConnectedApps } from "./connected-apps";

let created = 0;

function idle(signal: AbortSignal): Promise<void> {
  return new Promise((resolve) =>
    signal.addEventListener("abort", () => resolve(), { once: true }),
  );
}

function pause(ms: number, signal: AbortSignal): Promise<void> {
  return new Promise((resolve) => {
    const t = setTimeout(resolve, ms);
    signal.addEventListener("abort", () => (clearTimeout(t), resolve()), {
      once: true,
    });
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
        isAdmin: true,
      }),
    });
    service(InboxService, {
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
        return {
          groups: HISTORY.map(({ group, rows }) => ({
            group,
            chats: rows
              .filter((r) =>
                wantModel ? !r.agent : wantAgent ? r.agent === wantAgent : true,
              )
              .map((r) => ({
                id: r.id,
                title: r.title,
                waitingForApproval: mockApprovals.some(
                  (a) => a.chatId === r.id && a.state === ApprovalState.PENDING,
                ),
                targetLocked: true,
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
        const after = Number(req.afterEventId || "0");
        if (f.liveDelayMs) {
          for (const e of f.events.filter((e) => Number(e.id) > after)) {
            await pause(f.liveDelayMs, ctx.signal);
            if (ctx.signal.aborted) return;
            yield { event: e };
          }
        }
        await idle(ctx.signal);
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
      sendMessage: (req) => {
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
          f.events = replyEvents(title);
          HISTORY[0].rows.unshift({ id: req.chatId, title });
        }
        return { message };
      },
      cancelTurn: () => ({}),
    });
    service(AgentService, mockAgents);
  });
}
