import { afterEach, describe, expect, it, vi } from "vitest";
import { KEYBOARD_MIN_PX, trackKeyboard } from "./viewport";

function setup(innerHeight: number, vvHeight: number) {
  const vvListeners: Record<string, () => void> = {};
  const winListeners: Record<string, () => void> = {};
  const vv = {
    height: vvHeight,
    addEventListener: (t: string, f: () => void) => (vvListeners[t] = f),
    removeEventListener: vi.fn(),
  };
  const win = {
    innerHeight,
    innerWidth: 390,
    visualViewport: vv as unknown as VisualViewport,
    scrollTo: vi.fn(),
    addEventListener: (t: string, f: () => void) => (winListeners[t] = f),
    removeEventListener: vi.fn(),
  };
  const input = document.createElement("textarea");
  document.body.append(input);
  const doc = {
    documentElement: document.documentElement,
    activeElement: null as Element | null,
  };
  const stop = trackKeyboard(win, doc);
  return { vv, win, doc, input, vvListeners, winListeners, stop };
}

afterEach(() => {
  document.body.innerHTML = "";
  document.documentElement.removeAttribute("style");
  delete document.documentElement.dataset.keyboard;
});

describe("trackKeyboard", () => {
  it("overrides the app height when the keyboard overlays the layout viewport (iOS)", () => {
    const t = setup(800, 800);
    t.doc.activeElement = t.input;
    t.vv.height = 800 - 300;
    t.vvListeners.resize();
    expect(
      document.documentElement.style.getPropertyValue("--app-height"),
    ).toBe("500px");
    expect(document.documentElement.dataset.keyboard).toBe("");
    expect(t.win.scrollTo).toHaveBeenCalledWith(0, 0);
    // Keyboard dismissed.
    t.doc.activeElement = null;
    t.vv.height = 800;
    t.vvListeners.resize();
    expect(
      document.documentElement.style.getPropertyValue("--app-height"),
    ).toBe("");
    expect(document.documentElement.dataset.keyboard).toBeUndefined();
    t.stop();
  });

  it("leaves the height alone when the layout viewport itself shrinks (resizes-content)", () => {
    const t = setup(800, 800);
    t.doc.activeElement = t.input;
    t.win.innerHeight = 500;
    t.vv.height = 500;
    t.vvListeners.resize();
    expect(
      document.documentElement.style.getPropertyValue("--app-height"),
    ).toBe("");
    // Still flagged, so the home-indicator inset is dropped.
    expect(document.documentElement.dataset.keyboard).toBe("");
    t.stop();
  });

  it("ignores small viewport changes and non-text focus", () => {
    const t = setup(800, 800);
    t.doc.activeElement = t.input;
    t.vv.height = 800 - (KEYBOARD_MIN_PX - 1);
    t.vvListeners.resize();
    expect(document.documentElement.dataset.keyboard).toBeUndefined();
    t.doc.activeElement = document.createElement("button");
    t.vv.height = 400;
    t.vvListeners.resize();
    expect(document.documentElement.dataset.keyboard).toBeUndefined();
    expect(
      document.documentElement.style.getPropertyValue("--app-height"),
    ).toBe("");
    t.stop();
  });
});
