import type { Json } from "./store.svelte";

const PALETTES = ["teal", "orange", "green", "purple", "blue"] as const;
export type Palette = (typeof PALETTES)[number];

/** A stable colour for an agent name (the mockups use five palettes). */
export function paletteFor(name: string): Palette {
  let h = 0;
  for (const ch of name) h = (h * 31 + ch.charCodeAt(0)) >>> 0;
  return PALETTES[h % PALETTES.length];
}

/** Two letters for the avatar chip: first letters of the first two words, or the first two letters. */
export function initials(name: string): string {
  const words = name.split(/[-_\s.]+/).filter(Boolean);
  if (words.length >= 2) return (words[0][0] + words[1][0]).toUpperCase();
  return (words[0] ?? "?").slice(0, 2).toUpperCase();
}

/** `kubernetes · list_pods`: Kagent names MCP tools `<server>_<tool>`, so a missing server id is read from the prefix. */
export function splitTool(
  serverId: string,
  toolName: string,
): { server: string; tool: string } {
  if (serverId) return { server: serverId, tool: toolName };
  const i = toolName.indexOf("_");
  return i > 0
    ? { server: toolName.slice(0, i), tool: toolName.slice(i + 1) }
    : { server: "", tool: toolName };
}

/** `sort=restarts limit=5` for a tool's arguments, truncated for the collapsed row. */
export function compactArgs(args: Json, max = 80): string {
  if (!args || typeof args !== "object" || Array.isArray(args)) return "";
  const text = Object.entries(args)
    .map(([k, v]) => `${k}=${typeof v === "string" ? v : JSON.stringify(v)}`)
    .join(" ");
  return text.length > max ? text.slice(0, max - 1) + "…" : text;
}

export function prettyJson(v: Json): string {
  return v === undefined ? "" : JSON.stringify(v, null, 2);
}

export function formatDuration(ms: number): string {
  if (ms <= 0) return "";
  return ms < 1000 ? `${ms} ms` : `${(ms / 1000).toFixed(1)} s`;
}

export function formatSize(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${Math.max(1, Math.round(bytes / 1024))} KB`;
  return `${(bytes / 1024 / 1024).toFixed(1)} MB`;
}
