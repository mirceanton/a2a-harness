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
  visualViewport: VisualViewport | null;
  scrollTo(x: number, y: number): void;
  addEventListener(type: string, fn: () => void): void;
  removeEventListener(type: string, fn: () => void): void;
}

/** A visual viewport at least this much shorter than the tallest one seen is a keyboard. */
export const KEYBOARD_MIN_PX = 120;

export function isEditable(el: Element | null): boolean {
  if (!el) return false;
  if (el instanceof HTMLTextAreaElement) return true;
  if (el instanceof HTMLInputElement)
    return !["checkbox", "radio", "button", "submit", "range", "file"].includes(
      el.type,
    );
  return el instanceof HTMLElement && el.isContentEditable;
}

export function trackKeyboard(
  win: Win = window,
  doc: Doc = document,
): () => void {
  const vv = win.visualViewport;
  const root = doc.documentElement;
  let width = win.innerWidth;
  let tallest = Math.max(win.innerHeight, vv?.height ?? 0);

  const update = () => {
    if (win.innerWidth !== width) {
      // Rotation or a window resize: the old height is meaningless.
      width = win.innerWidth;
      tallest = 0;
    }
    const height = vv?.height ?? win.innerHeight;
    if (!isEditable(doc.activeElement)) tallest = Math.max(tallest, height);
    const keyboard =
      isEditable(doc.activeElement) && tallest - height >= KEYBOARD_MIN_PX;
    // Only override when the layout viewport did not already shrink (iOS).
    const overlay = keyboard && Math.abs(win.innerHeight - height) > 1;
    if (overlay) {
      root.style.setProperty("--app-height", `${Math.round(height)}px`);
      // iOS scrolls the layout viewport to reveal the field; the shell is fixed-height, undo it.
      win.scrollTo(0, 0);
    } else {
      root.style.removeProperty("--app-height");
    }
    if (keyboard) root.dataset.keyboard = "";
    else delete root.dataset.keyboard;
  };

  vv?.addEventListener("resize", update);
  win.addEventListener("resize", update);
  win.addEventListener("focusin", update);
  win.addEventListener("focusout", update);
  update();
  return () => {
    vv?.removeEventListener("resize", update);
    win.removeEventListener("resize", update);
    win.removeEventListener("focusin", update);
    win.removeEventListener("focusout", update);
    root.style.removeProperty("--app-height");
    delete root.dataset.keyboard;
  };
}
