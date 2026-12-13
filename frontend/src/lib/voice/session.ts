import { transcribe, voicePreferences, type VoiceCapabilities } from "./api";
import { openRecorder, type Capture } from "./audio";
import { playSpeech } from "./playback";

export type VoicePhase =
  | "idle"
  | "opening"
  | "opening-chat"
  | "recording"
  | "listening"
  | "transcribing"
  | "waiting"
  | "speaking";

type Options = {
  caps: VoiceCapabilities;
  capture: Capture;
} & (
  | { kind: "dictation"; insert: (text: string) => void }
  | {
      kind: "voice";
      send: (text: string, signal: AbortSignal) => Promise<string>;
      firstText?: string;
    }
  | {
      kind: "new-chat";
      create: (signal: AbortSignal) => Promise<string>;
      open: (id: string, capture: Capture, text: string) => Promise<void>;
    }
);

const browser = { openRecorder, transcribe, voicePreferences, playSpeech };

export class VoiceSession {
  private active?: AbortController;
  private finish?: () => void;

  constructor(
    private update: (phase: VoicePhase, error?: string) => void,
    private deps = browser,
  ) {}

  async start(options: Options) {
    this.stop();
    const active = new AbortController();
    const { signal } = active;
    this.active = active;
    const { capture, caps, kind } = options;
    const close = () => capture.close();
    signal.addEventListener("abort", close, { once: true });
    this.update("opening");
    let transferred = false;
    let error: string | undefined;
    try {
      const [record, prefs] = await Promise.all([
        this.deps.openRecorder(capture, signal),
        this.deps.voicePreferences(caps, signal),
      ]);
      signal.throwIfAborted();
      let text = kind === "voice" ? (options.firstText ?? "") : "";
      do {
        if (!text) {
          const automatic = kind !== "dictation";
          const recording = record(caps, automatic);
          this.finish = recording.finish;
          this.update(automatic ? "listening" : "recording");
          const audio = await recording.result;
          signal.throwIfAborted();
          this.finish = undefined;
          if (!audio)
            throw new Error(
              automatic
                ? "No speech detected. Tap Voice mode to listen again."
                : "No audio recorded. Tap Dictate to try again.",
            );
          this.update("transcribing");
          text = await this.deps.transcribe(audio, prefs.language, signal);
          signal.throwIfAborted();
        }
        if (kind === "dictation") {
          if (!text)
            throw new Error("No speech detected. Tap Dictate to try again.");
          options.insert(text);
          return;
        }
        if (!text) continue;
        if (kind === "new-chat") {
          this.update("opening-chat");
          const id = await options.create(signal);
          signal.throwIfAborted();
          signal.removeEventListener("abort", close);
          // The destination owns the capture once navigation begins. The old
          // composer is destroyed before the new one can claim it.
          this.active = undefined;
          this.update("idle");
          await options.open(id, capture, text);
          transferred = true;
          return;
        }
        this.update("waiting");
        const reply = await options.send(text, signal);
        signal.throwIfAborted();
        if (prefs.readAloud && reply) {
          this.update("speaking");
          await this.deps.playSpeech(
            capture.context,
            reply,
            prefs.voice,
            signal,
          );
        }
        text = "";
      } while (!signal.aborted);
    } catch (err) {
      if (!signal.aborted)
        error =
          err instanceof Error ? err.message : "Voice could not continue.";
      if (!this.active && error) this.update("idle", error);
    } finally {
      if (!transferred) capture.close();
      if (this.active === active) {
        this.active = undefined;
        this.finish = undefined;
        this.update("idle", error);
      }
    }
  }

  finishRecording() {
    this.finish?.();
  }

  stop() {
    if (!this.active) return;
    this.active.abort();
    this.active = undefined;
    this.finish = undefined;
    this.update("idle");
  }
}
