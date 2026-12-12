import { create } from "@bufbuild/protobuf";
import { fireEvent, render, screen, waitFor } from "@testing-library/svelte";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { replaceState } from "$app/navigation";
import { connectedApps } from "$lib/connected-apps/client";
import * as connectUrl from "$lib/chat/connect-url";
import {
  ConnectedAppSchema,
  ConnectedAppStatus,
  CredentialType,
  RemoveConnectedAppResponseSchema,
  StartOAuthResponseSchema,
} from "$lib/gen/harness/v1/connected_app_pb";
import AppsPage from "./+page.svelte";

const nav = vi.hoisted(() => ({
  url: new URL("http://localhost/profile/apps"),
}));
vi.mock("$app/state", () => ({ page: nav }));
vi.mock("$app/navigation", () => ({ replaceState: vi.fn() }));

const rows = [
  create(ConnectedAppSchema, {
    id: "github",
    name: "GitHub",
    status: ConnectedAppStatus.CONNECTED,
    credentialType: CredentialType.OAUTH,
    mcpServerIds: ["github"],
    scopes: ["repo", "read:org"],
    automationCount: 1,
  }),
  create(ConnectedAppSchema, {
    id: "grafana",
    name: "Grafana",
    status: ConnectedAppStatus.CONNECTED,
    credentialType: CredentialType.TOKEN,
    mcpServerIds: ["grafana"],
  }),
  create(ConnectedAppSchema, {
    id: "proxmox",
    name: "Proxmox",
    status: ConnectedAppStatus.EXPIRED,
    credentialType: CredentialType.TOKEN,
    mcpServerIds: ["proxmox"],
  }),
  create(ConnectedAppSchema, {
    id: "homeassistant",
    name: "Home Assistant",
    status: ConnectedAppStatus.NOT_CONNECTED,
    credentialType: CredentialType.TOKEN,
    mcpServerIds: ["homeassistant"],
  }),
  create(ConnectedAppSchema, {
    id: "google",
    name: "Google",
    status: ConnectedAppStatus.NOT_CONNECTED,
    credentialType: CredentialType.OAUTH,
    mcpServerIds: ["google"],
  }),
];

beforeEach(() => {
  vi.restoreAllMocks();
  nav.url = new URL("http://localhost/profile/apps");
  vi.spyOn(connectedApps, "list").mockResolvedValue(rows);
});

describe("Connected apps tab", () => {
  it("lists every app in its state with the intro and footer copy", async () => {
    render(AppsPage);
    expect(await screen.findByText("GitHub")).toBeTruthy();
    expect(screen.getByText("Grafana")).toBeTruthy();
    expect(screen.getByText("Proxmox")).toBeTruthy();
    expect(screen.getByText("Home Assistant")).toBeTruthy();
    expect(screen.getAllByText(/Connected/)).toHaveLength(2);
    expect(screen.getByText(/Expired/)).toBeTruthy();
    expect(screen.getAllByText("Not connected")).toHaveLength(2);
    expect(screen.getByText(/Some tools act as you/)).toBeTruthy();
    expect(
      screen.getByText(/Apps appear here when an MCP server in Git/),
    ).toBeTruthy();
  });

  it("shows a banner and refreshes after a successful OAuth return", async () => {
    nav.url = new URL("http://localhost/profile/apps?connected=github");
    render(AppsPage);
    await waitFor(() =>
      expect(screen.getByRole("status").textContent).toContain(
        "GitHub connected.",
      ),
    );
    expect(replaceState).toHaveBeenCalledWith("/profile/apps", {});
    expect(connectedApps.list).toHaveBeenCalled();
    await fireEvent.click(screen.getByRole("button", { name: "Dismiss" }));
    expect(screen.queryByRole("status")).toBeNull();
  });

  it("shows the provider's message after a failed OAuth return", async () => {
    nav.url = new URL("http://localhost/profile/apps?error=access_denied");
    render(AppsPage);
    expect(await screen.findByRole("alert")).toHaveProperty(
      "textContent",
      expect.stringContaining("Connection failed: access_denied"),
    );
    expect(replaceState).toHaveBeenCalledWith("/profile/apps", {});
  });

  it("?connect= opens the token form of a not-connected token app", async () => {
    nav.url = new URL("http://localhost/profile/apps?connect=homeassistant");
    render(AppsPage);
    expect(
      await screen.findByLabelText("Long-lived access token"),
    ).toBeTruthy();
    expect(replaceState).toHaveBeenCalledWith("/profile/apps", {});
  });

  it("#<app> from a chat prompt opens the same form", async () => {
    nav.url = new URL("http://localhost/profile/apps#homeassistant");
    render(AppsPage);
    expect(
      await screen.findByLabelText("Long-lived access token"),
    ).toBeTruthy();
  });

  it("?connect= on an OAuth app starts the OAuth flow", async () => {
    const redirect = vi
      .spyOn(connectUrl, "redirect")
      .mockImplementation(() => {});
    vi.spyOn(connectedApps, "startOAuth").mockResolvedValue(
      create(StartOAuthResponseSchema, {
        authorizationUrl: "https://accounts.example.com/authorize?state=google",
      }),
    );
    nav.url = new URL("http://localhost/profile/apps?connect=google");
    render(AppsPage);
    await waitFor(() =>
      expect(redirect).toHaveBeenCalledWith(
        "https://accounts.example.com/authorize?state=google",
      ),
    );
  });

  it("reports a failed load and an empty list", async () => {
    vi.spyOn(connectedApps, "list").mockRejectedValue(
      new Error("store unavailable"),
    );
    const { unmount } = render(AppsPage);
    expect(await screen.findByRole("alert")).toHaveProperty(
      "textContent",
      "store unavailable",
    );
    unmount();
    vi.spyOn(connectedApps, "list").mockResolvedValue([]);
    render(AppsPage);
    expect(await screen.findByText("No apps to connect yet.")).toBeTruthy();
  });

  it("drops a removed app from the list", async () => {
    vi.spyOn(connectedApps, "remove").mockResolvedValue(
      create(RemoveConnectedAppResponseSchema, {}),
    );
    render(AppsPage);
    await screen.findByText("Grafana");
    await fireEvent.click(screen.getByRole("button", { name: "Remove" }));
    await fireEvent.click(
      screen.getByRole("button", { name: "Confirm remove" }),
    );
    await waitFor(() => expect(screen.queryByText("Grafana")).toBeNull());
    expect(screen.getByText("GitHub")).toBeTruthy();
  });
});
