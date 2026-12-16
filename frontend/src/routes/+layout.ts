import { ConnectError } from "@connectrpc/connect";
import { MOCK_API, clients } from "#lib/api/clients.ts";
import { redirectIfUnauthenticated } from "#lib/auth/guard.ts";
import { DEFAULT_CONFIG, loadConfig } from "#lib/config.ts";
import { setImageOrigins } from "#lib/chat/markdown.ts";
import { voiceCapabilities } from "#lib/voice/api.ts";
import type { LayoutLoad } from "./$types";

/** A working icon for mock and preview builds, where /api/branding/icon.svg does not exist. */
const MOCK_ICON =
  "data:image/svg+xml," +
  encodeURIComponent(
    '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 28 28"><rect width="28" height="28" rx="8" fill="#5eead4"/><text x="14" y="19.5" text-anchor="middle" font-family="monospace" font-size="16" font-weight="600" fill="#0b0d11">h</text></svg>',
  );

export const ssr = false;
export const prerender = false;

/**
 * Runs once on app load: branding first, then the auth guard. GetProfile
 * doubles as the session probe; `unauthenticated` sends the browser to login
 * (see lib/auth/guard.ts for the contract) and the shell stays blank meanwhile.
 */
export const load: LayoutLoad = async ({ fetch, url }) => {
  if (!navigator.onLine) {
    setImageOrigins(DEFAULT_CONFIG.imageOrigins);
    return {
      config: DEFAULT_CONFIG,
      profile: null,
      redirecting: false,
      offline: true,
    };
  }

  const config = MOCK_API
    ? {
        ...DEFAULT_CONFIG,
        customCssUrl: "",
        iconUrl: MOCK_ICON,
        features: { attachments: true },
      }
    : await loadConfig(fetch);
  // Apply during load, before any component renders: onMount fires after the first render, so
  // history markdown rendered on load would otherwise see an empty allowlist and strip its images.
  setImageOrigins(config.imageOrigins);
  try {
    const profile = await clients.profile.getProfile({});
    return {
      config,
      profile,
      voice: await voiceCapabilities(),
      redirecting: false,
    };
  } catch (err) {
    // A failing root load can bypass the Svelte layout altogether. Render the
    // offline shell explicitly rather than showing the generic error page.
    if (!navigator.onLine || ConnectError.from(err).cause instanceof TypeError)
      return { config, profile: null, redirecting: false, offline: true };
    if (redirectIfUnauthenticated(err, url))
      return { config, profile: null, redirecting: true };
    throw err;
  }
};
