import { create } from "@bufbuild/protobuf";
import { fireEvent, render, screen, waitFor } from "@testing-library/svelte";
import { goto } from "$app/navigation";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { connectedApps } from "#lib/connected-apps/client.ts";
import * as connectUrl from "#lib/chat/connect-url.ts";
import {
  ConnectedAppSchema,
  ConnectedAppStatus,
  CredentialType,
  RemoveConnectedAppResponseSchema,
  StartOAuthResponseSchema,
} from "#lib/gen/harness/v1/connected_app_pb.ts";
import AppsPage from "./+page.svelte";

const nav = vi.hoisted(() => ({
  url: new URL("http://localhost/profile/apps"),
}));
vi.mock("$app/state", () => ({ page: nav }));
vi.mock("$app/navigation", () => ({ goto: vi.fn() }));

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
    expect(goto).toHaveBeenCalledWith("/profile/apps", {
      shallow: true,
      replace: true,
    });
    expect(connectedApps.list).toHaveBeenCalled();
    await fireEvent.click(screen.getByRole("button", { name: "Dismiss" }));
    expect(screen.queryByRole("status")).toBeNull();
  });

  it("maps every OAuth return error code to a human message", async () => {
    const cases: Array<[string, string]> = [
      ["invalid_state", "expired or was started in another browser"],
      ["access_denied", "declined on the provider's site"],
      ["provider_error", "provider reported an error"],
      ["exchange_failed", "Could not complete the connection"],
      ["unavailable", "credential store is unavailable"],
      ["something_new", "The connection failed. Try again."],
    ];
    for (const [code, message] of cases) {
      nav.url = new URL(`http://localhost/profile/apps?error=${code}`);
      const { unmount } = render(AppsPage);
      expect((await screen.findByRole("alert")).textContent).toContain(message);
      expect(goto).toHaveBeenCalledWith("/profile/apps", {
        shallow: true,
        replace: true,
      });
      unmount();
    }
  });

  it("never echoes URL text into a banner", async () => {
    nav.url = new URL(
      "http://localhost/profile/apps?error=%3Cb%3Ephish%3C%2Fb%3E&connected=evil",
    );
    render(AppsPage);
    expect((await screen.findByRole("alert")).textContent).not.toContain(
      "phish",
    );
    expect(document.body.textContent).not.toContain("evil");
  });

  it("a malformed #escape does not break the page", async () => {
    nav.url = new URL("http://localhost/profile/apps#%E0%A4%A");
    render(AppsPage);
    expect(await screen.findByText("GitHub")).toBeTruthy();
  });

  it("?connect= takes the MCP server name the chat prompt carries", async () => {
    nav.url = new URL(
      "http://localhost/profile/apps?connect=homeassistant-mcp",
    );
    vi.spyOn(connectedApps, "list").mockResolvedValue(
      rows.map((r) =>
        r.id === "homeassistant"
          ? create(ConnectedAppSchema, {
              ...r,
              mcpServerIds: ["homeassistant-mcp"],
            })
          : r,
      ),
    );
    render(AppsPage);
    expect(
      await screen.findByLabelText("Long-lived access token"),
    ).toBeTruthy();
  });

  it("?connect= on an already connected OAuth app does not start the flow", async () => {
    const start = vi.spyOn(connectedApps, "startOAuth");
    nav.url = new URL("http://localhost/profile/apps?connect=github");
    render(AppsPage);
    await screen.findByText("GitHub");
    expect(start).not.toHaveBeenCalled();
  });

  it("?connect= opens the token form of a not-connected token app", async () => {
    nav.url = new URL("http://localhost/profile/apps?connect=homeassistant");
    render(AppsPage);
    expect(
      await screen.findByLabelText("Long-lived access token"),
    ).toBeTruthy();
    expect(goto).toHaveBeenCalledWith("/profile/apps", {
      shallow: true,
      replace: true,
    });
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

  it("a removed app stays in the list as not connected (T24)", async () => {
    vi.spyOn(connectedApps, "remove").mockResolvedValue(
      create(RemoveConnectedAppResponseSchema, {}),
    );
    const after = rows.map((a) =>
      a.id === "grafana"
        ? create(ConnectedAppSchema, {
            ...a,
            status: ConnectedAppStatus.NOT_CONNECTED,
            addedAt: undefined,
            lastUsedAt: undefined,
            accountName: "",
          })
        : a,
    );
    vi.spyOn(connectedApps, "list")
      .mockResolvedValueOnce(rows)
      .mockResolvedValue(after);
    render(AppsPage);
    await screen.findByText("Grafana");
    await fireEvent.click(screen.getByRole("button", { name: "Remove" }));
    await fireEvent.click(
      screen.getByRole("button", { name: "Confirm remove" }),
    );
    await waitFor(() =>
      expect(screen.getAllByText("Not connected")).toHaveLength(3),
    );
    expect(screen.getByText("Grafana")).toBeTruthy();
    expect(screen.getByText("GitHub")).toBeTruthy();
  });
});
