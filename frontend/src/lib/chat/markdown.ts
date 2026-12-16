import DOMPurify from "dompurify";
import { Marked } from "marked";

// Agent and model output is untrusted: raw HTML in it is shown as text, and whatever markdown produces
// is sanitised against a short allowlist (no scripts, styles or forms) before it is inserted. Images
// render only from origins the deployment allowlists (HARNESS_IMAGE_ORIGINS, delivered by /api/config
// and applied with setImageOrigins); every other image stays stripped.
const marked = new Marked({
  gfm: true,
  renderer: {
    html: ({ text }) => escapeHtml(text),
    image: ({ href, title, text }) => {
      if (!imageOriginAllowed(href)) return escapeHtml(text);
      const titleAttr = title ? ` title="${escapeHtml(title)}"` : "";
      return `<img src="${escapeHtml(href)}" alt="${escapeHtml(text)}"${titleAttr} loading="lazy" referrerpolicy="no-referrer">`;
    },
  },
});

function escapeHtml(s: string): string {
  return s
    .replaceAll("&", "&amp;")
    .replaceAll("<", "&lt;")
    .replaceAll(">", "&gt;")
    .replaceAll('"', "&quot;");
}

// The bundler inlines this module into more than one chunk (root layout vs the chat views), so
// plain module-level state would give each copy its own allowlist: the layout's setter would
// populate one copy while the renderer read another, stripping every inline image. Keep the set on
// a cross-copy singleton keyed by a registered symbol so all bundled instances share one allowlist.
const ORIGINS_KEY = Symbol.for("harness.markdown.imageOrigins");
type OriginsGlobal = typeof globalThis & { [ORIGINS_KEY]?: Set<string> };
function originStore(): Set<string> {
  const g = globalThis as OriginsGlobal;
  return (g[ORIGINS_KEY] ??= new Set<string>());
}

/**
 * Sets the origins allowed to serve inline images in agent markdown (the `imageOrigins` field of
 * /api/config). Entries are normalised to bare http(s) origins; invalid entries are ignored. An
 * empty list strips every image, which is also the state before the config loads.
 */
export function setImageOrigins(origins: readonly string[] | undefined): void {
  const next = new Set<string>();
  for (const origin of origins ?? []) {
    const normalized = httpOrigin(origin);
    if (normalized) next.add(normalized);
  }
  (globalThis as OriginsGlobal)[ORIGINS_KEY] = next;
}

/** httpOrigin normalises an absolute http(s) URL to its origin; anything else returns "". */
function httpOrigin(value: string): string {
  try {
    const url = new URL(value);
    if (url.protocol !== "https:" && url.protocol !== "http:") return "";
    return url.origin;
  } catch {
    return "";
  }
}

/**
 * Reports whether src is an absolute http(s) URL on an allowlisted origin. Relative URLs, other
 * schemes and lookalike hosts fail: an origin that cannot be verified is never trusted.
 */
export function imageOriginAllowed(src: string): boolean {
  const origin = httpOrigin(src);
  return origin !== "" && originStore().has(origin);
}

const ALLOWED_TAGS = [
  "p",
  "br",
  "strong",
  "em",
  "del",
  "code",
  "pre",
  "ul",
  "ol",
  "li",
  "blockquote",
  "a",
  "h1",
  "h2",
  "h3",
  "h4",
  "h5",
  "h6",
  "table",
  "thead",
  "tbody",
  "tr",
  "th",
  "td",
  "hr",
  "img",
];

DOMPurify.addHook("afterSanitizeAttributes", (node) => {
  if (node.tagName === "A") {
    node.setAttribute("target", "_blank");
    node.setAttribute("rel", "noopener noreferrer");
  }
  if (node.tagName === "IMG") {
    // Defence in depth: the markdown renderer already gates images, but raw HTML <img> tags reach
    // DOMPurify too. Anything off the allowlist is removed, not merely defanged.
    if (!imageOriginAllowed(node.getAttribute("src") ?? "")) {
      node.remove();
      return;
    }
    node.setAttribute("loading", "lazy");
    node.setAttribute("referrerpolicy", "no-referrer");
  }
  if (
    node.tagName === "CODE" &&
    !/^language-[\w-]+$/.test(node.getAttribute("class") ?? "")
  ) {
    node.removeAttribute("class");
  }
});

/** Renders markdown to sanitised HTML. */
export function renderMarkdown(source: string): string {
  const html = marked.parse(source, { async: false });
  return DOMPurify.sanitize(html, {
    ALLOWED_TAGS,
    ALLOWED_ATTR: [
      "href",
      "title",
      "class",
      "target",
      "rel",
      "src",
      "alt",
      "loading",
      "referrerpolicy",
    ],
    ALLOW_DATA_ATTR: false,
  });
}

const INLINE_TAGS = ["strong", "em", "del", "code", "a", "br"];

/** Renders inline markdown (code spans, emphasis, links) without block elements, for one-line texts. */
export function renderInline(source: string): string {
  const html = marked.parseInline(source, { async: false });
  return DOMPurify.sanitize(html, {
    ALLOWED_TAGS: INLINE_TAGS,
    ALLOWED_ATTR: ["href", "title", "target", "rel"],
    ALLOW_DATA_ATTR: false,
  });
}
