/**
 * Where a Connect prompt may send the browser: only a path on this app, parsed
 * the way the browser parses it. A string check alone would let "/\evil.example"
 * or an embedded newline through, which the URL parser turns off-site.
 * Moved out of Notice.svelte (T17) so the T26 Connect prompt shares the check.
 */
export function safeConnectHref(connectUrl: string, fallback: string): string {
  if (connectUrl.startsWith("/")) {
    try {
      if (
        new URL(connectUrl, window.location.origin).origin ===
        window.location.origin
      ) {
        return connectUrl;
      }
    } catch {
      // not a usable URL: fall back
    }
  }
  return fallback;
}

/** Full-page redirect, used for the OAuth authorization URL. */
export function redirect(url: string): void {
  window.location.assign(url);
}
