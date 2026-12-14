import type { Target } from "#lib/gen/harness/v1/common_pb.ts";

/**
 * Carries the pending first message from the home page through the /chat/new
 * trampoline to the ChatView so the transition is truly immediate: the home
 * page navigates to /chat/new before any network work, the trampoline page
 * creates the chat, and ChatView sends the first message in the background
 * while showing it as pending.
 */
export interface PendingSend {
  text: string;
  target: Target;
  attachments: File[];
}

const STORAGE_KEY = "a2a-harness:draft";

let _draft: PendingSend | undefined = $state();

/** Store a message the /chat/new trampoline and ChatView should use. */
export function setDraft(d: PendingSend): void {
  _draft = d;
  try {
    sessionStorage.setItem(
      STORAGE_KEY,
      JSON.stringify({ text: d.text, target: d.target }),
    );
  } catch {
    /* quota exceeded or unavailable — draft survives in module state only */
  }
}

/** Consume the stored draft; returns undefined if none was set. */
export function takeDraft(): PendingSend | undefined {
  const d = _draft;
  if (!d) return undefined;
  _draft = undefined;
  try {
    sessionStorage.removeItem(STORAGE_KEY);
  } catch {
    /* ignore */
  }
  return d;
}

/**
 * Recover a draft from sessionStorage after a page refresh.  File objects
 * cannot be serialised, so attachments are lost across a refresh.
 */
export function recoverDraft(): PendingSend | undefined {
  if (_draft) return takeDraft();
  try {
    const raw = sessionStorage.getItem(STORAGE_KEY);
    if (!raw) return undefined;
    const stored = JSON.parse(raw) as { text: string; target: Target };
    sessionStorage.removeItem(STORAGE_KEY);
    return { text: stored.text, target: stored.target, attachments: [] };
  } catch {
    return undefined;
  }
}
