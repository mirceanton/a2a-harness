import type { Target } from "#lib/gen/harness/v1/common_pb.ts";

/**
 * Carries the pending first message from the home page to the ChatView so the
 * transition to the chat feels immediate: the chat is created and the URL
 * changes right away, and ChatView sends the first message in the background
 * while showing it as pending.
 */
export interface PendingSend {
  text: string;
  target: Target;
  attachments: File[];
}

let _draft: PendingSend | undefined = $state();

/** Store a message the ChatView should send as soon as it loads. */
export function setDraft(d: PendingSend): void {
  _draft = d;
}

/** Consume the stored draft; returns undefined if none was set. */
export function takeDraft(): PendingSend | undefined {
  const d = _draft;
  _draft = undefined;
  return d;
}
