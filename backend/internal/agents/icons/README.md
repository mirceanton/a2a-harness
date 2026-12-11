# icons — agent icons at `GET /api/agents/{name}/icon`

T12. Serves the icon for one catalog agent, in this order:

1. **The card's `iconUrl`** — fetched through AgentGateway as the caller when a
   token source is wired. Kagent v1alpha3 cards never set it (S4 Q1); the
   source is supported for cards that do. S4's decision was to skip the card
   entirely; the T12 brief explicitly asks to support it, so it stays first in
   the chain but is inactive until T05 supplies tokens.
2. **The CRD annotation** `harness.mirceanton.com/icon-url` (S4/T27), read
   through T10's `catalog.Lookup` (`Entry.AnnotationIconURL`).
3. **Generated initials** — first letter of up to two words of the display
   name (split on `-`/`_`/space), on a tile whose colour is an FNV-1a pick
   from the `--avatar-*` palette in `frontend/src/lib/theme/tokens.css`. The
   font stack is bundled in the SVG; nothing external is loaded. Note: the
   mockup tiles use hand-picked brand codes (HL = HomeLab, TN = TrueNAS,
   MK = MiKrotik, RC = RCA); the brief's split rule yields HT/TA/MA/RA for
   those names — the rule is followed, the tile look matches.

Unknown or hidden agent → **404** (`catalog.Lookup` excludes hidden agents).
Catalog unreachable → 503. **Any icon-fetch failure falls back to initials**,
so an agent (or its icon host) that is down still gets an icon.

## SSRF guards (`fetch.go`)

- `https:` only for remote URLs; `data:image/...` only for annotations.
- The hostname is resolved once, **every resolved IP is checked at dial
  time** (loopback, RFC1918/fc00::/7, link-local, multicast, unspecified,
  CGNAT, benchmarking and reserved space are refused), and the connection
  dials the checked address directly — no second resolution, no DNS-rebind
  window. Redirects go through the same transport (max 3) and may never
  leave https.
- 256 KB size cap, 5 s timeout, image content types only
  (png, jpeg, svg+xml, webp, gif), no credentials in URLs.
- SVG responses carry `Content-Security-Policy: default-src 'none';
  style-src 'unsafe-inline'`; every response carries
  `X-Content-Type-Options: nosniff`.

## Cache

Fetched bytes: LRU (256 entries) + TTL (1 h, `HARNESS_ICON_CACHE_TTL`), keyed
by name + source URL; failures are remembered for a tenth of the TTL so a down
host is not hammered but a recovered one is retried. Icon-source resolution
(card fetches) is cached 60 s and single-flighted per agent. Responses:
`Cache-Control: public, max-age=3600` + SHA-256 ETag, `If-None-Match` → 304.

## Auth wiring (T05, merged)

The `/api/` route picks up the registry middleware automatically, but T05's
session middleware is anonymous-safe — it attaches identity without rejecting.
The composition root therefore wraps the handler with `auth.Require` (the
plain-HTTP counterpart of the catalog's `WithHandlerOptions` +
`auth.Interceptor`) and enables the card source with `auth.AccessToken`:

```go
icons.NewModule(icons.WithTokenSource(auth.AccessToken), icons.WithMiddleware(auth.Require))
```

`WithLookup` can share T10's catalog instance (`catalogModule.Catalog()`);
without it the module builds its own read-only catalog from
`HARNESS_AGENT_NAMESPACES` / `HARNESS_KUBECONFIG` (same settings as T10).

## Tests

All three sources (httptest TLS icon servers for card and annotation URLs,
data: URLs, golden initials SVGs), the SSRF guards (http refused, DNS
resolving to loopback/private refused at dial time with the real IP check,
redirects to private/http refused, oversize, wrong content type, timeout),
down-agent fallbacks, 404s, ETag/304, cache TTL/LRU, and both auth-wrapping
paths. The fetch mechanics run against httptest on loopback with a test-only
resolver/allowlist; the production guard (`isPublicIP`) is tested separately
and rejects loopback.
