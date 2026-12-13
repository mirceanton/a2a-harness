/// <reference lib="webworker" />

import { createHandlerBoundToURL, precacheAndRoute } from "workbox-precaching";
import { NavigationRoute, registerRoute } from "workbox-routing";
import { SHARE_PATH, SHARE_PREFIX, SHARE_FIELDS } from "./lib/pwa/share";

declare const self: ServiceWorkerGlobalScope & {
  __WB_MANIFEST: Parameters<typeof precacheAndRoute>[0];
};

precacheAndRoute(self.__WB_MANIFEST);
registerRoute(
  new NavigationRoute(createHandlerBoundToURL("/"), {
    // Only known SPA screens get the offline shell. API, auth and Keycloak
    // navigations go to the network, as do all other unmatched requests.
    allowlist: [
      /^\/(?:\?|$)/,
      /^\/(?:agents(?:\/new)?|teams\/new|automations|inbox)\/?(?:\?|$)/,
      /^\/profile(?:\/(?:settings|apps|access(?:\/(?:agents|mcp))?))?\/?(?:\?|$)/,
      /^\/(?:chat|share)\/[^/?]+\/?(?:\?|$)/,
    ],
  }),
);

registerRoute(
  ({ url, request }) =>
    url.origin === self.location.origin &&
    url.pathname === SHARE_PATH &&
    request.mode === "navigate",
  async ({ request }) => {
    try {
      const form = await request.formData();
      const draft = new URLSearchParams();
      for (const field of SHARE_FIELDS) {
        const value = form.get(field);
        if (typeof value === "string" && value.trim()) draft.set(field, value);
      }
      const home = new URL("/", self.location.origin);
      if (draft.size) home.hash = SHARE_PREFIX + draft.toString();
      // The fragment is visible to the composer but is never sent over HTTP.
      // Neither the POST nor the redirect is written to Cache Storage.
      return Response.redirect(home, 303);
    } catch {
      return new Response("Couldn't read the shared content.", { status: 400 });
    }
  },
  "POST",
);

// T37 can add push and notificationclick listeners here. Keep normal activation
// (no skipWaiting or forced reload) so open clients can finish their chat turns.
