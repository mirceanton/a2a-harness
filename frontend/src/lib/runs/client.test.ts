import { describe, expect, it } from "vitest";
import { TaskState } from "#lib/gen/harness/v1/common_pb.ts";
import { runBadge } from "./client.ts";

describe("runBadge", () => {
  it.each([
    [TaskState.INPUT_REQUIRED, "warning", "Waiting", false],
    [TaskState.WORKING, "info", "Running", true],
    [TaskState.SUBMITTED, "neutral", "Queued", false],
    [TaskState.COMPLETED, "success", "Succeeded", false],
    [TaskState.FAILED, "danger", "Failed", false],
    [TaskState.CANCELED, "neutral", "Canceled", false],
    [TaskState.UNSPECIFIED, "neutral", "Unknown", false],
  ])("maps state %s", (state, tone, label, live) => {
    expect(runBadge(state)).toEqual({ tone, label, live });
  });
});
