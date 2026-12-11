import {
  Code,
  ConnectError,
  createRouterTransport,
  type Transport,
} from "@connectrpc/connect";
import { AgentService } from "../gen/harness/v1/agent_pb";
import { ChatService } from "../gen/harness/v1/chat_pb";
import { MessageAuthor } from "../gen/harness/v1/common_pb";
import { ConfigService } from "../gen/harness/v1/config_pb";
import { InboxService } from "../gen/harness/v1/inbox_pb";
import { ProfileService } from "../gen/harness/v1/profile_pb";
import { AGENTS, FIXTURES, HISTORY } from "./chat-fixtures";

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
    service(ConfigService, {
      getConfig: () => ({ appName: "harness", featureFlags: {} }),
    });
    service(ProfileService, {
      getProfile: () => ({
        displayName: "Mircea Anton",
        username: "mircea",
        email: "mircea@example.com",
        realm: "homelab",
        roles: ["user"],
      }),
    });
    service(InboxService, {
      listApprovals: () => ({ approvals: [], totalPending: 2 }),
    });
    service(AgentService, {
      listAgents: () => ({ agents: AGENTS }),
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
                waitingForApproval: !!r.waiting,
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
      sendMessage: (req) => ({
        message: {
          id: `m-${req.requestId}`,
          author: MessageAuthor.USER,
          parts: req.parts,
        },
      }),
      cancelTurn: () => ({}),
    });
  });
}
