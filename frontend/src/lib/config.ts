/**
 * Runtime branding and deployment configuration.
 *
 * Contract assumed from the backend (T06): `GET /api/config` is plain HTTP
 * (not Connect), unauthenticated, returns JSON of the shape `AppConfig` below
 * and is safe to cache briefly. Every field except `appName` is optional;
 * missing values fall back to DEFAULT_CONFIG. The stylesheet is served at
 * `customCssUrl` (default `/api/branding/custom.css`) and is loaded after the app's
 * CSS so it can override the variables in theme/tokens.css.
 */
export interface AppConfig {
  /** Shown in the sidebar header, the document title and the phone top bar. */
  appName: string;
  /** Square icon used for the sidebar logo and the favicon. Empty: letter tile. */
  iconUrl?: string;
  /** Stylesheet injected after the app CSS. Empty: none. */
  customCssUrl?: string;
  /** Public OIDC details; the SPA does not use them (login is backend-driven). */
  oidc?: { issuer?: string; realm?: string };
  /** Feature flags by name. */
  features?: Record<string, boolean>;
  /**
   * Origins whose images agent markdown renders inline (HARNESS_IMAGE_ORIGINS).
   * Missing or empty: all images stay stripped.
   */
  imageOrigins?: string[];
}

export const DEFAULT_CONFIG: AppConfig = {
  appName: "harness",
  iconUrl: "/api/branding/icon.svg",
  customCssUrl: "/api/branding/custom.css",
};

export const CONFIG_URL = "/api/config";

/** Loads the config; a failing endpoint must not block the app, so defaults apply. */
export async function loadConfig(
  fetchFn: typeof fetch = fetch,
): Promise<AppConfig> {
  try {
    const res = await fetchFn(CONFIG_URL, { credentials: "same-origin" });
    if (!res.ok) return DEFAULT_CONFIG;
    const body = (await res.json()) as Partial<AppConfig>;
    return {
      ...DEFAULT_CONFIG,
      ...body,
      appName: body.appName || DEFAULT_CONFIG.appName,
    };
  } catch {
    return DEFAULT_CONFIG;
  }
}

/** Sets the title, favicon and custom stylesheet. Idempotent. */
export function applyBranding(
  config: AppConfig,
  doc: Document = document,
): void {
  doc.title = config.appName;
  const link = (id: string, rel: string, href: string) => {
    let el = doc.getElementById(id) as HTMLLinkElement | null;
    if (!el) {
      el = doc.createElement("link");
      el.id = id;
      el.rel = rel;
      doc.head.appendChild(el);
    }
    el.href = href;
  };
  if (config.iconUrl) link("branding-icon", "icon", config.iconUrl);
  // Appended last so it wins over the app's stylesheets on equal specificity.
  if (config.customCssUrl)
    link("branding-css", "stylesheet", config.customCssUrl);
}
