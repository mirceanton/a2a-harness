import { create } from "@bufbuild/protobuf";
import { TimestampSchema } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError } from "@connectrpc/connect";
import {
  ConnectedAppSchema,
  ConnectedAppStatus,
  CredentialType,
} from "../gen/harness/v1/connected_app_pb";

const ago = (seconds: number) =>
  create(TimestampSchema, {
    seconds: BigInt(Math.floor(Date.now() / 1000) - seconds),
    nanos: 0,
  });
const now = () => ago(0);
const yesterdayAt = (hour: number, minute: number) => {
  const d = new Date();
  d.setDate(d.getDate() - 1);
  d.setHours(hour, minute, 0, 0);
  return create(TimestampSchema, {
    seconds: BigInt(Math.floor(d.getTime() / 1000)),
    nanos: 0,
  });
};

/** Accounts the mock provider reports when it accepts a credential. */
const accounts: Record<string, string> = {
  github: "octocat",
  grafana: "admin",
  proxmox: "root@pam",
  homeassistant: "mircea",
  google: "mircea@example.com",
};

/** The ProfileApps.png rows, plus an OAuth app that is not connected yet. */
const rows = [
  create(ConnectedAppSchema, {
    id: "github",
    name: "GitHub",
    description: "Repos, PRs and issues",
    status: ConnectedAppStatus.CONNECTED,
    credentialType: CredentialType.OAUTH,
    scopes: ["repo", "read:org"],
    mcpServerIds: ["github"],
    automationCount: 1,
    accountName: accounts.github,
  }),
  create(ConnectedAppSchema, {
    id: "grafana",
    name: "Grafana",
    description: "Dashboards and alerts",
    status: ConnectedAppStatus.CONNECTED,
    credentialType: CredentialType.TOKEN,
    mcpServerIds: ["grafana"],
    addedAt: ago(3 * 86400),
    lastUsedAt: ago(2 * 3600),
    accountName: accounts.grafana,
  }),
  create(ConnectedAppSchema, {
    id: "proxmox",
    name: "Proxmox",
    description: "VMs and containers",
    status: ConnectedAppStatus.EXPIRED,
    credentialType: CredentialType.TOKEN,
    mcpServerIds: ["proxmox"],
    rejectedAt: yesterdayAt(14, 2),
    accountName: accounts.proxmox,
  }),
  create(ConnectedAppSchema, {
    id: "homeassistant",
    name: "Home Assistant",
    description: "Home automation",
    status: ConnectedAppStatus.NOT_CONNECTED,
    credentialType: CredentialType.TOKEN,
    mcpServerIds: ["homeassistant"],
  }),
  create(ConnectedAppSchema, {
    id: "google",
    name: "Google",
    description: "Calendar and Drive",
    status: ConnectedAppStatus.NOT_CONNECTED,
    credentialType: CredentialType.OAUTH,
    mcpServerIds: ["google"],
  }),
];

function get(id: string) {
  const app = rows.find((a) => a.id === id);
  if (!app) throw new ConnectError("unknown connected app", Code.NotFound);
  return app;
}
function tokenApp(id: string) {
  const app = get(id);
  if (app.credentialType !== CredentialType.TOKEN)
    throw new ConnectError(
      `${app.name} connects with OAuth`,
      Code.InvalidArgument,
    );
  return app;
}

/**
 * In-memory ConnectedAppService for VITE_MOCK_API=1, mirroring T24's contract:
 * AddToken verifies before storing (a bad token is refused), ReplaceToken needs
 * an existing connection, Test on an unconnected app is a FailedPrecondition.
 * Tokens are never echoed.
 */
export const mockConnectedApps = {
  listConnectedApps: () => ({ apps: rows }),
  addToken: (req: { appId: string; token: string }) => {
    const app = tokenApp(req.appId);
    if (app.status !== ConnectedAppStatus.NOT_CONNECTED)
      throw new ConnectError(
        "the app is already connected; replace the token instead",
        Code.AlreadyExists,
      );
    if (!req.token)
      throw new ConnectError("A token is required.", Code.InvalidArgument);
    app.status = ConnectedAppStatus.CONNECTED;
    app.addedAt = now();
    app.rejectedAt = undefined;
    app.accountName = accounts[app.id] ?? "";
    return { app };
  },
  replaceToken: (req: { appId: string; token: string }) => {
    const app = tokenApp(req.appId);
    if (app.status === ConnectedAppStatus.NOT_CONNECTED)
      throw new ConnectError(
        "the app is not connected",
        Code.FailedPrecondition,
      );
    if (!req.token)
      throw new ConnectError("A token is required.", Code.InvalidArgument);
    app.status = ConnectedAppStatus.CONNECTED;
    app.rejectedAt = undefined;
    app.accountName = accounts[app.id] ?? "";
    return { app };
  },
  startOAuth: (req: { appId: string }) => {
    const app = get(req.appId);
    if (app.credentialType !== CredentialType.OAUTH)
      throw new ConnectError(
        `${app.name} connects with a token`,
        Code.InvalidArgument,
      );
    return {
      authorizationUrl: `https://accounts.example.com/authorize?client_id=harness&state=${app.id}`,
    };
  },
  testConnectedApp: (req: { appId: string }) => {
    const app = get(req.appId);
    if (app.status === ConnectedAppStatus.NOT_CONNECTED)
      throw new ConnectError(
        "the app is not connected",
        Code.FailedPrecondition,
      );
    if (app.status === ConnectedAppStatus.CONNECTED) {
      app.lastUsedAt = now();
      return {
        app,
        success: true,
        message: `${app.name} accepted the token.`,
      };
    }
    return {
      app,
      success: false,
      message: `${app.name} rejected the token.`,
    };
  },
  removeConnectedApp: (req: { appId: string }) => {
    // T24 removes the user's credential; the catalog app stays, not connected.
    const app = get(req.appId);
    app.status = ConnectedAppStatus.NOT_CONNECTED;
    app.addedAt = undefined;
    app.lastUsedAt = undefined;
    app.rejectedAt = undefined;
    app.accountName = "";
    app.scopes = [];
    return {};
  },
};
