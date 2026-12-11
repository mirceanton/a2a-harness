import { MOCK_API, clients } from "$lib/api/clients";
import { redirectIfUnauthenticated } from "$lib/auth/guard";
import { DEFAULT_CONFIG, loadConfig } from "$lib/config";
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
  const config = MOCK_API
    ? {
        ...DEFAULT_CONFIG,
        customCssUrl: "",
        iconUrl: MOCK_ICON,
        features: { attachments: true },
      }
    : await loadConfig(fetch);
  try {
    const profile = await clients.profile.getProfile({});
    return { config, profile, redirecting: false };
  } catch (err) {
    if (redirectIfUnauthenticated(err, url))
      return { config, profile: null, redirecting: true };
    throw err;
  }
};
