import { create } from "@bufbuild/protobuf";
import { render, screen } from "@testing-library/svelte";
import { afterEach, describe, expect, it, vi } from "vitest";
import { clients } from "$lib/api/clients";
import {
  AccessKind,
  ListAccessResponseSchema,
} from "$lib/gen/harness/v1/profile_pb";
import AccessPage from "./+page.svelte";

const mockEntries = create(ListAccessResponseSchema, {
  entries: [
    {
      kind: AccessKind.MODEL,
      id: "sonnet-5.5",
      displayName: "Sonnet 5.5",
      grantingRoles: ["homelab-ops"],
      model: {
        id: "sonnet-5.5",
        displayName: "Sonnet 5.5",
        route: "agentgateway / anthropic",
      },
      unknownReason: "",
    },
    {
      kind: AccessKind.MODEL,
      id: "opus-5.5",
      displayName: "Opus 5.5",
      grantingRoles: ["harness-admin"],
      model: {
        id: "opus-5.5",
        displayName: "Opus 5.5",
        route: "agentgateway / anthropic",
      },
      unknownReason: "No token-passthrough binding found",
    },
    {
      kind: AccessKind.MODEL,
      id: "qwen3-32b",
      displayName: "Qwen3 32B",
      grantingRoles: ["homelab-ops"],
      model: {
        id: "qwen3-32b",
        displayName: "Qwen3 32B",
        route: "agentgateway / vllm (local)",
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

describe("Access Models tab", () => {
  it("renders a table with model rows and roles banner", async () => {
    vi.spyOn(clients.profile, "listAccess").mockResolvedValue(mockEntries);
    render(AccessPage);
    expect(await screen.findByText("Sonnet 5.5")).toBeTruthy();
    expect(screen.getByText("Opus 5.5")).toBeTruthy();
    expect(screen.getByText("Qwen3 32B")).toBeTruthy();
    // Two models share the same route
    const routes = screen.getAllByText("agentgateway / anthropic");
    expect(routes.length).toBeGreaterThanOrEqual(2);
    expect(screen.getByText("agentgateway / vllm (local)")).toBeTruthy();
  });

  it("shows the roles banner with granting roles", async () => {
    vi.spyOn(clients.profile, "listAccess").mockResolvedValue(mockEntries);
    render(AccessPage);
    expect(
      await screen.findByText(/Worked out from your Keycloak roles/),
    ).toBeTruthy();
  });

  it("shows granting role badges in the table", async () => {
    vi.spyOn(clients.profile, "listAccess").mockResolvedValue(mockEntries);
    render(AccessPage);
    await screen.findByText("Sonnet 5.5");
    // homelab-ops appears in both the banner and the table
    const ops = screen.getAllByText("homelab-ops");
    expect(ops.length).toBeGreaterThanOrEqual(2);
    // harness-admin appears in banner + one table row
    const admins = screen.getAllByText("harness-admin");
    expect(admins.length).toBe(2);
  });

  it("shows loading message before data arrives", () => {
    vi.spyOn(clients.profile, "listAccess").mockReturnValue(
      new Promise(() => {}),
    );
    render(AccessPage);
    expect(screen.getByText("Loading access…")).toBeTruthy();
  });

  it("shows an error message on failure", async () => {
    vi.spyOn(clients.profile, "listAccess").mockRejectedValue(
      new Error("permission denied"),
    );
    render(AccessPage);
    expect(await screen.findByRole("alert")).toHaveProperty(
      "textContent",
      "Error: permission denied",
    );
  });

  it("shows empty state when no entries", async () => {
    vi.spyOn(clients.profile, "listAccess").mockResolvedValue(emptyEntries);
    render(AccessPage);
    expect(
      await screen.findByText("No models available for your roles."),
    ).toBeTruthy();
  });

  it("shows unknown_reason when access cannot be determined", async () => {
    vi.spyOn(clients.profile, "listAccess").mockResolvedValue(mockEntries);
    render(AccessPage);
    await screen.findByText("Sonnet 5.5");
    expect(screen.getByText("No token-passthrough binding found")).toBeTruthy();
  });
});
