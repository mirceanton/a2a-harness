export function isIOS(): boolean {
  return (
    /iPad|iPhone|iPod/.test(navigator.userAgent) ||
    (navigator.platform === "MacIntel" && navigator.maxTouchPoints > 1)
  );
}

export function isStandalone(): boolean {
  return (
    window.matchMedia?.("(display-mode: standalone)").matches ||
    ("standalone" in navigator && navigator.standalone === true)
  );
}

export const IOS_PUSH_HINT =
  "To receive Web Push on iPhone or iPad, tap Share in Safari, then Add to Home Screen. Open Harness from its Home Screen icon.";
