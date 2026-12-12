import { createClient } from "@connectrpc/connect";
import { Code, ConnectError } from "@connectrpc/connect";
import { describe, expect, it } from "vitest";
import {
  ConnectedAppService,
  ConnectedAppStatus,
} from "../gen/harness/v1/connected_app_pb";
import { createMockTransport } from "./handlers";

const client = () => createClient(ConnectedAppService, createMockTransport());
/** Proto messages carry BigInts; stringify them the way the wire would. */
const wire = (m: unknown) =>
  JSON.stringify(m, (_k, v) => (typeof v === "bigint" ? String(v) : v));

describe("mock ConnectedAppService", () => {
  it("adds, tests, replaces and removes a token without ever returning it", async () => {
    const c = client();
    const added = await c.addToken({
      appId: "homeassistant",
      token: "ha-long-lived-secret",
    });
    expect(added.app?.status).toBe(ConnectedAppStatus.CONNECTED);
    expect(added.app?.accountName).toBe("mircea");
    expect(wire(added)).not.toContain("ha-long-lived-secret");
    const tested = await c.testConnectedApp({ appId: "homeassistant" });
    expect(tested.success).toBe(true);
    expect(tested.message).toContain("accepted the token");
    expect(wire(tested)).not.toContain("ha-long-lived-secret");
    const replaced = await c.replaceToken({
      appId: "homeassistant",
      token: "ha-second-secret",
    });
    expect(replaced.app?.status).toBe(ConnectedAppStatus.CONNECTED);
    expect(wire(replaced)).not.toContain("ha-second-secret");
    await c.removeConnectedApp({ appId: "homeassistant" });
    const list = await c.listConnectedApps({});
    const gone = list.apps.find((a) => a.id === "homeassistant");
    expect(gone?.status).toBe(ConnectedAppStatus.NOT_CONNECTED);
    expect(gone?.accountName).toBe("");
  });

  it("enforces T24's preconditions: AlreadyExists, FailedPrecondition, InvalidArgument", async () => {
    const c = client();
    await c.addToken({ appId: "homeassistant", token: "first" });
    await expect(
      c.addToken({ appId: "homeassistant", token: "second" }),
    ).rejects.toMatchObject({ code: Code.AlreadyExists });
    await expect(
      c.replaceToken({ appId: "google", token: "x" }),
    ).rejects.toMatchObject({ code: Code.InvalidArgument }); // OAuth app
    await c.removeConnectedApp({ appId: "homeassistant" });
    await expect(
      c.replaceToken({ appId: "homeassistant", token: "x" }),
    ).rejects.toMatchObject({ code: Code.FailedPrecondition });
    await expect(
      c.addToken({ appId: "github", token: "x" }),
    ).rejects.toBeInstanceOf(ConnectError); // OAuth app
  });

  it("starts OAuth for OAuth apps and refuses it for token apps", async () => {
    const c = client();
    const started = await c.startOAuth({ appId: "github" });
    expect(started.authorizationUrl).toContain("https://accounts.example.com/");
    await expect(c.startOAuth({ appId: "proxmox" })).rejects.toMatchObject({
      code: Code.InvalidArgument,
    });
  });

  it("reports expired apps as failed tests and unconnected apps as errors", async () => {
    const c = client();
    const expired = await c.testConnectedApp({ appId: "proxmox" });
    expect(expired.success).toBe(false);
    expect(expired.message).toContain("rejected the token");
    expect(expired.app?.status).toBe(ConnectedAppStatus.EXPIRED);
    await expect(c.testConnectedApp({ appId: "google" })).rejects.toMatchObject(
      {
        code: Code.FailedPrecondition,
      },
    );
  });
});
