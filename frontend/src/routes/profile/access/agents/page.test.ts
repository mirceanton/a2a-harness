import { create } from "@bufbuild/protobuf";
import { render, screen } from "@testing-library/svelte";
import { afterEach, describe, expect, it, vi } from "vitest";
import { clients } from "$lib/api/clients";
import { AgentKind } from "$lib/gen/harness/v1/common_pb";
import {
  AccessKind,
  ListAccessResponseSchema,
} from "$lib/gen/harness/v1/profile_pb";
import AgentsPage from "./+page.svelte";

const mockEntries = create(ListAccessResponseSchema, {
  entries: [
    {
      kind: AccessKind.AGENT,
      id: "homelab-team",
      displayName: "homelab-team",
      grantingRoles: ["homelab-ops"],
      agent: {
        name: "homelab-team",
        kind: AgentKind.TEAM,
        displayName: "homelab-team",
      },
      unknownReason: "",
    },
    {
      kind: AccessKind.AGENT,
      id: "rca-agent",
      displayName: "rca-agent",
      grantingRoles: ["homelab-ops"],
      agent: {
        name: "rca-agent",
        kind: AgentKind.AGENT,
        displayName: "rca-agent",
      },
      unknownReason: "",
    },
    {
      kind: AccessKind.AGENT,
      id: "gitops-fixer",
      displayName: "gitops-fixer",
      grantingRoles: ["harness-admin"],
      agent: {
        name: "gitops-fixer",
        kind: AgentKind.AGENT,
        displayName: "gitops-fixer",
      },
      unknownReason: "Role mapped but agent not found in cluster",
    },
    {
      kind: AccessKind.AGENT,
      id: "backup-team",
      displayName: "backup-team",
      grantingRoles: ["media"],
      agent: {
        name: "backup-team",
        kind: AgentKind.TEAM,
        displayName: "backup-team",
      },
      unknownReason: "",
    },
  ],
  roles: ["harness-admin", "homelab-ops", "media"],
  nextPageToken: "",
});

const emptyEntries = create(ListAccessResponseSchema, {
  entries: [],
  roles: [],
  nextPageToken: "",
});

afterEach(() => vi.restoreAllMocks());

describe("Access Agents tab", () => {
  it("renders a table with agent and team rows", async () => {
    vi.spyOn(clients.profile, "listAccess").mockResolvedValue(mockEntries);
    render(AgentsPage);
    expect(await screen.findByText("homelab-team")).toBeTruthy();
    expect(screen.getByText("rca-agent")).toBeTruthy();
    expect(screen.getByText("gitops-fixer")).toBeTruthy();
    expect(screen.getByText("backup-team")).toBeTruthy();
  });

  it("shows Team or Agent kind in the table", async () => {
    vi.spyOn(clients.profile, "listAccess").mockResolvedValue(mockEntries);
    render(AgentsPage);
    expect(await screen.findByText("homelab-team")).toBeTruthy();
    const teams = screen.getAllByText("Team");
    const agents = screen.getAllByText("Agent");
    expect(teams.length).toBe(2);
    expect(agents.length).toBe(2);
  });

  it("shows granting role badges", async () => {
    vi.spyOn(clients.profile, "listAccess").mockResolvedValue(mockEntries);
    render(AgentsPage);
    await screen.findByText("homelab-team");
    // Each role appears in banner + at least one row
    const ops = screen.getAllByText("homelab-ops");
    expect(ops.length).toBe(3);
    const admins = screen.getAllByText("harness-admin");
    expect(admins.length).toBe(2);
    const medias = screen.getAllByText("media");
    expect(medias.length).toBe(2);
  });

  it("shows empty state when no entries", async () => {
    vi.spyOn(clients.profile, "listAccess").mockResolvedValue(emptyEntries);
    render(AgentsPage);
    expect(
      await screen.findByText("No agents or teams available for your roles."),
    ).toBeTruthy();
  });

  it("shows error on load failure", async () => {
    vi.spyOn(clients.profile, "listAccess").mockRejectedValue(
      new Error("gateway error"),
    );
    render(AgentsPage);
    expect(await screen.findByRole("alert")).toHaveProperty(
      "textContent",
      "Error: gateway error",
    );
  });

  it("shows unknown_reason when agent access cannot be determined", async () => {
    vi.spyOn(clients.profile, "listAccess").mockResolvedValue(mockEntries);
    render(AgentsPage);
    await screen.findByText("homelab-team");
    expect(
      screen.getByText("Role mapped but agent not found in cluster"),
    ).toBeTruthy();
  });
});
