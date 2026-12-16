/**
 * Run metrics, ported from mockups/workspace: failure rate over finished runs,
 * median active duration (approval waits excluded server-side), and the
 * waiting-for-approval count across all dates. Pure, so it is unit-testable.
 */
import { TaskState, type Run } from "#lib/gen/harness/v1/common_pb.ts";
import { formatRunDuration, isFinished } from "./client.ts";

export interface RunMetrics {
  /** Runs started within the range, newest first. */
  inRange: Run[];
  finished: Run[];
  failures: Run[];
  /** "25%" or "—" when nothing finished. */
  failureRate: string;
  /** Formatted median active duration, or "—" without timing. */
  median: string;
  /** Waiting for approval right now, regardless of the date range. */
  waiting: number;
}

export function runMetrics(
  runs: Run[],
  days: number,
  nowMs = Date.now(),
): RunMetrics {
  const cutoff = nowMs - days * 86400000;
  const inRange = runs
    .filter(
      (run) => run.startedAt && Number(run.startedAt.seconds) * 1000 > cutoff,
    )
    .sort(
      (a, b) =>
        Number(b.startedAt?.seconds ?? 0n) - Number(a.startedAt?.seconds ?? 0n),
    );
  const finished = inRange.filter(isFinished);
  const failures = finished.filter((run) => run.state === TaskState.FAILED);
  const failureRate = finished.length
    ? `${Math.round((100 * failures.length) / finished.length)}%`
    : "—";
  const durations = finished
    .map((run) => Number(run.activeSeconds))
    .filter((seconds) => seconds > 0)
    .sort((a, b) => a - b);
  const median = durations.length
    ? formatRunDuration(
        Math.round(
          (durations[Math.floor((durations.length - 1) / 2)] +
            durations[Math.floor(durations.length / 2)]) /
            2,
        ),
      )
    : "—";
  const waiting = runs.filter(
    (run) => run.state === TaskState.INPUT_REQUIRED,
  ).length;
  return { inRange, finished, failures, failureRate, median, waiting };
}
