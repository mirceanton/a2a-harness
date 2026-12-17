import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { TimestampSchema } from "@bufbuild/protobuf/wkt";
import { fireEvent, render, screen, waitFor } from "@testing-library/svelte";
import { beforeEach, describe, expect, it, vi } from "vitest";
import * as appsClient from "#lib/connected-apps/client.ts";
import { connectedApps } from "#lib/connected-apps/client.ts";
import * as connectUrl from "#lib/chat/connect-url.ts";
import {
  AddTokenResponseSchema,
  ConnectedAppSchema,
  ConnectedAppStatus,
  CredentialType,
  RemoveConnectedAppResponseSchema,
  ReplaceTokenResponseSchema,
  StartOAuthResponseSchema,
  TestConnectedAppResponseSchema,
  type ConnectedApp,
} from "#lib/gen/harness/v1/connected_app_pb.ts";
import AppCard from "./AppCard.svelte";
import { shortDate } from "./format";

const app = (init: MessageInitShape<typeof ConnectedAppSchema> = {}) =>
  create(ConnectedAppSchema, {
    id: "github",
    name: "GitHub",
    credentialType: CredentialType.OAUTH,
    status: ConnectedAppStatus.CONNECTED,
    mcpServerIds: ["github"],
    scopes: ["repo", "read:org"],
    automationCount: 1,
    ...init,
  });
const tokenApp = (init: MessageInitShape<typeof ConnectedAppSchema> = {}) =>
  app({
    id: "homeassistant",
    name: "Home Assistant",
    credentialType: CredentialType.TOKEN,
    mcpServerIds: ["homeassistant"],
    scopes: [],
    automationCount: 0,
    ...init,
  });
const yesterdayAt = (hour: number, minute: number) => {
  const d = new Date();
  d.setDate(d.getDate() - 1);
  d.setHours(hour, minute, 0, 0);
  return create(TimestampSchema, {
    seconds: BigInt(Math.floor(d.getTime() / 1000)),
    nanos: 0,
  });
};
const testRes = (a: ConnectedApp, success: boolean, message: string) =>
  create(TestConnectedAppResponseSchema, { app: a, success, message });
const oauthStart = (authorizationUrl: string) =>
  create(StartOAuthResponseSchema, { authorizationUrl });

beforeEach(() => vi.restoreAllMocks());

