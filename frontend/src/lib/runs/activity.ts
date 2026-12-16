/**
 * The activity timeline on run detail, derived from the run chat's events
 * (the same GetChat snapshot the transcript uses). Pure and unit-testable.
 */
import type { ChatEvent } from "#lib/gen/harness/v1/chat_pb.ts";
import { TaskState } from "#lib/gen/harness/v1/common_pb.ts";

export interface ActivityEntry {
  time: string;
  title: string;
  detail: string;
}

function timeOf(event: ChatEvent): string {
  if (!event.createdAt) return "";
  return new Date(Number(event.createdAt.seconds) * 1000).toLocaleTimeString(
    undefined,
    { hour: "2-digit", minute: "2-digit" },
  );
}

const STATE_TITLES: Partial<Record<TaskState, string>> = {
  [TaskState.SUBMITTED]: "Run queued",
  [TaskState.WORKING]: "Run started",
  [TaskState.INPUT_REQUIRED]: "Waiting for approval",
  [TaskState.COMPLETED]: "Run completed",
  [TaskState.FAILED]: "Run failed",
  [TaskState.CANCELED]: "Run canceled",
};

export function runActivity(events: ChatEvent[]): ActivityEntry[] {
  const out: ActivityEntry[] = [];
  let started = false;
  let lastState = TaskState.UNSPECIFIED;
  for (const event of events) {
    const time = timeOf(event);
    const e = event.event;
    if (e.case === "taskStateChange") {
      if (e.value.state === lastState) continue;
      lastState = e.value.state;
      if (e.value.state === TaskState.WORKING && started) continue;
      if (e.value.state === TaskState.WORKING) started = true;
      const title = STATE_TITLES[e.value.state];
      if (title) out.push({ time, title, detail: "" });
    } else if (e.case === "toolCallFinished") {
      out.push({
        time,
        title: `Tool call · ${e.value.toolName}`,
        detail: e.value.summary || e.value.serverId,
      });
    } else if (e.case === "approvalRequested") {
      out.push({
        time,
        title: "Approval requested",
        detail: e.value.description || e.value.title,
      });
    } else if (e.case === "error") {
      out.push({ time, title: "Error", detail: e.value.message });
    }
  }
  return out;
}
