import { describe, expect, it } from "vitest";
import {
  ApprovalState,
  MessageAuthor,
  TaskState,
} from "../gen/harness/v1/common_pb";
import { ChatStore } from "./store.svelte";
import { event, snapshot } from "./testing";

const text = (t: string) => [{ content: { case: "text" as const, value: t } }];
const ts = (s: number) => ({ seconds: BigInt(s), nanos: 0 });

function withTime(e: ReturnType<typeof event>, seconds: number) {
  e.createdAt = ts(seconds) as never;
  return e;
}

describe("ChatStore", () => {
  it("interleaves the user's messages with events by time", () => {
    const store = new ChatStore();
    store.load(
      snapshot({
        messages: [
          {
            id: "u1",
            author: MessageAuthor.USER,
            createdAt: ts(10),
            parts: text("first"),
          },
          {
            id: "u2",
            author: MessageAuthor.USER,
            createdAt: ts(30),
            parts: text("second"),
          },
        ],
        events: [
          withTime(
            event(1, {
              case: "messageStarted",
              value: { message: { id: "a1" } },
            }),
            11,
          ),
          withTime(
            event(2, {
              case: "messageCompleted",
              value: { message: { id: "a1", parts: text("answer one") } },
            }),
            12,
          ),
          withTime(
            event(3, {
              case: "messageStarted",
              value: { message: { id: "a2" } },
            }),
            31,
          ),
        ],
        lastEventId: "3",
      }),
    );
    expect(
      store.items.map((i) =>
        i.kind === "user" ? `user:${i.text}` : `${i.kind}:${i.id}`,
      ),
    ).toEqual(["user:first", "agent:a1", "user:second", "agent:a2"]);
    expect(store.cursor).toBe("3");
  });

  it("keeps agent messages that no event describes, once", () => {
    const store = new ChatStore();
    store.load(
      snapshot({
        messages: [
          {
            id: "a1",
            author: MessageAuthor.AGENT,
            createdAt: ts(1),
            parts: text("from events"),
          },
          {
            id: "a9",
            author: MessageAuthor.AGENT,
            createdAt: ts(2),
            agentName: "x",
            parts: text("only in messages"),
          },
        ],
        events: [
          event(1, {
            case: "messageCompleted",
            value: { message: { id: "a1", parts: text("from events") } },
          }),
        ],
      }),
    );
    expect(
      store.items.filter((i) => i.kind === "agent").map((i) => i.id),
    ).toEqual(["a1", "a9"]);
  });

  it("applies each event once, whatever the order of arrival", () => {
    const store = new ChatStore();
    const d1 = event(5, {
      case: "messageDelta",
      value: { messageId: "a", text: "x", append: true },
    });
    expect(store.apply(d1)).toBe(true);
    expect(store.apply(d1)).toBe(false);
    expect(
      store.apply(
        event(4, {
          case: "messageDelta",
          value: { messageId: "a", text: "late", append: true },
        }),
      ),
    ).toBe(false);
    const a = store.items[0];
    expect(a.kind === "agent" && a.text).toBe("x");
    expect(store.lastEventId).toBe(5);
  });

  it("follows the task state and the pending approval", () => {
    const store = new ChatStore();
    store.apply(
      event(1, {
        case: "taskStateChange",
        value: { taskId: "t", state: TaskState.WORKING },
      }),
    );
    expect(store.running).toBe(true);
    store.apply(
      event(2, {
        case: "approvalRequested",
        value: { taskId: "t", agentName: "g", state: ApprovalState.PENDING },
      }),
    );
    store.apply(
      event(3, {
        case: "taskStateChange",
        value: { taskId: "t", state: TaskState.INPUT_REQUIRED },
      }),
    );
    expect(store.running).toBe(false);
    expect(store.pendingApproval).toBe(true);
    store.apply(
      event(4, {
        case: "approvalDecided",
        value: { taskId: "t", agentName: "g", state: ApprovalState.APPROVED },
      }),
    );
    expect(store.pendingApproval).toBe(false);
  });

  it("reconciles the optimistic user message with the server's", () => {
    const store = new ChatStore();
    store.addPendingUser("r1", "hello");
    expect(store.items[0]).toMatchObject({
      kind: "user",
      pending: true,
      text: "hello",
    });
    store.confirmUser("r1", { id: "srv" } as never);
    expect(store.items[0]).toMatchObject({ id: "srv", pending: false });
    store.addPendingUser("r2", "nope");
    store.failUser("r2");
    expect(store.items[1]).toMatchObject({ failed: true });
  });
});

