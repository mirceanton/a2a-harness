import { create } from "@bufbuild/protobuf";
import { fireEvent, render, screen, waitFor } from "@testing-library/svelte";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { connectedApps } from "#lib/connected-apps/client.ts";
import * as connectUrl from "#lib/chat/connect-url.ts";
import {
  ConnectedAppSchema,
  ConnectedAppStatus,
  CredentialType,
  StartOAuthResponseSchema,
} from "#lib/gen/harness/v1/connected_app_pb.ts";
import ConnectPrompt from "./ConnectPrompt.svelte";

const app = (init = {}) =>
  create(ConnectedAppSchema, {
    id: "github",
    name: "GitHub",
    credentialType: CredentialType.OAUTH,
    status: ConnectedAppStatus.NOT_CONNECTED,
    mcpServerIds: ["github"],
    ...init,
  });

beforeEach(() => vi.restoreAllMocks());

describe("ConnectPrompt", () => {
  it("names the app and the server it unlocks", async () => {
    vi.spyOn(connectedApps, "list").mockResolvedValue([app()]);
    render(ConnectPrompt, { appId: "github" });
    expect(await screen.findByText(/Connect GitHub/)).toBeTruthy();
    expect(screen.getByText(/use github as you/)).toBeTruthy();
  });

  it("links a token app to the Connected apps tab, keeping the same-origin check", async () => {
    vi.spyOn(connectedApps, "list").mockResolvedValue([
      app({
        id: "homeassistant",
        name: "Home Assistant",
        credentialType: CredentialType.TOKEN,
        mcpServerIds: ["homeassistant"],
      }),
    ]);
    const { rerender } = render(ConnectPrompt, { appId: "homeassistant" });
    const href = () =>
      screen.getByRole("link", { name: "Connect" }).getAttribute("href");
    await waitFor(() =>
      expect(href()).toBe("/profile/apps?connect=homeassistant"),
    );
    await rerender({
      appId: "homeassistant",
      connectUrl: "/profile/connected-apps?connect=homeassistant",
    });
    expect(href()).toBe("/profile/connected-apps?connect=homeassistant");
    await rerender({
      appId: "homeassistant",
      connectUrl: "https://evil.example/connect",
    });
    expect(href()).toBe("/profile/apps?connect=homeassistant");
    await rerender({
      appId: "homeassistant",
      connectUrl: "/\\evil.example/connect",
    });
    expect(href()).toBe("/profile/apps?connect=homeassistant");
  });

  it("starts OAuth and redirects full-page for an OAuth app", async () => {
    vi.spyOn(connectedApps, "list").mockResolvedValue([app()]);
    const start = vi.spyOn(connectedApps, "startOAuth").mockResolvedValue(
      create(StartOAuthResponseSchema, {
        authorizationUrl: "https://accounts.example.com/authorize?state=github",
      }),
    );
    const redirect = vi
      .spyOn(connectUrl, "redirect")
      .mockImplementation(() => {});
    render(ConnectPrompt, { appId: "github" });
    await fireEvent.click(
      await screen.findByRole("button", { name: "Connect" }),
    );
    await waitFor(() =>
      expect(redirect).toHaveBeenCalledWith(
        "https://accounts.example.com/authorize?state=github",
      ),
    );
    expect(start).toHaveBeenCalledWith("github");
  });

  it("offers Retry once the app is connected, and wires it to the chat", async () => {
    vi.spyOn(connectedApps, "list").mockResolvedValue([
      app({ status: ConnectedAppStatus.CONNECTED }),
    ]);
    const onretry = vi.fn();
    render(ConnectPrompt, { appId: "github", onretry });
    expect(await screen.findByText(/GitHub is connected/)).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Connect" })).toBeNull();
    await fireEvent.click(screen.getByRole("button", { name: "Retry" }));
    expect(onretry).toHaveBeenCalled();
  });

  it("offers Retry next to Connect while still not connected", async () => {
    vi.spyOn(connectedApps, "list").mockResolvedValue([app()]);
    const onretry = vi.fn();
    render(ConnectPrompt, { appId: "github", onretry });
    await fireEvent.click(await screen.findByRole("button", { name: "Retry" }));
    expect(onretry).toHaveBeenCalled();
    expect(screen.getByRole("button", { name: "Connect" })).toBeTruthy();
  });

  it("resolves the app when app_id carries the MCP server name", async () => {
    vi.spyOn(connectedApps, "list").mockResolvedValue([
      app({ id: "github", mcpServerIds: ["github-mcp"] }),
    ]);
    const start = vi.spyOn(connectedApps, "startOAuth").mockResolvedValue(
      create(StartOAuthResponseSchema, {
        authorizationUrl: "https://accounts.example.com/authorize?state=github",
      }),
    );
    vi.spyOn(connectUrl, "redirect").mockImplementation(() => {});
    render(ConnectPrompt, { appId: "github-mcp" });
    expect(await screen.findByText(/Connect GitHub/)).toBeTruthy();
    await fireEvent.click(screen.getByRole("button", { name: "Connect" }));
    await waitFor(() => expect(start).toHaveBeenCalledWith("github"));
  });

  it("matches the app by app_id first and by server_id second", async () => {
    const firefly = app({
      id: "firefly",
      name: "Firefly III",
      credentialType: CredentialType.TOKEN,
      mcpServerIds: ["firefly-user"],
    });
    vi.spyOn(connectedApps, "list").mockResolvedValue([app(), firefly]);
    // The pre-flight check sends the real app id and the server.
    const first = render(ConnectPrompt, {
      appId: "firefly",
      serverId: "firefly-user",
    });
    expect(await screen.findByText(/Connect Firefly III/)).toBeTruthy();
    expect(screen.getByText(/use firefly-user as you/)).toBeTruthy();
    await waitFor(() =>
      expect(
        screen.getByRole("link", { name: "Connect" }).getAttribute("href"),
      ).toBe("/profile/apps?connect=firefly"),
    );
    first.unmount();
    // A gateway-originated error names only the server.
    render(ConnectPrompt, { serverId: "firefly-user" });
    expect(await screen.findByText(/Connect Firefly III/)).toBeTruthy();
  });

  it("falls back to the id when the app list cannot be loaded", async () => {
    vi.spyOn(connectedApps, "list").mockRejectedValue(new Error("offline"));
    render(ConnectPrompt, { appId: "github" });
    expect(await screen.findByText(/Connect github/)).toBeTruthy();
    expect(
      screen.getByRole("link", { name: "Connect" }).getAttribute("href"),
    ).toBe("/profile/apps?connect=github");
  });

  it("shows why an OAuth start failed", async () => {
    vi.spyOn(connectedApps, "list").mockResolvedValue([app()]);
    vi.spyOn(connectedApps, "startOAuth").mockRejectedValue(
      new Error("OAuth is not configured"),
    );
    render(ConnectPrompt, { appId: "github" });
    await fireEvent.click(
      await screen.findByRole("button", { name: "Connect" }),
    );
    expect(await screen.findByRole("alert")).toHaveProperty(
      "textContent",
      "OAuth is not configured",
    );
  });
});
