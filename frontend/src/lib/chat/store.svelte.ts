import type { JsonObject, JsonValue } from "@bufbuild/protobuf";
import {
  ApprovalState,
  TaskState,
  type Approval,
  type Message,
  type Part,
} from "../gen/harness/v1/common_pb";
import {
  ChatErrorCode,
  type ChatEvent,
  type GetChatResponse,
  type ToolCall,
} from "../gen/harness/v1/chat_pb";
import { MessageAuthor } from "../gen/harness/v1/common_pb";

export type Json = JsonValue | JsonObject | undefined;

/** One row of the conversation, in display order. */
export type Item =
  | {
      kind: "user";
      id: string;
      text: string;
      /** Attachment chips shown above the text. */
      files?: {
        id: string;
        name: string;
        sizeBytes: number;
        expired: boolean;
        downloadUrl: string;
      }[];
      /** Shown immediately, not yet confirmed by the server. */
      pending?: boolean;
      failed?: boolean;
    }
  | {
      kind: "agent";
      id: string;
      agentName: string;
      text: string;
      done: boolean;
    }
  | { kind: "findings"; id: string; findings: Finding[] }
  | ToolItem
  | { kind: "approval"; id: string; approval: Approval }
  | {
      kind: "notice";
      id: string;
      code: ChatErrorCode;
      message: string;
      appId: string;
      serverId: string;
      connectUrl: string;
    };

export interface Finding {
  agentName: string;
  text: string;
}

export interface ToolItem {
  kind: "tool";
  id: string;
  agentName: string;
  serverId: string;
  toolName: string;
  args: Json;
  result: Json;
  summary: string;
  durationMs: number;
  error: string;
  done: boolean;
}

/** Pending, running and paused states of the task behind the latest turn. */
const RUNNING = new Set([TaskState.SUBMITTED, TaskState.WORKING]);

export function partsText(parts: Part[]): string {
  return parts
    .map((p) => (p.content.case === "text" ? p.content.value : ""))
    .join("");
}

function ms(ts: { seconds: bigint; nanos: number } | undefined): number {
  return ts ? Number(ts.seconds) * 1000 + Math.floor(ts.nanos / 1e6) : 0;
}

function eventId(ev: ChatEvent): number {
  return Number(ev.id);
}

/**
 * The conversation as the chat view shows it, built from a GetChat snapshot and
 * kept current by applying StreamChat events in order. Events are the source of
 * truth for agent output; the only things taken from `messages` are the user's
 * own turns (events never carry them) and agent messages that no event describes.
 */
export class ChatStore {
  items = $state<Item[]>([]);
  taskState = $state<TaskState>(TaskState.UNSPECIFIED);
  /** Id of the last applied event; 0 before any. */
  lastEventId = $state(0);

  readonly running = $derived(RUNNING.has(this.taskState));
  readonly pendingApproval = $derived(
    this.items.some(
      (i) =>
        i.kind === "approval" && i.approval.state === ApprovalState.PENDING,
    ),
  );

  /** Cursor for StreamChat: exclusive, empty before any event. */
  get cursor(): string {
    return this.lastEventId > 0 ? String(this.lastEventId) : "";
  }

  /** Replaces everything with a snapshot. */
  load(snapshot: GetChatResponse): void {
    this.items = [];
    this.taskState = TaskState.UNSPECIFIED;
    this.lastEventId = 0;
    const users = snapshot.messages.filter(
      (m) => m.author === MessageAuthor.USER,
    );
    const agentMessages = snapshot.messages.filter(
      (m) => m.author !== MessageAuthor.USER,
    );
    const known: Record<string, true> = {};
    // Persisted messages have database UUIDs, while events carry A2A artifact IDs.
    // Count completed event messages by task, agent and content to pair each
    // persisted copy once without hiding repeated identical replies.
    const completed: Record<string, number> = {};
    const completedIds: Record<string, boolean> = {};
    let next = 0;
    const flushUsersBefore = (limit: number) => {
      while (next < users.length && ms(users[next].createdAt) <= limit) {
        this.items.push(userItem(users[next++]));
      }
    };
    for (const ev of snapshot.events) {
      flushUsersBefore(ms(ev.createdAt));
      this.apply(ev);
      this.collectMessageIds(ev, known);
      const message =
        ev.event.case === "messageCompleted"
          ? ev.event.value.message
          : undefined;
      if (message?.taskId && message.id && !completedIds[message.id]) {
        completedIds[message.id] = true;
        const key = messageKey(message);
        completed[key] = (completed[key] ?? 0) + 1;
      }
    }
    flushUsersBefore(Infinity);
    for (const m of agentMessages) {
      const key = messageKey(m);
      const copies = m.taskId ? (completed[key] ?? 0) : 0;
      if (copies) completed[key] = copies - 1;
      if (known[m.id] || copies) continue;
      this.items.push({
        kind: "agent",
        id: m.id,
        agentName: m.agentName,
        text: partsText(m.parts),
        done: true,
      });
    }
  }

  private collectMessageIds(ev: ChatEvent, into: Record<string, true>) {
    const e = ev.event;
    if (e.case === "messageStarted" || e.case === "messageCompleted") {
      const id = e.value.message?.id;
      if (id) into[id] = true;
    }
  }

