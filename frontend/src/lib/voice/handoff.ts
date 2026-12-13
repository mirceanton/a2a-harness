import type { Capture } from "./audio";

// The home composer transcribes the first turn, then opens a chat. Transfer
// the transcript and the audio resource that was unlocked by the original tap.
const pending = new Map<
  string,
  { capture: Capture; text: string; timeout: ReturnType<typeof setTimeout> }
>();

export function offerCapture(id: string, capture: Capture, text: string) {
  discardCapture(id);
  pending.set(id, {
    capture,
    text,
    timeout: setTimeout(() => discardCapture(id), 20_000),
  });
}

export function claimCapture(id: string) {
  const entry = pending.get(id);
  if (!entry) return;
  pending.delete(id);
  clearTimeout(entry.timeout);
  return entry;
}

export function discardCapture(id: string) {
  claimCapture(id)?.capture.close();
}
