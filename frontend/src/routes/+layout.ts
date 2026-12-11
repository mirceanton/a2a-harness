import { MOCK_API, clients } from "$lib/api/clients";
import { redirectIfUnauthenticated } from "$lib/auth/guard";
import { DEFAULT_CONFIG, loadConfig } from "$lib/config";
import type { LayoutLoad } from "./$types";

export const ssr = false;
export const prerender = false;

/**
 * Runs once on app load: branding first, then the auth guard. GetProfile
 * doubles as the session probe; `unauthenticated` sends the browser to login
 * (see lib/auth/guard.ts for the contract) and the shell stays blank meanwhile.
 */
export const load: LayoutLoad = async ({ fetch, url }) => {
  const config = MOCK_API
    ? { ...DEFAULT_CONFIG, customCssUrl: "" }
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
