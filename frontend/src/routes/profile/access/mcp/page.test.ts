import { create } from "@bufbuild/protobuf";
import { render, screen } from "@testing-library/svelte";
import { afterEach, describe, expect, it, vi } from "vitest";
import { clients } from "$lib/api/clients";
import {
  AccessKind,
  ListAccessResponseSchema,
} from "$lib/gen/harness/v1/profile_pb";
import McpPage from "./+page.svelte";

const mockEntries = create(ListAccessResponseSchema, {
  entries: [
    {
      kind: AccessKind.MCP_SERVER,
      id: "kubernetes",
      displayName: "kubernetes",
      grantingRoles: ["homelab-ops"],
      mcpServer: {
        id: "kubernetes",
        name: "kubernetes",
        tools: [{ name: "get" }, { name: "list" }, { name: "apply" }],
      },
      unknownReason: "",
    },
    {
      kind: AccessKind.MCP_SERVER,
      id: "prometheus",
      displayName: "prometheus",
      grantingRoles: ["homelab-ops"],
      mcpServer: {
        id: "prometheus",
        name: "prometheus",
        tools: [{ name: "query" }],
      },
      unknownReason: "Server not reachable (connection refused)",
    },
    {
      kind: AccessKind.MCP_SERVER,
      id: "github",
      displayName: "github",
      grantingRoles: ["harness-admin"],
      mcpServer: {
        id: "github",
        name: "github",
        tools: [{ name: "pr" }, { name: "issue" }],
      },
      unknownReason: "",
    },
  ],
  roles: ["harness-admin", "homelab-ops"],
  nextPageToken: "",
});

const emptyEntries = create(ListAccessResponseSchema, {
  entries: [],
  roles: [],
  nextPageToken: "",
});

afterEach(() => vi.restoreAllMocks());

describe("Access MCP tab", () => {
  it("renders a table with MCP server rows", async () => {
    vi.spyOn(clients.profile, "listAccess").mockResolvedValue(mockEntries);
    render(McpPage);
    expect(await screen.findByText("kubernetes")).toBeTruthy();
    expect(screen.getByText("prometheus")).toBeTruthy();
    expect(screen.getByText("github")).toBeTruthy();
  });

  it("shows tool counts per server", async () => {
    vi.spyOn(clients.profile, "listAccess").mockResolvedValue(mockEntries);
    render(McpPage);
    expect(await screen.findByText("3 tools")).toBeTruthy();
    expect(screen.getByText("1 tools")).toBeTruthy();
    expect(screen.getByText("2 tools")).toBeTruthy();
  });

  it("shows granting role badges", async () => {
    vi.spyOn(clients.profile, "listAccess").mockResolvedValue(mockEntries);
    render(McpPage);
    await screen.findByText("kubernetes");
    // homelab-ops appears in banner + two server rows
    const ops = screen.getAllByText("homelab-ops");
    expect(ops.length).toBe(3);
    // harness-admin appears in banner + one server row
    const admins = screen.getAllByText("harness-admin");
    expect(admins.length).toBe(2);
  });

  it("shows empty state when no entries", async () => {
    vi.spyOn(clients.profile, "listAccess").mockResolvedValue(emptyEntries);
    render(McpPage);
    expect(
      await screen.findByText("No MCP servers available for your roles."),
    ).toBeTruthy();
  });

  it("shows error on load failure", async () => {
    vi.spyOn(clients.profile, "listAccess").mockRejectedValue(
      new Error("unavailable"),
    );
    render(McpPage);
    expect(await screen.findByRole("alert")).toHaveProperty(
      "textContent",
      "Error: unavailable",
    );
  });

  it("shows unknown_reason when MCP access cannot be determined", async () => {
    vi.spyOn(clients.profile, "listAccess").mockResolvedValue(mockEntries);
    render(McpPage);
    await screen.findByText("kubernetes");
    expect(
      screen.getByText("Server not reachable (connection refused)"),
    ).toBeTruthy();
  });
});