it("reconciles database message IDs with artifact events across reload and replay", () => {
  const store = new ChatStore();
  const message = {
    id: "artifact-1",
    taskId: "task-1",
    agentName: "agent",
    parts: text("Done."),
  };
  const start = event(1, { case: "messageStarted", value: { message } });
  const delta = event(2, {
    case: "messageDelta",
    value: { messageId: "artifact-1", text: "Done.", append: false },
  });
  const done = event(3, { case: "messageCompleted", value: { message } });
  store.load(
    snapshot({
      messages: [
        { ...message, id: "database-uuid", author: MessageAuthor.AGENT },
      ],
      events: [start, delta, done],
    }),
  );
  store.apply(done); // overlap on reconnect
  store.apply(event(4, { case: "messageCompleted", value: { message } })); // repeated final status
  expect(
    store.items
      .filter((i) => i.kind === "agent")
      .map((i) => i.kind === "agent" && i.text),
  ).toEqual(["Done."]);
});

it("does not suppress a separate identical message without a matching event", () => {
  const store = new ChatStore();
  const message = { taskId: "task-1", agentName: "agent", parts: text("Yes") };
  store.load(
    snapshot({
      messages: [
        { ...message, id: "db-1", author: MessageAuthor.AGENT },
        { ...message, id: "db-2", author: MessageAuthor.AGENT },
      ],
      events: [
        event(1, {
          case: "messageCompleted",
          value: { message: { ...message, id: "artifact-1" } },
        }),
      ],
    }),
  );
  expect(store.items.filter((i) => i.kind === "agent")).toHaveLength(2);
});

it("keeps both copies of a repeated identical reply within one task", () => {
  const store = new ChatStore();
  const reply = { taskId: "task-1", agentName: "agent", parts: text("Same.") };
  store.load(
    snapshot({
      messages: [
        { ...reply, id: "db-1", author: MessageAuthor.AGENT },
        { ...reply, id: "db-2", author: MessageAuthor.AGENT },
      ],
      events: [
        event(1, {
          case: "messageCompleted",
          value: { message: { ...reply, id: "artifact-1" } },
        }),
        event(2, {
          case: "messageCompleted",
          value: { message: { ...reply, id: "artifact-2" } },
        }),
      ],
    }),
  );
  // Counting (not a set) pairs each persisted copy with one distinct artifact:
  // two identical replies in two turns both survive, neither hidden nor doubled.
  expect(
    store.items
      .filter((i) => i.kind === "agent")
      .map((i) => i.kind === "agent" && i.text),
  ).toEqual(["Same.", "Same."]);
});

it("does not let one task's event hide an identical reply persisted in another task", () => {
  const store = new ChatStore();
  const reply = { agentName: "agent", parts: text("Hi.") };
  store.load(
    snapshot({
      messages: [
        { ...reply, taskId: "task-1", id: "db-1", author: MessageAuthor.AGENT },
        { ...reply, taskId: "task-2", id: "db-2", author: MessageAuthor.AGENT },
      ],
      events: [
        event(1, {
          case: "messageCompleted",
          value: { message: { ...reply, taskId: "task-1", id: "artifact-1" } },
        }),
      ],
    }),
  );
  // task-2's reply has no event of its own; the task id in the key keeps task-1's
  // event from consuming it, so it is still shown.
  expect(store.items.filter((i) => i.kind === "agent")).toHaveLength(2);
});
