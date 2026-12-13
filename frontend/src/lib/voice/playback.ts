import { speech } from "./api";
import { unlockAudio } from "./audio";

/** Call from the click handler, even if the voice still has to be loaded. */
export async function playFromGesture(
  text: string,
  voice: string | (() => Promise<string>),
  signal: AbortSignal,
  onPlaying?: () => void,
) {
  const context = unlockAudio();
  try {
    const selected = typeof voice === "string" ? voice : await voice();
    await playSpeech(context, text, selected, signal, onPlaying);
  } finally {
    void context.close().catch(() => {});
  }
}

/** Bound each synthesis request and prefer breaking on whitespace. */
export function* speechChunks(text: string) {
  let remaining = text.trim();
  while (remaining.length > 1500) {
    const space = remaining.lastIndexOf(" ", 1500);
    let end = space > 750 ? space : 1500;
    const next = remaining.charCodeAt(end);
    if (next >= 0xdc00 && next <= 0xdfff) end--;
    yield remaining.slice(0, end);
    remaining = remaining.slice(end).trimStart();
  }
  if (remaining) yield remaining;
}

export async function playSpeech(
  context: AudioContext,
  text: string,
  voice: string,
  signal: AbortSignal,
  onPlaying?: () => void,
) {
  for (const chunk of speechChunks(text)) {
    signal.throwIfAborted();
    const bytes = await speech(chunk, voice, signal);
    const buffer = await context.decodeAudioData(bytes);
    signal.throwIfAborted();
    if (context.state !== "running")
      throw new Error(
        "Audio playback was interrupted. Tap Read aloud to try again.",
      );
    await new Promise<void>((resolve, reject) => {
      const source = context.createBufferSource();
      source.buffer = buffer;
      function cleanup() {
        signal.removeEventListener("abort", abort);
        context.removeEventListener("statechange", interrupted);
        source.onended = null;
        source.disconnect();
      }
      function abort() {
        cleanup();
        source.stop();
        reject(signal.reason);
      }
      function interrupted() {
        if (context.state === "running") return;
        cleanup();
        source.stop();
        reject(
          new Error(
            "Audio playback was interrupted. Tap Read aloud to try again.",
          ),
        );
      }
      source.onended = () => {
        cleanup();
        resolve();
      };
      source.connect(context.destination);
      source.start();
      signal.addEventListener("abort", abort, { once: true });
      context.addEventListener("statechange", interrupted);
      onPlaying?.();
    });
  }
}
