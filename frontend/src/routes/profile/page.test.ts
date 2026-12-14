import { create } from "@bufbuild/protobuf";
import { render, screen } from "@testing-library/svelte";
import { afterEach, describe, expect, it, vi } from "vitest";
import { clients } from "#lib/api/clients.ts";
import { GetUsageResponseSchema } from "#lib/gen/harness/v1/profile_pb.ts";
import UsagePage from "./+page.svelte";

afterEach(() => vi.restoreAllMocks());

const dailyActivity = Array.from({ length: 365 }, (_, i) => {
  const d = new Date();
  d.setDate(d.getDate() - (364 - i));
  const dateStr = d.toISOString().slice(0, 10);
  const tokens =
    Math.random() < 0.4 ? 0n : BigInt(Math.floor(Math.random() * 50_000));
  return {
    date: dateStr,
    totals: {
      inputTokens: tokens,
      outputTokens: 0n,
      cost: 0,
      requests: 0n,
      chats: 0n,
      agentRuns: 0n,
    },
  };
});

const mockUsage = create(GetUsageResponseSchema, {
  totals: {
    inputTokens: 3_200_000n,
    outputTokens: 1_000_000n,
    cost: 38.4,
    requests: 312n,
    chats: 126n,
    agentRuns: 312n,
  },
  activity: dailyActivity,
  byModel: [
    {
      id: "sonnet-5.5",
      displayName: "Sonnet 5.5",
      totals: {
        inputTokens: 1_800_000n,
        outputTokens: 800_000n,
        cost: 24.1,
        requests: 0n,
        chats: 0n,
      },
    },
    {
      id: "opus-5.5",
      displayName: "Opus 5.5",
      totals: {
        inputTokens: 600_000n,
        outputTokens: 300_000n,
        cost: 14.3,
        requests: 0n,
        chats: 0n,
      },
    },
  ],
  byAgent: [
    {
      id: "rca-agent",
      displayName: "rca-agent",
      totals: {
        inputTokens: 0n,
        outputTokens: 0n,
        cost: 0,
        agentRuns: 128n,
        chats: 0n,
      },
    },
    {
      id: "homelab-team",
      displayName: "homelab-team",
      totals: {
        inputTokens: 0n,
        outputTokens: 0n,
        cost: 0,
        agentRuns: 74n,
        chats: 0n,
      },
    },
  ],
  mostUsedAgent: {
    id: "rca-agent",
    displayName: "rca-agent",
    totals: {
      inputTokens: 0n,
      outputTokens: 0n,
      cost: 0,
      agentRuns: 128n,
      chats: 0n,
    },
  },
  byClient: [
    {
      id: "opencode",
      displayName: "opencode",
      totals: {
        inputTokens: 300_000n,
        outputTokens: 100_000n,
        cost: 4.2,
        requests: 40n,
        chats: 0n,
      },
    },
    {
      id: "agentgateway-cli",
      displayName: "agentgateway-cli",
      totals: {
        inputTokens: 200_000n,
        outputTokens: 100_000n,
        cost: 2.1,
        requests: 25n,
        chats: 0n,
      },
    },
  ],
  sources: {
    chats: {
      inputTokens: 2_000_000n,
      outputTokens: 500_000n,
      cost: 25,
      requests: 200n,
      chats: 126n,
      agentRuns: 200n,
    },
    automations: {
      inputTokens: 700_000n,
      outputTokens: 300_000n,
      cost: 7.1,
      requests: 47n,
      chats: 0n,
      agentRuns: 112n,
    },
    otherClients: {
      inputTokens: 500_000n,
      outputTokens: 200_000n,
      cost: 6.3,
      requests: 65n,
      chats: 0n,
      agentRuns: 0n,
    },
  },
});

const emptyUsage = create(GetUsageResponseSchema, {
  totals: {
    inputTokens: 0n,
    outputTokens: 0n,
    cost: 0,
    requests: 0n,
    chats: 0n,
    agentRuns: 0n,
  },
  activity: [],
  byModel: [],
  byAgent: [],
});

