const FOCUSABLE =
  'a[href],button:not([disabled]),input:not([disabled]):not([type="hidden"]),select:not([disabled]),textarea:not([disabled]),summary,[tabindex]:not([tabindex="-1"])';

/**
 * Keeps Tab inside `node` and, on destroy, returns focus to the element that had it before.
 * Escape handling stays with the owner. Use as `use:`-style action via `attach`.
 */
export function focusTrap(
  node: HTMLElement,
  previous: Element | null = document.activeElement,
): () => void {
  const focusables = () =>
    Array.from(node.querySelectorAll<HTMLElement>(FOCUSABLE)).filter(
      (el) => el.getClientRects().length > 0,
    );
  focusables()[0]?.focus();
  const onKey = (e: KeyboardEvent) => {
    if (e.key !== "Tab") return;
    const list = focusables();
    if (list.length === 0) return e.preventDefault();
    const first = list[0];
    const last = list[list.length - 1];
    const active = document.activeElement;
    if (e.shiftKey && (active === first || !node.contains(active))) {
      e.preventDefault();
      last.focus();
    } else if (!e.shiftKey && (active === last || !node.contains(active))) {
      e.preventDefault();
      first.focus();
    }
  };
  document.addEventListener("keydown", onKey);
  return () => {
    document.removeEventListener("keydown", onKey);
    if (previous instanceof HTMLElement && previous.isConnected)
      previous.focus();
  };
}
