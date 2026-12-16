/**
 * Applies appearance settings (Profile > Settings) to the document:
 * theme/accent/density/font become data attributes on <html>, which
 * tokens.css styles; the UI scale is a root zoom. Called on app load
 * (root layout) and live while editing settings.
 */

export interface AccentPreset {
  key: string;
  name: string;
  hex: string;
}

export interface FontPreset {
  key: string;
  name: string;
}

/** Interface font choices in Settings, in order. All are local font stacks —
 *  nothing is downloaded. System is the default. */
export const FONTS: FontPreset[] = [
  { key: "system", name: "System" },
  { key: "humanist", name: "Humanist" },
  { key: "serif", name: "Serif" },
  { key: "mono", name: "Mono" },
];

/** UI scale choices in percent; 100 is the default (no zoom). */
export const UI_SCALES = ["90", "100", "110", "125"] as const;

/** Accent dots in Settings, in order. Copper is the warm default. */
export const ACCENTS: AccentPreset[] = [
  { key: "copper", name: "Copper", hex: "#E0A687" },
  { key: "teal", name: "Teal", hex: "#91D4BF" },
  { key: "blue", name: "Blue", hex: "#A3C9F2" },
  { key: "amber", name: "Amber", hex: "#E9BE73" },
  { key: "pink", name: "Pink", hex: "#EDAECC" },
  { key: "violet", name: "Violet", hex: "#C9B6F1" },
];

/** Hex values accepted for each preset: the current dot color plus the
 *  pre-warm-palette value users may already have saved. */
const HEX_TO_KEY = new Map<string, string>([
  ...ACCENTS.map((a) => [a.hex.toLowerCase(), a.key] as const),
  ["#5eead4", "teal"],
  ["#93c5fd", "blue"],
  ["#fbbf24", "amber"],
  ["#f9a8d4", "pink"],
  ["#c4b5fd", "violet"],
]);

/** Preset key for a saved accent hex (legacy values map too); "" = custom. */
export function accentKey(hex: string): string {
  return HEX_TO_KEY.get((hex || "").toLowerCase()) ?? "";
}

export interface Appearance {
  theme?: string;
  accentColor?: string;
  density?: string;
  interfaceFont?: string;
  uiScale?: string;
}

let current: Appearance = {};
let media: MediaQueryList | undefined;
let mediaHandler: (() => void) | undefined;

function resolvedTheme(theme: string | undefined): "dark" | "light" {
  if (theme === "light") return "light";
  if (theme === "system" && typeof window !== "undefined") {
    return window.matchMedia("(prefers-color-scheme: light)").matches
      ? "light"
      : "dark";
  }
  return "dark";
}

/** Apply settings to <html>. Unknown accent hexes become a custom accent via
 *  an inline --color-accent; the derived tokens follow it automatically. */
export function applyAppearance(settings: Appearance): void {
  if (typeof document === "undefined") return;
  current = settings;
  const root = document.documentElement;
  root.dataset.theme = resolvedTheme(settings.theme);
  root.dataset.density =
    settings.density === "compact" ? "compact" : "comfortable";
  root.dataset.font = FONTS.some((f) => f.key === settings.interfaceFont)
    ? (settings.interfaceFont as string)
    : "system";

  // UI scale: a root zoom scales text, spacing and layout together.
  const scale = (UI_SCALES as readonly string[]).includes(
    settings.uiScale ?? "",
  )
    ? Number(settings.uiScale)
    : 100;
  if (scale === 100) root.style.removeProperty("zoom");
  else root.style.setProperty("zoom", String(scale / 100));

  const hex = (settings.accentColor || "").toLowerCase();
  const key = HEX_TO_KEY.get(hex);
  if (key) {
    root.dataset.accent = key;
    root.style.removeProperty("--color-accent");
  } else if (/^#[0-9a-f]{6}$/.test(hex)) {
    root.dataset.accent = "custom";
    root.style.setProperty("--color-accent", hex);
  } else {
    root.dataset.accent = "copper";
    root.style.removeProperty("--color-accent");
  }

  // Follow the OS while "system" is selected.
  if (typeof window !== "undefined") {
    if (settings.theme === "system" && !media) {
      media = window.matchMedia("(prefers-color-scheme: light)");
      mediaHandler = () => {
        if (current.theme === "system") applyAppearance(current);
      };
      media.addEventListener("change", mediaHandler);
    } else if (settings.theme !== "system" && media && mediaHandler) {
      media.removeEventListener("change", mediaHandler);
      media = undefined;
      mediaHandler = undefined;
    }
  }
}