  /** Applies one event; returns false when it was already applied. */
  apply(ev: ChatEvent): boolean {
    const id = eventId(ev);
    if (id && id <= this.lastEventId) return false;
    if (id) this.lastEventId = id;
    const e = ev.event;
    switch (e.case) {
      case "messageStarted":
        this.agentItem(e.value.message?.id ?? "", e.value.message?.agentName);
        break;
      case "messageDelta": {
        const d = e.value;
        const item = this.agentItem(d.messageId);
        item.text = d.append ? item.text + d.text : d.text;
        break;
      }
      case "messageCompleted": {
        const m = e.value.message;
        if (!m) break;
        const item = this.agentItem(m.id, m.agentName);
        item.text = partsText(m.parts);
        item.done = true;
        break;
      }
      case "subAgentFinding":
        this.finding({
          agentName: e.value.agentName,
          text: partsText(e.value.parts),
        });
        break;
      case "toolCallStarted":
        this.tool(e.value);
        break;
      case "toolCallFinished": {
        const item = this.tool(e.value);
        item.result = e.value.result;
        item.summary = e.value.summary;
        item.durationMs = Number(e.value.durationMs);
        item.error = e.value.error;
        item.done = true;
        break;
      }
      case "approvalRequested":
        this.approval(e.value);
        break;
      case "approvalDecided":
        this.decide(e.value);
        break;
      case "taskStateChange":
        this.taskState = e.value.state;
        break;
      case "error":
        this.items.push({
          kind: "notice",
          id: `notice-${id || this.items.length}`,
          code: e.value.code,
          message: e.value.message,
          appId: e.value.appId,
          serverId: e.value.serverId,
          connectUrl: e.value.connectUrl,
        });
        break;
    }
    return true;
  }

  private agentItem(
    id: string,
    agentName = "",
  ): Extract<Item, { kind: "agent" }> {
    const found = this.items.find((i) => i.kind === "agent" && i.id === id);
    if (found && found.kind === "agent") {
      if (agentName && !found.agentName) found.agentName = agentName;
      return found;
    }
    this.items.push({ kind: "agent", id, agentName, text: "", done: false });
    return this.items[this.items.length - 1] as Extract<
      Item,
      { kind: "agent" }
    >;
  }

  private finding(f: Finding): void {
    // A member's message is also streamed as an ordinary message; the finding replaces it.
    const dup = this.items.findIndex(
      (i) =>
        i.kind === "agent" &&
        i.done &&
        i.agentName === f.agentName &&
        i.text === f.text,
    );
    if (dup >= 0) this.items.splice(dup, 1);
    const last = this.items[this.items.length - 1];
    if (last?.kind === "findings") last.findings.push(f);
    else
      this.items.push({
        kind: "findings",
        id: `findings-${this.items.length}`,
        findings: [f],
      });
  }

  private tool(c: ToolCall): ToolItem {
    const found = this.items.find((i) => i.kind === "tool" && i.id === c.id);
    if (found && found.kind === "tool") return found;
    this.items.push({
      kind: "tool",
      id: c.id,
      agentName: c.agentName,
      serverId: c.serverId,
      toolName: c.toolName,
      args: c.arguments,
      result: undefined,
      summary: "",
      durationMs: 0,
      error: "",
      done: false,
    });
    return this.items[this.items.length - 1] as ToolItem;
  }

  private approval(a: Approval): void {
    const key = `approval-${a.taskId}-${a.requestId || a.tools.map((t) => t.id).join(",")}`;
    const found = this.items.find((i) => i.kind === "approval" && i.id === key);
    if (found && found.kind === "approval") found.approval = a;
    else this.items.push({ kind: "approval", id: key, approval: a });
  }

  private decide(a: Approval): void {
    for (const i of this.items) {
      if (
        i.kind === "approval" &&
        ((!!a.id && i.approval.id === a.id) ||
          (!!a.taskId && i.approval.taskId === a.taskId)) &&
        i.approval.state === ApprovalState.PENDING
      ) {
        i.approval = {
          ...i.approval,
          id: a.id || i.approval.id,
          state: a.state,
        };
      }
    }
  }

  /** Shows the user's message at once; confirm or fail it when the server answers. */
  addPendingUser(requestId: string, text: string): void {
    this.items.push({
      kind: "user",
      id: `pending-${requestId}`,
      text,
      pending: true,
    });
  }

  confirmUser(requestId: string, message: Message | undefined): void {
    const item = this.items.find(
      (i) => i.kind === "user" && i.id === `pending-${requestId}`,
    );
    if (!item || item.kind !== "user") return;
    if (
      message &&
      this.items.some((i) => i.kind === "user" && i.id === message.id)
    ) {
      this.items.splice(this.items.indexOf(item), 1); // already arrived another way
      return;
    }
    item.pending = false;
    if (message) {
      item.id = message.id;
      item.files = messageFiles(message);
    }
  }

  failUser(requestId: string): void {
    const item = this.items.find(
      (i) => i.kind === "user" && i.id === `pending-${requestId}`,
    );
    if (item && item.kind === "user") {
      item.pending = false;
      item.failed = true;
    }
  }

  /** Adds a notice that did not come from the stream, such as a refused send. */
  notify(code: ChatErrorCode, message: string): void {
    this.items.push({
      kind: "notice",
      id: `local-${this.items.length}`,
      code,
      message,
      appId: "",
      serverId: "",
      connectUrl: "",
    });
  }

  /** Marks the turn as started before the server's first event arrives. */
  markSubmitted(): void {
    if (!this.running) this.taskState = TaskState.SUBMITTED;
  }
}

function messageKey(m: Message): string {
  return JSON.stringify([m.taskId, m.agentName, partsText(m.parts)]);
}

function userItem(m: Message): Item {
  return {
    kind: "user",
    id: m.id,
    text: partsText(m.parts),
    files: messageFiles(m),
  };
}

function messageFiles(m: Message) {
  return (m.parts ?? []).flatMap((p) =>
    p.content.case === "file"
      ? [
          {
            id: p.content.value.id,
            name: p.content.value.name,
            sizeBytes: Number(p.content.value.sizeBytes),
            expired: p.content.value.expired,
            downloadUrl: p.content.value.downloadUrl,
          },
        ]
      : [],
  );
}
