/**
 * SVG path-data strings for the composer icons. Every icon uses
 * viewBox="0 0 24 24" fill="none" stroke="currentColor"
 * stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round".
 */
export const icons: Record<string, string> = {
  attach:
    "M21 11.5l-8.6 8.6a5 5 0 0 1-7.1-7.1l8.6-8.6a3.3 3.3 0 0 1 4.7 4.7l-8.6 8.6a1.7 1.7 0 0 1-2.4-2.4l7.9-7.9",
  chat: "M21 12a8 8 0 0 1-11.6 7.1L4 20l1-4.6A8 8 0 1 1 21 12z",
  check: "M5 12l5 5L20 7",
  chevronDown: "M6 9l6 6 6-6",
  dictate: "M9 3h6v11a3 3 0 0 1-6 0zM5 11a7 7 0 0 0 14 0M12 18v3",
  mcp: "M14.7 6.3a4 4 0 0 0-5.4 5.4L3 18v3h3l6.3-6.3a4 4 0 0 0 5.4-5.4l-2.6 2.6-2.4-.6-.6-2.4z",
  send: "M12 19V5M5 12l7-7 7 7",
  voice: "M4 10v4M8 6v12M12 9v6M16 4v16M20 10v4",
  "@": "M16 12a4 4 0 1 1-8 0 4 4 0 0 1 8 0zM16 8v5a3 3 0 0 0 6 0v-1a10 10 0 1 0-4 8",
};

/**
 * Inline SVG element snippet for use inside Svelte templates.
 * The caller controls {size} and {class}.
 */
export function svgPath(name: string) {
  return icons[name] ?? "";
}
