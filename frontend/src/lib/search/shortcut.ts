/** Label for the search shortcut on this platform: "⌘K" on Apple, "Ctrl K" elsewhere. */
export const searchShortcut =
  typeof navigator !== "undefined" && /Mac|iPhone|iPad/.test(navigator.platform)
    ? "⌘K"
    : "Ctrl K";
