import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { describe, expect, it } from "vitest";
import { ChatEventSchema, type ChatEvent } from "../gen/harness/v1/chat_pb";
import { TaskState } from "../gen/harness/v1/common_pb";
import { runActivity } from "./activity";

type EventInit = NonNullable<MessageInitShape<typeof ChatEventSchema>["event"]>;

let seq = 0;
function event(e: EventInit, seconds = 1_800_000_000): ChatEvent {
  return create(ChatEventSchema, {
    id: String(++seq),
    createdAt: { seconds: BigInt(seconds), nanos: 0 },
    event: e,
  });
}
const state = (s: TaskState) =>
  event({ case: "taskStateChange", value: { taskId: "t", state: s } });

describe("runActivity", () => {
  it("returns nothing for an empty event list", () => {
    expect(runActivity([])).toEqual([]);
  });

  it("maps state changes, tool calls, approvals and errors to entries", () => {
    const entries = runActivity([
      state(TaskState.WORKING),
      event({
        case: "toolCallFinished",
        value: {
          id: "c1",
          serverId: "prometheus",
          toolName: "get_targets",
          summary: "Target down",
        },
      }),
      event({
        case: "approvalRequested",
        value: {
          id: "a1",
          chatId: "c",
          taskId: "t",
          title: "restart_pod",
          description: "Restart the collector",
        },
      }),
      state(TaskState.INPUT_REQUIRED),
      event({
        case: "error",
        value: { message: "RouterOS API unreachable" },
      }),
      state(TaskState.FAILED),
    ]);
    expect(entries.map((e) => e.title)).toEqual([
      "Run started",
      "Tool call · get_targets",
      "Approval requested",
      "Waiting for approval",
      "Error",
      "Run failed",
    ]);
    expect(entries[1].detail).toBe("Target down");
    expect(entries[2].detail).toBe("Restart the collector");
    expect(entries[4].detail).toBe("RouterOS API unreachable");
    expect(entries.every((e) => e.time)).toBe(true);
  });

  it("dedupes repeated states and later WORKING transitions", () => {
    const entries = runActivity([
      state(TaskState.WORKING),
      state(TaskState.WORKING),
      state(TaskState.COMPLETED),
      state(TaskState.COMPLETED),
    ]);
    expect(entries.map((e) => e.title)).toEqual([
      "Run started",
      "Run completed",
    ]);
  });

  it("falls back to the server id when a tool call has no summary", () => {
    const entries = runActivity([
      event({
        case: "toolCallFinished",
        value: { id: "c1", serverId: "kubernetes", toolName: "list_pods" },
      }),
    ]);
    expect(entries[0].detail).toBe("kubernetes");
  });
});
