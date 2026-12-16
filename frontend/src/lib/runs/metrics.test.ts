import { create } from "@bufbuild/protobuf";
import { describe, expect, it } from "vitest";
import { RunSchema, TaskState, type Run } from "../gen/harness/v1/common_pb";
import { formatRunDuration } from "./client";
import { runMetrics } from "./metrics";

const NOW = 1_800_000_000_000;
const DAY = 86400000;

function run(
  id: string,
  state: TaskState,
  daysAgo: number,
  activeSeconds = 0,
): Run {
  return create(RunSchema, {
    id,
    state,
    startedAt: {
      seconds: BigInt(Math.floor((NOW - daysAgo * DAY) / 1000)),
      nanos: 0,
    },
    activeSeconds: BigInt(activeSeconds),
  });
}

describe("formatRunDuration", () => {
  it("formats seconds and minutes the way the prototype does", () => {
    expect(formatRunDuration(0)).toBe("0s");
    expect(formatRunDuration(54)).toBe("54s");
    expect(formatRunDuration(60)).toBe("1m");
    expect(formatRunDuration(95)).toBe("1m 35s");
    expect(formatRunDuration(120)).toBe("2m");
  });
});

describe("runMetrics", () => {
  it("counts only runs inside the range, newest first", () => {
    const runs = [
      run("old", TaskState.COMPLETED, 40, 30),
      run("mid", TaskState.COMPLETED, 3, 30),
      run("new", TaskState.COMPLETED, 1, 30),
    ];
    const m = runMetrics(runs, 7, NOW);
    expect(m.inRange.map((r) => r.id)).toEqual(["new", "mid"]);
  });

  it("computes failure rate over finished runs only", () => {
    const runs = [
      run("a", TaskState.COMPLETED, 1, 30),
      run("b", TaskState.FAILED, 1, 30),
      run("c", TaskState.FAILED, 2, 30),
      run("d", TaskState.INPUT_REQUIRED, 0),
      run("e", TaskState.WORKING, 0),
    ];
    const m = runMetrics(runs, 7, NOW);
    expect(m.finished).toHaveLength(3);
    expect(m.failures).toHaveLength(2);
    expect(m.failureRate).toBe("67%");
  });

  it("shows a dash when nothing finished in the range", () => {
    const m = runMetrics([run("a", TaskState.WORKING, 0)], 7, NOW);
    expect(m.failureRate).toBe("—");
    expect(m.median).toBe("—");
  });

  it("medians active seconds, averaging the two middle values", () => {
    const even = runMetrics(
      [
        run("a", TaskState.COMPLETED, 1, 30),
        run("b", TaskState.COMPLETED, 1, 50),
        run("c", TaskState.COMPLETED, 2, 70),
        run("d", TaskState.COMPLETED, 2, 110),
      ],
      7,
      NOW,
    );
    // (50 + 70) / 2 = 60 → "1m"
    expect(even.median).toBe("1m");
    const odd = runMetrics(
      [
        run("a", TaskState.COMPLETED, 1, 30),
        run("b", TaskState.COMPLETED, 1, 54),
        run("c", TaskState.COMPLETED, 2, 300),
      ],
      7,
      NOW,
    );
    expect(odd.median).toBe("54s");
  });

  it("ignores zero-timing and unfinished runs, but includes failed runs", () => {
    const m = runMetrics(
      [
        run("a", TaskState.COMPLETED, 1, 40),
        run("b", TaskState.COMPLETED, 1, 0),
        run("c", TaskState.FAILED, 1, 900),
        run("d", TaskState.INPUT_REQUIRED, 0, 900),
      ],
      7,
      NOW,
    );
    // Finished durations: [40, 900] → median 470s.
    expect(m.median).toBe("7m 50s");
  });

  it("counts waiting runs across all dates, not just the range", () => {
    const m = runMetrics(
      [
        run("a", TaskState.INPUT_REQUIRED, 0),
        run("b", TaskState.INPUT_REQUIRED, 60),
        run("c", TaskState.COMPLETED, 1, 30),
      ],
      7,
      NOW,
    );
    expect(m.waiting).toBe(2);
    expect(m.inRange).toHaveLength(2);
  });
});
