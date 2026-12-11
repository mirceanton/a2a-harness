/**
 * Agent avatar colours and initials — matches the five palettes in
 * theme/tokens.css and the mockup colour map:
 *
 *   HL: teal, RC: blue, GF: green, MK: orange, TN: purple
 *
 * The palette is chosen deterministically from the agent name so every
 * agent gets the same colour wherever it appears.
 */
const PALETTES: [fg: string, bg: string][] = [
  ["var(--avatar-teal-fg)", "var(--avatar-teal-bg)"], // 0
  ["var(--avatar-blue-fg)", "var(--avatar-blue-bg)"], // 1
  ["var(--avatar-green-fg)", "var(--avatar-green-bg)"], // 2
  ["var(--avatar-orange-fg)", "var(--avatar-orange-bg)"], // 3
  ["var(--avatar-purple-fg)", "var(--avatar-purple-bg)"], // 4
];

/** Derive 2-letter initials from an agent name. */
export function agentInitials(name: string): string {
  const parts = name.split(/[-_]/).filter(Boolean);
  if (parts.length >= 2) {
    return (parts[0][0] + parts[1][0]).toUpperCase();
  }
  return name.slice(0, 2).toUpperCase();
}

/** Pick a palette index deterministically from the name. */
function paletteIndex(name: string): number {
  let hash = 0;
  for (let i = 0; i < name.length; i++) {
    hash = (hash * 31 + name.charCodeAt(i)) | 0;
  }
  return Math.abs(hash) % PALETTES.length;
}

/** Return [foreground, background] CSS var references. */
export function agentColors(name: string): [string, string] {
  return PALETTES[paletteIndex(name)];
}

/**
 * Inline style string for the avatar chip used in the picker and
 * target button. Matches mockup: 20×20, radius 5px, 9px/600.
 */
export function agentAvatarStyle(name: string): string {
  const [fg, bg] = agentColors(name);
  return [
    "display:inline-flex;align-items:center;justify-content:center",
    "width:20px;height:20px;flex-shrink:0;border-radius:5px",
    `background:${bg};color:${fg}`,
    "font:600 9px Inter,sans-serif",
  ].join(";");
}
