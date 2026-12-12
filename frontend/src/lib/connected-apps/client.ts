import { ConnectError } from "@connectrpc/connect";
import { clients } from "$lib/api/clients";
import {
  AddTokenRequestSchema,
  ConnectedAppSchema,
  type ConnectedApp,
} from "$lib/gen/harness/v1/connected_app_pb";

/**
 * Typed wrapper over ConnectedAppService (backend T24; lib/mock/connected-apps.ts
 * serves the same methods in mock mode). Tokens are write-only: nothing here
 * reads one back, and no response carries one.
 */
export const connectedApps = {
  list: async (): Promise<ConnectedApp[]> => {
    const all: ConnectedApp[] = [];
    let pageToken = "";
    do {
      const page = await clients.connectedApp.listConnectedApps({
        pageSize: 100,
        pageToken,
      });
      all.push(...page.apps);
      pageToken = page.nextPageToken;
    } while (pageToken);
    return all;
  },
  addToken: (appId: string, token: string, note = "") =>
    clients.connectedApp.addToken(tokenInit(appId, token, note)),
  replaceToken: (appId: string, token: string, note = "") =>
    clients.connectedApp.replaceToken(tokenInit(appId, token, note)),
  startOAuth: (appId: string) => clients.connectedApp.startOAuth({ appId }),
  test: (appId: string) => clients.connectedApp.testConnectedApp({ appId }),
  remove: (appId: string) => clients.connectedApp.removeConnectedApp({ appId }),
};

/**
 * `note` rides along once T24 adds AddTokenRequest.note / ReplaceTokenRequest.note
 * (additive proto change, listed in the T26 report); protobuf-es drops unknown
 * fields until then, and supportsTokenNote() keeps the form from collecting a
 * note the wire cannot carry yet.
 */
function tokenInit(appId: string, token: string, note: string) {
  const init: { appId: string; token: string; note?: string } = {
    appId,
    token,
  };
  if (note && supportsTokenNote()) init.note = note;
  return init;
}

/** T24 additive-field gate: the optional note on the token form. */
export function supportsTokenNote(): boolean {
  return AddTokenRequestSchema.fields.some((f) => f.localName === "note");
}

/** T24 additive-field gate: the account label in an app's subtitle. */
export function supportsAccountLabel(): boolean {
  return ConnectedAppSchema.fields.some((f) => f.localName === "accountLabel");
}

export function accountLabel(app: ConnectedApp): string {
  if (!supportsAccountLabel()) return "";
  return (app as ConnectedApp & { accountLabel?: string }).accountLabel ?? "";
}

export function connectedAppError(error: unknown): string {
  return (
    ConnectError.from(error).rawMessage ||
    "Unable to complete connected app request."
  );
}
