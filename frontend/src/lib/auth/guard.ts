import { Code, ConnectError, type Interceptor } from "@connectrpc/connect";
import { shareReturnHash } from "#lib/pwa/share.ts";

/**
 * Auth contract assumed from the backend (T05): the session is an HttpOnly
 * cookie; no token ever reaches JavaScript. When the session is missing or
 * expired a Connect call fails with `unauthenticated`, and the SPA navigates the
 * whole browser to `/api/auth/login?return_to=<path>`. That endpoint starts the
 * Keycloak login and finally redirects back to `return_to` (a same-origin path
 * with optional query and hash; the backend must reject anything else).
 */
export const LOGIN_PATH = "/api/auth/login";

export function loginUrl(returnTo: string): string {
  return `${LOGIN_PATH}?return_to=${encodeURIComponent(returnTo)}`;
}

export function isUnauthenticated(err: unknown): boolean {
  return ConnectError.from(err).code === Code.Unauthenticated;
}

interface LocationLike {
  pathname: string;
  search: string;
  hash: string;
}

/** Redirects to login when err is `unauthenticated`; returns whether it did. */
export function redirectIfUnauthenticated(
  err: unknown,
  loc: LocationLike = window.location,
  navigate: (url: string) => void = (url) => window.location.assign(url),
): boolean {
  if (!isUnauthenticated(err)) return false;
  navigate(
    loginUrl(
      loc.pathname + loc.search + shareReturnHash(loc.pathname, loc.hash),
    ),
  );
  return true;
}

/** Connect interceptor applying the guard to every unary call. */
export const authInterceptor: Interceptor = (next) => async (req) => {
  try {
    return await next(req);
  } catch (err) {
    redirectIfUnauthenticated(err);
    throw err;
  }
};
