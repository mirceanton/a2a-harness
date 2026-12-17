/** Run display helpers and paged fetchers, shared by every run view. */
import { clients } from "#lib/api/clients.ts";
import { automations } from "#lib/automations/client.ts";
import { TaskState, type Run } from "#lib/gen/harness/v1/common_pb.ts";
import type { Tone } from "#lib/ui/StatusBadge.svelte";

export function runStateLabel(state: TaskState): string {
  switch (state) {
    case TaskState.INPUT_REQUIRED:
      return "Waiting";
    case TaskState.WORKING:
      return "Running";
    case TaskState.SUBMITTED:
      return "Queued";
    case TaskState.COMPLETED:
      return "Succeeded";
    case TaskState.FAILED:
      return "Failed";
    case TaskState.CANCELED:
      return "Canceled";
    default:
      return "Unknown";
  }
}

/** Tone and label for a run's StatusBadge; a running run pulses. */
export function runBadge(state: TaskState): {
  tone: Tone;
  label: string;
  live: boolean;
} {
  const label = runStateLabel(state);
  switch (state) {
    case TaskState.INPUT_REQUIRED:
      return { tone: "warning", label, live: false };
    case TaskState.WORKING:
      return { tone: "info", label, live: true };
    case TaskState.COMPLETED:
      return { tone: "success", label, live: false };
    case TaskState.FAILED:
      return { tone: "danger", label, live: false };
    default:
      return { tone: "neutral", label, live: false };
  }
}

export function isFinished(run: Run): boolean {
  return run.state === TaskState.COMPLETED || run.state === TaskState.FAILED;
}

/** "1m 20s" / "45s", the prototype's formatRunDuration. */
export function formatRunDuration(seconds: number): string {
  const minutes = Math.floor(seconds / 60);
  const remainder = Math.round(seconds % 60);
  return minutes
    ? `${minutes}m${remainder ? ` ${remainder}s` : ""}`
    : `${remainder}s`;
}

function timeOf(seconds: bigint): string {
  return new Date(Number(seconds) * 1000).toLocaleTimeString(undefined, {
    hour: "2-digit",
    minute: "2-digit",
  });
}

/** "Today, 09:14" / "Yesterday, 08:00" / "4 days ago, 06:00" / "Nov 12, 06:00". */
export function runDate(run: Run, nowMs = Date.now()): string {
  if (!run.startedAt) return "Never";
  const started = Number(run.startedAt.seconds) * 1000;
  const time = timeOf(run.startedAt.seconds);
  const dayStart = (ms: number) => {
    const d = new Date(ms);
    d.setHours(0, 0, 0, 0);
    return d.getTime();
  };
  const daysAgo = Math.round((dayStart(nowMs) - dayStart(started)) / 86400000);
  if (daysAgo <= 0) return `Today, ${time}`;
  if (daysAgo === 1) return `Yesterday, ${time}`;
  if (daysAgo < 7) return `${daysAgo} days ago, ${time}`;
  return `${new Date(started).toLocaleDateString(undefined, {
    month: "short",
    day: "numeric",
  })}, ${time}`;
}

/** Every run the caller can see, newest first (the server orders them). */
export async function fetchAllRuns(): Promise<Run[]> {
  const all: Run[] = [];
  let pageToken = "";
  do {
    const page = await clients.inbox.listRuns({ pageSize: 100, pageToken });
    all.push(...page.runs);
    pageToken = page.nextPageToken;
  } while (pageToken);
  return all;
}

export async function fetchAutomationRuns(
  automationId: string,
): Promise<Run[]> {
  const all: Run[] = [];
  let pageToken = "";
  do {
    const page = await automations.runs(automationId, pageToken);
    all.push(...page.runs);
    pageToken = page.nextPageToken;
  } while (pageToken);
  return all;
}
