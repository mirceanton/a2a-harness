import { Code, ConnectError } from "@connectrpc/connect";
import { create } from "@bufbuild/protobuf";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { AgentChangeSchema } from "#lib/gen/harness/v1/agent_pb.ts";
import { agentsApi, httpUrl, looksMutating, pollChange } from "./client";

const change = (state: string, message = "") =>
  create(AgentChangeSchema, { id: "c1", state, message });

describe("pollChange", () => {
  beforeEach(() => vi.useFakeTimers());
  afterEach(() => {
    vi.useRealTimers();
    vi.restoreAllMocks();
  });

  it("stops at ready and reports each state once", async () => {
    const states = ["pr_open", "pr_open", "merged", "ready"];
    const spy = vi.spyOn(agentsApi, "change").mockImplementation(
      async () =>
        ({
          change: change(states.shift() ?? "ready"),
        }) as never,
    );
    const seen: string[] = [];
    pollChange("c1", (c) => seen.push(c.state), 10, 100);
    await vi.advanceTimersByTimeAsync(200);
    expect(seen).toEqual(["pr_open", "merged", "ready"]);
    const calls = spy.mock.calls.length;
    await vi.advanceTimersByTimeAsync(1000);
    expect(spy.mock.calls.length).toBe(calls); // stopped
  });

  it("polls a failed change slowly and does not repeat an unchanged state", async () => {
    const spy = vi.spyOn(agentsApi, "change").mockResolvedValue({
      change: change("failed", "ResolvedRefs: x"),
    } as never);
    const seen: string[] = [];
    pollChange("c1", (c) => seen.push(c.state), 10, 1000);
    await vi.advanceTimersByTimeAsync(10_000);
    // One call at 10ms, then one per second: not one per 10 ms.
    expect(spy.mock.calls.length).toBeLessThanOrEqual(11);
    expect(seen).toEqual(["failed"]);
  });

  it("survives transient errors but stops on NotFound and after repeated failures", async () => {
    const err = vi.spyOn(agentsApi, "change");
    err.mockRejectedValueOnce(new Error("offline")).mockResolvedValue({
      change: change("merged"),
    } as never);
    const seen: string[] = [];
    const stop = pollChange("c1", (c) => seen.push(c.state), 10, 100);
    await vi.advanceTimersByTimeAsync(500);
    expect(seen).toEqual(["merged"]);
    stop();

    err.mockReset().mockRejectedValue(new ConnectError("gone", Code.NotFound));
    pollChange("c1", () => {}, 10, 100);
    await vi.advanceTimersByTimeAsync(100);
    const afterNotFound = err.mock.calls.length;
    await vi.advanceTimersByTimeAsync(10_000);
    expect(err.mock.calls.length).toBe(afterNotFound);

    err.mockReset().mockRejectedValue(new Error("offline"));
    pollChange("c1", () => {}, 10, 100);
    await vi.advanceTimersByTimeAsync(600_000);
    expect(err.mock.calls.length).toBeLessThanOrEqual(5);
  });

  it("never overlaps two requests", async () => {
    let inflight = 0;
    let max = 0;
    vi.spyOn(agentsApi, "change").mockImplementation(async () => {
      inflight++;
      max = Math.max(max, inflight);
      await new Promise((r) => setTimeout(r, 50));
      inflight--;
      return { change: change("merged") } as never;
    });
    pollChange("c1", () => {}, 10, 100);
    await vi.advanceTimersByTimeAsync(1000);
    expect(max).toBe(1);
  });
});

describe("helpers", () => {
  it("httpUrl accepts only http(s) URLs", () => {
    expect(httpUrl("https://x.example/a.png")).toBe("https://x.example/a.png");
    expect(httpUrl("http://x.example")).toBe("http://x.example");
    for (const bad of [
      "",
      "javascript:alert(1)",
      "data:text/html,<b>x</b>",
      "//x.example",
      "https://x.example/a b",
      'https://x.example/"onerror=',
    ])
      expect(httpUrl(bad), bad).toBe("");
  });

  it("looksMutating flags write-like tool names", () => {
    for (const t of [
      "create_snapshot",
      "kubernetes_delete_pod",
      "ha_call_service",
      "rollout_restart",
      "utils_set_value",
    ])
      expect(looksMutating(t), t).toBe(true);
    for (const t of [
      "list_shares",
      "get_logs",
      "describe",
      "search_all",
      "utils_calculate",
    ])
      expect(looksMutating(t), t).toBe(false);
  });
});
