import { afterEach, describe, expect, it, vi } from "vitest";
import { KEYBOARD_MIN_PX, trackKeyboard } from "./viewport";

function setup(innerHeight: number, vvHeight: number, touch = true) {
  const vvListeners: Record<string, () => void> = {};
  const winListeners: Record<string, () => void> = {};
  let pending: FrameRequestCallback | undefined;
  const vv = {
    height: vvHeight,
    scale: 1,
    addEventListener: (t: string, f: () => void) => (vvListeners[t] = f),
    removeEventListener: vi.fn(),
  };
  const win = {
    innerHeight,
    innerWidth: 390,
    scrollY: 0,
    visualViewport: vv as unknown as VisualViewport,
    matchMedia: () => ({ matches: touch }) as MediaQueryList,
    requestAnimationFrame: vi.fn((callback: FrameRequestCallback) => {
      pending = callback;
      return 1;
    }),
    cancelAnimationFrame: vi.fn(),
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
  const flush = () => {
    const callback = pending;
    pending = undefined;
    callback?.(0);
  };
  return { vv, win, doc, input, vvListeners, winListeners, stop, flush };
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
    t.win.scrollY = 20;
    t.vvListeners.resize();
    t.winListeners.resize();
    expect(t.win.requestAnimationFrame).toHaveBeenCalledTimes(1);
    t.flush();
    expect(
      document.documentElement.style.getPropertyValue("--app-height"),
    ).toBe("500px");
    expect(document.documentElement.dataset.keyboard).toBe("");
    expect(t.win.scrollTo).toHaveBeenCalledWith(0, 0);
    // focusout fires before activeElement settles and may occur without a viewport resize.
    t.winListeners.focusout();
    t.doc.activeElement = null;
    t.flush();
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
    t.flush();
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
    t.flush();
    expect(document.documentElement.dataset.keyboard).toBeUndefined();
    t.doc.activeElement = document.createElement("button");
    t.vv.height = 400;
    t.vvListeners.resize();
    t.flush();
    expect(document.documentElement.dataset.keyboard).toBeUndefined();
    expect(
      document.documentElement.style.getPropertyValue("--app-height"),
    ).toBe("");
    t.stop();
  });

  it("tracks the overlay on rotation, then clears it when the keyboard closes and focus remains", () => {
    const t = setup(800, 800);
    t.doc.activeElement = t.input;
    t.win.innerWidth = 800;
    t.win.innerHeight = 390;
    t.vv.height = 230;
    t.winListeners.resize();
    t.flush();
    expect(
      document.documentElement.style.getPropertyValue("--app-height"),
    ).toBe("230px");
    t.vv.height = 390;
    t.vvListeners.resize();
    t.flush();
    expect(document.documentElement.dataset.keyboard).toBeUndefined();
    expect(
      document.documentElement.style.getPropertyValue("--app-height"),
    ).toBe("");
    t.vvListeners.resize();
    t.stop();
    expect(t.win.cancelAnimationFrame).toHaveBeenCalledWith(1);
    expect(t.win.removeEventListener).toHaveBeenCalledTimes(3);
    expect(t.vv.removeEventListener).toHaveBeenCalledTimes(2);
  });

  it("ignores pinch zoom and does not subscribe on a fine-pointer desktop", () => {
    const t = setup(800, 800);
    t.doc.activeElement = t.input;
    t.vv.height = 400;
    t.vv.scale = 2;
    t.vvListeners.resize();
    t.flush();
    expect(document.documentElement.dataset.keyboard).toBeUndefined();
    t.stop();
    const desktop = setup(800, 800, false);
    expect(desktop.winListeners).toEqual({});
    expect(desktop.vvListeners).toEqual({});
    desktop.stop();
  });
});
