/// <reference lib="webworker" />

import { clientsClaim } from "workbox-core";
import { createHandlerBoundToURL, precacheAndRoute } from "workbox-precaching";
import { NavigationRoute, registerRoute } from "workbox-routing";
import { SHARE_PATH, SHARE_PREFIX, SHARE_FIELDS } from "./lib/pwa/share";

declare const self: ServiceWorkerGlobalScope & {
  __WB_MANIFEST: Parameters<typeof precacheAndRoute>[0];
};

precacheAndRoute(self.__WB_MANIFEST);
clientsClaim();
registerRoute(
  new NavigationRoute(createHandlerBoundToURL("/"), {
    // Only known SPA screens get the offline shell. API, auth and Keycloak
    // navigations go to the network, as do all other unmatched requests.
    allowlist: [
      /^\/(?:\?|$)/,
      /^\/(?:agents(?:\/new)?|teams\/new|automations|inbox)\/?(?:\?|$)/,
      /^\/profile(?:\/(?:settings|apps|access(?:\/(?:agents|mcp))?))?\/?(?:\?|$)/,
      /^\/chat\/[^/?]+\/?(?:\?|$)/,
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

const uuid = /^[0-9a-f]{8}-(?:[0-9a-f]{4}-){3}[0-9a-f]{12}$/i;

function notificationPath(value: unknown): string {
  if (value === "/profile/settings") return value;
  if (
    typeof value === "string" &&
    value.startsWith("/chat/") &&
    uuid.test(value.slice(6))
  ) {
    return value;
  }
  return "/inbox";
}

self.addEventListener("message", (event) => {
  if (event.data?.type === "SKIP_WAITING") void self.skipWaiting();
});

self.addEventListener("push", (event) => {
  let payload: { title?: unknown; path?: unknown; approvalId?: unknown } = {};
  try {
    payload = event.data?.json() ?? {};
  } catch {
    // Keep a visible fallback for an unreadable push.
  }
  const approvalId =
    typeof payload.approvalId === "string" && uuid.test(payload.approvalId)
      ? payload.approvalId
      : undefined;
  const maxActions = (
    Notification as typeof Notification & { maxActions?: number }
  ).maxActions;
  const actions = approvalId
    ? [
        { action: "approve", title: "Approve" },
        { action: "reject", title: "Reject" },
      ].slice(0, maxActions ?? 0)
    : [];
  const options = {
    body: "Open Harness for details.",
    data: { path: notificationPath(payload.path), approvalId },
    actions,
  };
  event.waitUntil(
    self.registration.showNotification(
      typeof payload.title === "string"
        ? payload.title
        : "Harness notification",
      options,
    ),
  );
});

self.addEventListener("notificationclick", (event) => {
  event.notification.close();
  event.waitUntil(openNotification(event));
});

async function openNotification(event: NotificationEvent) {
  const data = event.notification.data;
  const path = notificationPath(data?.path);
  const approvalId = data?.approvalId;
  const method =
    event.action === "approve"
      ? "Approve"
      : event.action === "reject"
        ? "Reject"
        : undefined;
  // Start opening/focusing from the click itself (some browsers require user
  // activation for openWindow). The decision is independent of page startup.
  const open = focusOrOpen(path);
  const decision =
    method && typeof approvalId === "string" && uuid.test(approvalId)
      ? fetch(`/api/harness.v1.InboxService/${method}`, {
          method: "POST",
          credentials: "same-origin",
          redirect: "error",
          headers: {
            "Content-Type": "application/json",
            "Connect-Protocol-Version": "1",
          },
          body: JSON.stringify({ approvalId }),
        }).catch(() => undefined)
      : undefined;
  // Focus can be denied independently of the request. Keep the worker alive
  // until the backend finishes processing the click.
  await Promise.allSettled([open, decision]);
}

async function focusOrOpen(path: string) {
  const url = new URL(path, self.location.origin);
  const clients = await self.clients.matchAll({
    type: "window",
    includeUncontrolled: true,
  });
  const existing = clients.find((client) => {
    const current = new URL(client.url);
    return current.origin === url.origin && current.pathname === url.pathname;
  });
  if (existing) return existing.focus();
  return self.clients.openWindow(url.href);
}
