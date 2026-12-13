/**
 * On-screen keyboard handling.
 *
 * Android Chrome honours `interactive-widget=resizes-content` (app.html): the layout viewport
 * shrinks, so the shell's `100dvh` already ends above the keyboard. iOS Safari and the iOS
 * standalone PWA ignore it: the layout viewport stays full height and the keyboard overlays the
 * page. There we follow the VisualViewport instead and publish its height as `--app-height`,
 * which the shell prefers over `100dvh`. `data-keyboard` is set on <html> while the keyboard is
 * up so the bottom safe-area inset (home indicator, hidden behind the keyboard) is dropped.
 */

interface Doc {
  documentElement: HTMLElement;
  activeElement: Element | null;
}
interface Win {
  innerHeight: number;
  innerWidth: number;
  scrollY: number;
  visualViewport: VisualViewport | null;
  matchMedia(query: string): MediaQueryList;
  requestAnimationFrame(callback: FrameRequestCallback): number;
  cancelAnimationFrame(id: number): void;
  scrollTo(x: number, y: number): void;
  addEventListener(type: string, fn: () => void): void;
  removeEventListener(type: string, fn: () => void): void;
}

/** A visual viewport at least this much shorter than the tallest one seen is a keyboard. */
export const KEYBOARD_MIN_PX = 120;

function isEditable(el: Element | null): boolean {
  if (!(el instanceof HTMLElement) || el.inputMode === "none") return false;
  if (el instanceof HTMLTextAreaElement) return !el.readOnly && !el.disabled;
  if (el instanceof HTMLInputElement)
    return (
      !el.readOnly &&
      !el.disabled &&
      /^(text|search|email|url|tel|password|number)$/.test(el.type)
    );
  return el.isContentEditable === true;
}

export function trackKeyboard(
  win: Win = window,
  doc: Doc = document,
): () => void {
  if (!win.matchMedia("(any-pointer: coarse)").matches) return () => {};

  const vv = win.visualViewport;
  const root = doc.documentElement;
  let width = win.innerWidth;
  let tallest = win.innerHeight;
  let frame: number | undefined;
  let appHeight = "";
  let keyboard = false;

  const update = () => {
    frame = undefined;
    if (win.innerWidth !== width) {
      // Rotation or a window resize: the old height is meaningless.
      width = win.innerWidth;
      tallest = win.innerHeight;
    }
    const editable = isEditable(doc.activeElement);
    if (!editable) tallest = Math.max(tallest, win.innerHeight);

    const height = vv?.height ?? win.innerHeight;
    const useViewport = editable && (vv?.scale ?? 1) === 1;
    const overlay = useViewport && win.innerHeight - height >= KEYBOARD_MIN_PX;
    const nextKeyboard =
      overlay || (useViewport && tallest - win.innerHeight >= KEYBOARD_MIN_PX);
    const nextHeight = overlay ? `${Math.round(height)}px` : "";
    const scrollY = win.scrollY;

    if (appHeight !== nextHeight) {
      appHeight = nextHeight;
      if (appHeight) root.style.setProperty("--app-height", appHeight);
      else root.style.removeProperty("--app-height");
    }
    if (keyboard !== nextKeyboard) {
      keyboard = nextKeyboard;
      root.toggleAttribute("data-keyboard", keyboard);
    }
    // iOS can scroll the layout viewport to reveal the field, even after the resize.
    if (overlay && scrollY !== 0) win.scrollTo(0, 0);
  };
  const schedule = () => {
    // Read focus after focusout has finished and coalesce resize/scroll events.
    frame ??= win.requestAnimationFrame(update);
  };

  vv?.addEventListener("resize", schedule);
  vv?.addEventListener("scroll", schedule);
  win.addEventListener("resize", schedule);
  win.addEventListener("focusin", schedule);
  win.addEventListener("focusout", schedule);
  update();
  return () => {
    if (frame !== undefined) win.cancelAnimationFrame(frame);
    vv?.removeEventListener("resize", schedule);
    vv?.removeEventListener("scroll", schedule);
    win.removeEventListener("resize", schedule);
    win.removeEventListener("focusin", schedule);
    win.removeEventListener("focusout", schedule);
    root.style.removeProperty("--app-height");
    delete root.dataset.keyboard;
  };
}