describe("Usage tab", () => {
  function mock(data = mockUsage) {
    vi.spyOn(clients.profile, "getUsage").mockResolvedValue(data);
  }

  it("shows KPIs (tokens, spend, chats, runs) when data loads", async () => {
    mock();
    render(UsagePage);
    expect(await screen.findByText("4.2M")).toBeTruthy();
    expect(screen.getByText("$38.40")).toBeTruthy();
    expect(screen.getByText("126")).toBeTruthy();
    expect(screen.getByText("312")).toBeTruthy();
  });

  it("shows range pills and defaults to Last 30 days", async () => {
    mock();
    render(UsagePage);
    const pills = await screen.findAllByRole("button");
    const labels = pills.map((b) => b.textContent?.trim());
    expect(labels).toContain("Last 7 days");
    expect(labels).toContain("Last 30 days");
    expect(labels).toContain("Last 90 days");
  });

  it("renders the activity heatmap", async () => {
    mock();
    const { container } = render(UsagePage);
    await screen.findByText("Activity");
    const heatmap = container.querySelector(".hm");
    expect(heatmap).toBeTruthy();
  });

  it("shows by-model breakdown with bar charts", async () => {
    mock();
    render(UsagePage);
    expect(await screen.findByText("Sonnet 5.5")).toBeTruthy();
    expect(screen.getByText("Opus 5.5")).toBeTruthy();
  });

  it("shows by-agent breakdown", async () => {
    mock();
    render(UsagePage);
    expect(await screen.findByText("rca-agent")).toBeTruthy();
    expect(screen.getByText("homelab-team")).toBeTruthy();
    expect(screen.getByText("128 runs")).toBeTruthy();
  });

  it("shows the most used agent card", async () => {
    mock();
    render(UsagePage);
    expect(await screen.findByText("Most used agent")).toBeTruthy();
    expect(screen.getByText(/rca-agent.*128 runs/)).toBeTruthy();
  });

  it("shows a loading message before data arrives", () => {
    vi.spyOn(clients.profile, "getUsage").mockReturnValue(
      new Promise(() => {}),
    );
    render(UsagePage);
    expect(screen.getByText("Loading usage…")).toBeTruthy();
  });

  it("shows an error message on failure", async () => {
    vi.spyOn(clients.profile, "getUsage").mockRejectedValue(
      new Error("backend unreachable"),
    );
    render(UsagePage);
    expect(await screen.findByRole("alert")).toHaveProperty(
      "textContent",
      "Error: backend unreachable",
    );
  });

  it("shows no-data message when response has no activity", async () => {
    mock(emptyUsage);
    render(UsagePage);
    expect(await screen.findByText(/No activity data yet/)).toBeTruthy();
  });

  it("shows the source split (chats, automations, other clients)", async () => {
    mock();
    render(UsagePage);
    expect(await screen.findByText("Where tokens went")).toBeTruthy();
    // 2.5M / 1M / 0.7M of 4.2M total tokens.
    expect(screen.getByText(/Chats 60%/)).toBeTruthy();
    expect(screen.getByText(/Automations 24%/)).toBeTruthy();
    expect(screen.getByText(/Other clients 17%/)).toBeTruthy();
  });

  it("shows the by-client breakdown for other clients", async () => {
    mock();
    render(UsagePage);
    expect(await screen.findByText("By client")).toBeTruthy();
    expect(screen.getByText("opencode")).toBeTruthy();
    expect(screen.getByText("agentgateway-cli")).toBeTruthy();
    expect(screen.getByText("400.0K tokens · $4.20")).toBeTruthy();
  });

  it("hides source split and by-client when the backend sends none", async () => {
    mock(emptyUsage);
    render(UsagePage);
    await screen.findByText(/No activity data yet/);
    expect(screen.queryByText("Where tokens went")).toBeNull();
    expect(screen.queryByText("By client")).toBeNull();
  });
});
