import { beforeEach, describe, expect, it } from "vitest";
import { applyAppearance, FONTS, UI_SCALES } from "./appearance";

const root = document.documentElement;

beforeEach(() => {
  applyAppearance({});
});

describe("applyAppearance", () => {
  it("defaults to the warm dark theme, system font and no zoom", () => {
    expect(root.dataset.theme).toBe("dark");
    expect(root.dataset.accent).toBe("copper");
    expect(root.dataset.density).toBe("comfortable");
    expect(root.dataset.font).toBe("system");
    expect(root.style.getPropertyValue("zoom")).toBe("");
  });

  it("applies theme, density and preset accents as data attributes", () => {
    applyAppearance({
      theme: "light",
      density: "compact",
      accentColor: "#91D4BF",
    });
    expect(root.dataset.theme).toBe("light");
    expect(root.dataset.density).toBe("compact");
    expect(root.dataset.accent).toBe("teal");
    expect(root.style.getPropertyValue("--color-accent")).toBe("");
  });

  it("maps legacy accent hexes and keeps unknown hexes as custom", () => {
    applyAppearance({ accentColor: "#5eead4" });
    expect(root.dataset.accent).toBe("teal");
    applyAppearance({ accentColor: "#123456" });
    expect(root.dataset.accent).toBe("custom");
    expect(root.style.getPropertyValue("--color-accent")).toBe("#123456");
    applyAppearance({});
    expect(root.style.getPropertyValue("--color-accent")).toBe("");
  });

  it("applies every interface font preset and falls back to system", () => {
    for (const font of FONTS) {
      applyAppearance({ interfaceFont: font.key });
      expect(root.dataset.font).toBe(font.key);
    }
    applyAppearance({ interfaceFont: "comic-sans" });
    expect(root.dataset.font).toBe("system");
  });

  it("applies the UI scale as a root zoom and clears it at 100%", () => {
    for (const scale of UI_SCALES) {
      applyAppearance({ uiScale: scale });
      if (scale === "100") {
        expect(root.style.getPropertyValue("zoom")).toBe("");
      } else {
        expect(root.style.getPropertyValue("zoom")).toBe(
          String(Number(scale) / 100),
        );
      }
    }
    applyAppearance({ uiScale: "150" });
    expect(root.style.getPropertyValue("zoom")).toBe("");
    applyAppearance({ uiScale: "125" });
    applyAppearance({});
    expect(root.style.getPropertyValue("zoom")).toBe("");
  });
});
