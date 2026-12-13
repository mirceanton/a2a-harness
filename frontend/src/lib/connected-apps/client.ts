import { ConnectError } from "@connectrpc/connect";
import { clients } from "#lib/api/clients.ts";
import {
  AddTokenRequestSchema,
  type ConnectedApp,
} from "#lib/gen/harness/v1/connected_app_pb.ts";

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
 * AddToken/ReplaceToken verify the token against the provider before storing it
 * (T24): a 401 refuses the token, and the returned app carries the account_name
 * the provider reported. `note` rides along only once the proto carries
 * AddTokenRequest.note / ReplaceTokenRequest.note (still missing, listed in the
 * T26 report); protobuf-es drops unknown fields until then, and
 * supportsTokenNote() keeps the form from collecting a note the wire cannot carry.
 */
function tokenInit(appId: string, token: string, note: string) {
  const init: { appId: string; token: string; note?: string } = {
    appId,
    token,
  };
  if (note && supportsTokenNote()) init.note = note;
  return init;
}

/** Additive-field gate: the optional note on the token form. */
export function supportsTokenNote(): boolean {
  return AddTokenRequestSchema.fields.some((f) => f.localName === "note");
}

export function connectedAppError(error: unknown): string {
  return (
    ConnectError.from(error).rawMessage ||
    "Unable to complete connected app request."
  );
}
