import { create } from "@bufbuild/protobuf";
import { describe, expect, it } from "vitest";
import {
  AgentChangeSchema,
  AgentSchema,
} from "#lib/gen/harness/v1/agent_pb.ts";
import { cardBadge, cardState, changeTooltip } from "./client";

describe("agent card status", () => {
  it("distinguishes a ready Agent with an unreachable card from one not ready", () => {
    const agent = create(AgentSchema, { status: "degraded" });
    expect(cardState(agent)).toBe("degraded");
    expect(cardBadge(agent)).toBe("Degraded");
    expect(changeTooltip(agent)).toMatch(/Agent is Ready.*card.*gateway/);

    agent.status = "not_ready";
    expect(cardState(agent)).toBe("waiting");
    agent.status = "ready";
    expect(cardState(agent)).toBe("ready");
  });

  it("keeps an active rollout failure ahead of catalog status", () => {
    const agent = create(AgentSchema, {
      status: "degraded",
      change: create(AgentChangeSchema, {
        state: "failed",
        message: "ResolvedRefs: missing secret",
      }),
    });
    expect(cardState(agent)).toBe("failed");
    expect(changeTooltip(agent)).toContain("missing secret");
  });
});
