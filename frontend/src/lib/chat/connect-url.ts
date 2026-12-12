/**
 * Where a Connect prompt may send the browser: only a path on this app, parsed
 * the way the browser parses it. A string check alone would let "/\evil.example"
 * or an embedded newline through, which the URL parser turns off-site.
 * Moved out of Notice.svelte (T17) so the T26 Connect prompt shares the check.
 */
export function safeConnectHref(connectUrl: string, fallback: string): string {
  // The credential hook sends an absolute URL on the public origin (T25), the chat a plain path.
  // Either is accepted when, parsed the way the browser parses it, it stays on this origin.
  if (connectUrl.startsWith("/") || /^https?:\/\//i.test(connectUrl)) {
    try {
      const url = new URL(connectUrl, window.location.origin);
      if (url.origin === window.location.origin) {
        return url.pathname + url.search + url.hash;
      }
    } catch {
      // not a usable URL: fall back
    }
  }
  return fallback;
}

/**
 * Full-page redirect to the provider's authorization URL, as the server returned it. Only http(s) is
 * followed: a javascript: or data: URL there would run in this page's origin.
 */
export function redirect(url: string): void {
  let target: URL;
  try {
    target = new URL(url);
  } catch {
    throw new Error("The server returned an unusable authorization URL.");
  }
  if (target.protocol !== "https:" && target.protocol !== "http:") {
    throw new Error("The server returned an unusable authorization URL.");
  }
  window.location.assign(target.href);
}
