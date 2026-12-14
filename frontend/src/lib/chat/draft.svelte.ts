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

/** Returned by recoverDraft — signals whether attachments were lost. */
export interface RecoveredDraft {
  draft: PendingSend;
  /** True when the draft came from sessionStorage; File objects can't be
   * serialised, so attachments are empty in that case. */
  lostAttachments: boolean;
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
 * Recover a draft, preferring module state (in-memory SPA navigation),
 * falling back to sessionStorage (page refresh).  A draft recovered from
 * sessionStorage has {@link RecoveredDraft.lostAttachments} = true because
 * File objects cannot be serialised — the caller must warn the user.
 */
export function recoverDraft(): RecoveredDraft | undefined {
  const fromModule = takeDraft();
  if (fromModule) return { draft: fromModule, lostAttachments: false };
  try {
    const raw = sessionStorage.getItem(STORAGE_KEY);
    if (!raw) return undefined;
    const stored = JSON.parse(raw) as { text: string; target: Target };
    sessionStorage.removeItem(STORAGE_KEY);
    return {
      draft: {
        text: stored.text,
        target: stored.target,
        attachments: [],
      },
      lostAttachments: true,
    };
  } catch {
    return undefined;
  }
}