describe("AppCard", () => {
  it("shows a connected OAuth app with scopes and automations, and tests it", async () => {
    const changed = vi.fn();
    vi.spyOn(connectedApps, "test").mockResolvedValue(
      testRes(app(), true, "GitHub accepted the credential."),
    );
    render(AppCard, { app: app(), onchanged: changed });
    expect(screen.getByText(/Connected/)).toBeTruthy();
    expect(screen.getByText("OAuth")).toBeTruthy();
    expect(screen.getByText(/scopes repo, read:org/)).toBeTruthy();
    expect(screen.getByText(/in your chats and 1 automation/)).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Replace" })).toBeNull();
    await fireEvent.click(screen.getByRole("button", { name: "Test" }));
    expect((await screen.findByRole("status")).textContent).toContain(
      "Test passed: GitHub accepted the credential.",
    );
    expect(changed).toHaveBeenCalled();
  });

  it("a failed test (401) flips the row to Expired with Reconnect", async () => {
    const expired = app({
      status: ConnectedAppStatus.EXPIRED,
      rejectedAt: yesterdayAt(14, 2),
    });
    const changed = vi.fn();
    vi.spyOn(connectedApps, "test").mockResolvedValue(
      testRes(expired, false, "GitHub rejected the credential (401)."),
    );
    const { rerender } = render(AppCard, { app: app(), onchanged: changed });
    await fireEvent.click(screen.getByRole("button", { name: "Test" }));
    await waitFor(() => expect(changed).toHaveBeenCalledWith(expired));
    expect((await screen.findByRole("status")).textContent).toContain(
      "Test failed: GitHub rejected the credential (401).",
    );
    await rerender({ app: expired, onchanged: changed });
    expect(screen.getByText(/Expired/)).toBeTruthy();
    // Time wording follows the browser locale, so build it the same way.
    const time = new Date(2020, 0, 1, 14, 2).toLocaleTimeString(undefined, {
      hour: "2-digit",
      minute: "2-digit",
    });
    expect(
      screen.getByText(`rejected by GitHub yesterday at ${time}`, {
        exact: false,
      }),
    ).toBeTruthy();
    expect(screen.getByRole("button", { name: "Reconnect" })).toBeTruthy();
  });

  it("Disconnect and Remove ask for confirmation before removing", async () => {
    const removed = vi.fn();
    const remove = vi
      .spyOn(connectedApps, "remove")
      .mockResolvedValue(create(RemoveConnectedAppResponseSchema, {}));
    const { rerender } = render(AppCard, { app: app(), onremoved: removed });
    await fireEvent.click(screen.getByRole("button", { name: "Disconnect" }));
    expect(screen.getByText(/Remove GitHub\?/)).toBeTruthy();
    expect(remove).not.toHaveBeenCalled();
    await fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
    expect(screen.queryByText(/Remove GitHub\?/)).toBeNull();
    await fireEvent.click(screen.getByRole("button", { name: "Disconnect" }));
    await fireEvent.click(
      screen.getByRole("button", { name: "Confirm remove" }),
    );
    await waitFor(() => expect(removed).toHaveBeenCalledWith("github"));
    expect(remove).toHaveBeenCalledWith("github");

    const token = tokenApp({ status: ConnectedAppStatus.CONNECTED });
    await rerender({ app: token, onremoved: removed });
    await fireEvent.click(screen.getByRole("button", { name: "Remove" }));
    await fireEvent.click(
      screen.getByRole("button", { name: "Confirm remove" }),
    );
    await waitFor(() => expect(removed).toHaveBeenCalledWith("homeassistant"));
  });

  it("Replace opens a write-only form that never echoes the token", async () => {
    const token = tokenApp({
      id: "grafana",
      name: "Grafana",
      status: ConnectedAppStatus.CONNECTED,
      mcpServerIds: ["grafana"],
    });
    const saved = tokenApp({
      id: "grafana",
      name: "Grafana",
      status: ConnectedAppStatus.CONNECTED,
      mcpServerIds: ["grafana"],
      accountName: "admin",
    });
    const replace = vi
      .spyOn(connectedApps, "replaceToken")
      .mockResolvedValue(create(ReplaceTokenResponseSchema, { app: saved }));
    const test = vi.spyOn(connectedApps, "test");
    render(AppCard, { app: token });
    await fireEvent.click(screen.getByRole("button", { name: "Replace" }));
    const input = screen.getByLabelText(
      "New long-lived access token",
    ) as HTMLInputElement;
    expect(input.type).toBe("password");
    await fireEvent.input(input, { target: { value: "glpat-supersecret" } });
    await fireEvent.click(
      screen.getByRole("button", { name: "Save and test" }),
    );
    await waitFor(() =>
      expect(replace).toHaveBeenCalledWith("grafana", "glpat-supersecret", ""),
    );
    expect(test).not.toHaveBeenCalled(); // ReplaceToken verifies itself (T24)
    await waitFor(() => expect(screen.queryByLabelText(/token/)).toBeNull());
    expect(document.body.textContent).not.toContain("glpat-supersecret");
    expect((await screen.findByRole("status")).textContent).toContain(
      "Test passed: Grafana accepted the token.",
    );
  });

  it("not connected token app: Add token, Cancel, validation and save-and-test", async () => {
    const added = tokenApp({ status: ConnectedAppStatus.NOT_CONNECTED });
    const connected = tokenApp({
      status: ConnectedAppStatus.CONNECTED,
      accountName: "mircea",
    });
    const add = vi
      .spyOn(connectedApps, "addToken")
      .mockResolvedValue(create(AddTokenResponseSchema, { app: connected }));
    const changed = vi.fn();
    render(AppCard, { app: added, onchanged: changed });
    expect(screen.getByText("Not connected")).toBeTruthy();
    expect(screen.getByText(/not connected yet/)).toBeTruthy();
    await fireEvent.click(screen.getByRole("button", { name: "Add token" }));
    const input = screen.getByLabelText(
      "Long-lived access token",
    ) as HTMLInputElement;
    expect(input.type).toBe("password");
    expect(input.placeholder).toContain("Home Assistant");
    expect(screen.getByText(/never view it again/)).toBeTruthy();
    // Empty submit is refused without calling the API.
    await fireEvent.click(
      screen.getByRole("button", { name: "Save and test" }),
    );
    expect(await screen.findByRole("alert")).toHaveProperty(
      "textContent",
      "Paste a token first.",
    );
    expect(add).not.toHaveBeenCalled();
    // Cancel closes the form and clears nothing secret into the page.
    await fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
    expect(screen.queryByLabelText("Long-lived access token")).toBeNull();
    await fireEvent.click(screen.getByRole("button", { name: "Add token" }));
    await fireEvent.input(screen.getByLabelText("Long-lived access token"), {
      target: { value: "ha-long-lived-secret" },
    });
    await fireEvent.click(
      screen.getByRole("button", { name: "Save and test" }),
    );
    await waitFor(() =>
      expect(add).toHaveBeenCalledWith(
        "homeassistant",
        "ha-long-lived-secret",
        "",
      ),
    );
    await waitFor(() => expect(changed).toHaveBeenCalledWith(connected));
    expect(document.body.textContent).not.toContain("ha-long-lived-secret");
  });

  it("expired token app: Reconnect opens the replace form", async () => {
    const expired = tokenApp({
      id: "proxmox",
      name: "Proxmox",
      status: ConnectedAppStatus.EXPIRED,
      mcpServerIds: ["proxmox"],
      rejectedAt: yesterdayAt(14, 2),
    });
    const reconnected = tokenApp({
      id: "proxmox",
      name: "Proxmox",
      status: ConnectedAppStatus.CONNECTED,
      mcpServerIds: ["proxmox"],
      accountName: "root@pam",
    });
    const replace = vi
      .spyOn(connectedApps, "replaceToken")
      .mockResolvedValue(
        create(ReplaceTokenResponseSchema, { app: reconnected }),
      );
    render(AppCard, { app: expired });
    expect(screen.getByText(/Expired/)).toBeTruthy();
    await fireEvent.click(screen.getByRole("button", { name: "Reconnect" }));
    await fireEvent.input(
      screen.getByLabelText("New long-lived access token"),
      { target: { value: "px-new-secret" } },
    );
    await fireEvent.click(
      screen.getByRole("button", { name: "Save and test" }),
    );
    await waitFor(() =>
      expect(replace).toHaveBeenCalledWith("proxmox", "px-new-secret", ""),
    );
    expect(document.body.textContent).not.toContain("px-new-secret");
    expect((await screen.findByRole("status")).textContent).toContain(
      "Test passed: Proxmox accepted the token.",
    );
  });

  it("OAuth Connect and Reconnect start the flow and redirect full-page", async () => {
    const redirect = vi
      .spyOn(connectUrl, "redirect")
      .mockImplementation(() => {});
    const start = vi
      .spyOn(connectedApps, "startOAuth")
      .mockResolvedValue(
        oauthStart("https://accounts.example.com/authorize?state=github"),
      );
    const { rerender } = render(AppCard, {
      app: app({ status: ConnectedAppStatus.NOT_CONNECTED }),
    });
    await fireEvent.click(screen.getByRole("button", { name: "Connect" }));
    await waitFor(() =>
      expect(redirect).toHaveBeenCalledWith(
        "https://accounts.example.com/authorize?state=github",
      ),
    );
    expect(start).toHaveBeenCalledWith("github");
    await rerender({ app: app({ status: ConnectedAppStatus.EXPIRED }) });
    await fireEvent.click(screen.getByRole("button", { name: "Reconnect" }));
    await waitFor(() => expect(start).toHaveBeenCalledTimes(2));
  });

  it("a refused OAuth start shows the reason", async () => {
    vi.spyOn(connectedApps, "startOAuth").mockRejectedValue(
      new Error("OAuth is not configured for GitHub"),
    );
    render(AppCard, {
      app: app({ status: ConnectedAppStatus.NOT_CONNECTED }),
    });
    await fireEvent.click(screen.getByRole("button", { name: "Connect" }));
    expect(await screen.findByRole("alert")).toHaveProperty(
      "textContent",
      "OAuth is not configured for GitHub",
    );
  });

  it("startOpen and autoConnect honour the chat prompt entry points", async () => {
    const redirect = vi
      .spyOn(connectUrl, "redirect")
      .mockImplementation(() => {});
    const start = vi
      .spyOn(connectedApps, "startOAuth")
      .mockResolvedValue(
        oauthStart("https://accounts.example.com/authorize?state=google"),
      );
    const first = render(AppCard, {
      app: tokenApp({ status: ConnectedAppStatus.NOT_CONNECTED }),
      startOpen: true,
    });
    expect(
      await screen.findByLabelText("Long-lived access token"),
    ).toBeTruthy();
    first.unmount();
    render(AppCard, {
      app: app({
        id: "google",
        name: "Google",
        status: ConnectedAppStatus.NOT_CONNECTED,
      }),
      autoConnect: true,
    });
    await waitFor(() => expect(start).toHaveBeenCalledWith("google"));
    expect(redirect).toHaveBeenCalled();
  });

  it("collects and sends a note once the proto carries the field", async () => {
    vi.spyOn(appsClient, "supportsTokenNote").mockReturnValue(true);
    const add = vi
      .spyOn(connectedApps, "addToken")
      .mockResolvedValue(create(AddTokenResponseSchema, { app: tokenApp() }));
    render(AppCard, {
      app: tokenApp({ status: ConnectedAppStatus.NOT_CONNECTED }),
      startOpen: true,
    });
    const tokenInput = await screen.findByLabelText("Long-lived access token");
    await fireEvent.input(tokenInput, {
      target: { value: "ha-secret" },
    });
    await fireEvent.input(screen.getByLabelText("Note (optional)"), {
      target: { value: "read-only dashboard token" },
    });
    await fireEvent.click(
      screen.getByRole("button", { name: "Save and test" }),
    );
    await waitFor(() =>
      expect(add).toHaveBeenCalledWith(
        "homeassistant",
        "ha-secret",
        "read-only dashboard token",
      ),
    );
  });

  it("shows the account the provider reported", () => {
    render(AppCard, { app: app({ accountName: "octocat" }) });
    expect(screen.getByText(/account octocat/)).toBeTruthy();
  });

  it("surfaces a refused token without saving or echoing it", async () => {
    const add = vi
      .spyOn(connectedApps, "addToken")
      .mockRejectedValue(new Error("the provider rejected the token"));
    render(AppCard, {
      app: tokenApp({ status: ConnectedAppStatus.NOT_CONNECTED }),
      startOpen: true,
    });
    await fireEvent.input(
      await screen.findByLabelText("Long-lived access token"),
      { target: { value: "bad-token" } },
    );
    await fireEvent.click(
      screen.getByRole("button", { name: "Save and test" }),
    );
    expect(await screen.findByRole("alert")).toHaveProperty(
      "textContent",
      "the provider rejected the token",
    );
    expect(add).toHaveBeenCalled();
    // The form stays open so the user can paste another token.
    expect(screen.getByLabelText("Long-lived access token")).toBeTruthy();
    expect(document.body.textContent).not.toContain("bad-token");
    // Even after a refusal the pasted token is gone from the input.
    expect(
      (screen.getByLabelText("Long-lived access token") as HTMLInputElement)
        .value,
    ).toBe("");
  });

  it("the token field is a password input with autocomplete off", async () => {
    render(AppCard, {
      app: tokenApp({ status: ConnectedAppStatus.NOT_CONNECTED }),
      startOpen: true,
    });
    const input = (await screen.findByLabelText(
      "Long-lived access token",
    )) as HTMLInputElement;
    expect(input.type).toBe("password");
    expect(input.autocomplete).toBe("off");
  });

  it("surfaces AlreadyExists and FailedPrecondition from the backend", async () => {
    vi.spyOn(connectedApps, "addToken").mockRejectedValue(
      new Error("the app is already connected; replace the token instead"),
    );
    const first = render(AppCard, {
      app: tokenApp({ status: ConnectedAppStatus.NOT_CONNECTED }),
      startOpen: true,
    });
    await fireEvent.input(
      await screen.findByLabelText("Long-lived access token"),
      { target: { value: "x" } },
    );
    await fireEvent.click(
      screen.getByRole("button", { name: "Save and test" }),
    );
    expect((await screen.findByRole("alert")).textContent).toContain(
      "already connected",
    );
    first.unmount();

    vi.spyOn(connectedApps, "replaceToken").mockRejectedValue(
      new Error("the app is not connected"),
    );
    render(AppCard, {
      app: tokenApp({ status: ConnectedAppStatus.EXPIRED }),
    });
    await fireEvent.click(screen.getByRole("button", { name: "Reconnect" }));
    await fireEvent.input(
      screen.getByLabelText("New long-lived access token"),
      { target: { value: "x" } },
    );
    await fireEvent.click(
      screen.getByRole("button", { name: "Save and test" }),
    );
    expect((await screen.findByRole("alert")).textContent).toContain(
      "the app is not connected",
    );
  });

  it("shows added and last-used dates for a connected token app", () => {
    const now = Date.now();
    const addedAt = create(TimestampSchema, {
      seconds: BigInt(Math.floor(now / 1000) - 3 * 86400),
    });
    render(AppCard, {
      app: tokenApp({
        id: "grafana",
        name: "Grafana",
        status: ConnectedAppStatus.CONNECTED,
        addedAt,
        lastUsedAt: create(TimestampSchema, {
          seconds: BigInt(Math.floor(now / 1000) - 7200),
        }),
      }),
    });
    expect(
      screen.getByText(`added ${shortDate(addedAt)}`, { exact: false }),
    ).toBeTruthy();
    expect(screen.getByText(/last used 2 hours ago/)).toBeTruthy();
  });
});
