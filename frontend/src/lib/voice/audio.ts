import type { VoiceCapabilities } from "./api";
import workletURL from "./pcm.worklet.js?url&no-inline";

export const RECORDING_UNSUPPORTED =
  "Microphone recording requires a supported browser and a secure connection (HTTPS).";

export function recordingSupported() {
  return (
    typeof AudioContext !== "undefined" &&
    typeof AudioWorkletNode !== "undefined" &&
    !!navigator.mediaDevices?.getUserMedia
  );
}

/** Call synchronously during the tap. WebKit gates the context's first start/resume. */
export function unlockAudio(): AudioContext {
  if (typeof AudioContext === "undefined")
    throw new Error("Audio playback is not supported in this browser.");
  const context = new AudioContext();
  const silent = context.createBufferSource();
  silent.buffer = context.createBuffer(1, 1, context.sampleRate);
  silent.connect(context.destination);
  silent.onended = () => silent.disconnect();
  silent.start();
  void context.resume().catch(() => {
    // The actual recording/playback checks the state and can report failure.
  });
  return context;
}

export type Capture = {
  context: AudioContext;
  stream: Promise<MediaStream>;
  close: () => void;
};

/** Below this peak RMS (−60 dBFS) a recording is digital silence, not quiet speech. */
export const SILENT_RECORDING_RMS = 0.001;
export const SILENT_MIC_MESSAGE =
  "The microphone recorded silence. Check the input device and input volume in your system settings, then try again.";

/** Request the microphone in the initiating tap too (including standalone iOS). */
export function captureFromGesture(): Capture {
  if (!recordingSupported()) throw new Error(RECORDING_UNSUPPORTED);
  const context = unlockAudio();
  let closed = false;
  let mic: MediaStream | undefined;
  const stream = navigator.mediaDevices
    .getUserMedia({
      audio: {
        channelCount: 1,
        // Raw capture. Recording never overlaps playback (dictation is tap-to-stop,
        // voice mode listens only after the reply finishes), so echo cancellation has
        // nothing to cancel — while Chrome's processing chain (AEC + noise suppression
        // + auto gain) can deliver a silent stream from real microphones on macOS even
        // though fake/test devices keep working. Unprocessed audio is also what STT wants.
        echoCancellation: false,
        noiseSuppression: false,
        autoGainControl: false,
      },
    })
    .then((incoming) => {
      mic = incoming;
      for (const track of incoming.getTracks()) {
        track.enabled = false;
        if (closed) track.stop();
      }
      if (closed) throw new DOMException("Recording stopped", "AbortError");
      return incoming;
    })
    .catch((err: DOMException) => {
      switch (err.name) {
        case "NotAllowedError":
        case "SecurityError":
          throw new Error(
            "Microphone access was denied. Allow microphone access in browser or device settings, then try again.",
          );
        case "NotFoundError":
          throw new Error("No microphone was found.");
        case "NotReadableError":
          throw new Error(
            "The microphone is unavailable. Check whether another app is using it.",
          );
        default:
          throw err;
      }
    });
  // The permission prompt can resolve after navigation or a Stop tap.
  void stream.catch(() => {});
  return {
    context,
    stream,
    close() {
      if (closed) return;
      closed = true;
      mic?.getTracks().forEach((track) => track.stop());
      void context.close().catch(() => {});
    },
  };
}

export function wav(chunks: Int16Array[], frames: number, rate: number) {
  const buffer = new ArrayBuffer(44 + frames * 2);
  const header = new DataView(buffer);
  header.setUint32(0, 0x52494646); // RIFF
  header.setUint32(4, buffer.byteLength - 8, true);
  header.setUint32(8, 0x57415645); // WAVE
  header.setUint32(12, 0x666d7420); // fmt
  header.setUint32(16, 16, true);
  header.setUint16(20, 1, true); // PCM
  header.setUint16(22, 1, true); // mono
  header.setUint32(24, rate, true);
  header.setUint32(28, rate * 2, true);
  header.setUint16(32, 2, true);
  header.setUint16(34, 16, true);
  header.setUint32(36, 0x64617461); // data
  header.setUint32(40, frames * 2, true);
  let offset = 44;
  for (const chunk of chunks) {
    for (const sample of chunk) {
      header.setInt16(offset, sample, true);
      offset += 2;
    }
  }
  return new Blob([buffer], { type: "audio/wav" });
}

/** Ignore transient noise; only submit after speech followed by silence. */
export class SilenceDetector {
  private voicedMs = 0;
  private quietMs = 0;
  private elapsedMs = 0;
  heardSpeech = false;

  feed(rms: number, ms: number) {
    this.elapsedMs += ms;
    if (rms >= 0.012) {
      this.voicedMs += ms;
      this.quietMs = 0;
      if (this.voicedMs >= 160) this.heardSpeech = true;
    } else {
      this.quietMs += ms;
      if (this.quietMs > 80) this.voicedMs = 0;
    }
    return this.heardSpeech ? this.quietMs >= 900 : this.elapsedMs >= 20_000;
  }
}

export async function openRecorder(capture: Capture, signal: AbortSignal) {
  const stream = await capture.stream;
  signal.throwIfAborted();
  const { context } = capture;
  await context.audioWorklet.addModule(workletURL);
  signal.throwIfAborted();
  return (caps: VoiceCapabilities, automatic: boolean) =>
    record(context, stream, caps, automatic, signal);
}

function record(
  context: AudioContext,
  stream: MediaStream,
  caps: VoiceCapabilities,
  automatic: boolean,
  signal: AbortSignal,
) {
  signal.throwIfAborted();
  const rate = context.sampleRate;
  const track = stream.getAudioTracks()[0];
  if (!track || track.readyState !== "live")
    throw new Error("The microphone was disconnected.");
  if (rate < 8_000 || rate > 96_000)
    throw new Error("The microphone sample rate is unsupported.");
  const maxFrames = Math.min(
    rate * caps.maxRecordSeconds,
    Math.floor((caps.maxUploadBytes - 44) / 2),
  );
  const source = context.createMediaStreamSource(stream);
  const node = new AudioWorkletNode(context, "voice-pcm", { channelCount: 1 });
  const vad = new SilenceDetector();
  const chunks: Int16Array[] = [];
  let frames = 0;
  let peakRms = 0;
  let finish = () => {};
  const result = new Promise<Blob | null>((resolve, reject) => {
    function end(error?: Error) {
      clearTimeout(timer);
      clearTimeout(startTimer);
      signal.removeEventListener("abort", abort);
      track.removeEventListener("ended", disconnected);
      context.removeEventListener("statechange", interrupted);
      node.port.onmessage = null;
      node.port.close();
      source.disconnect();
      node.disconnect();
      track.enabled = false;
      if (error) reject(error);
      else if (frames && peakRms < SILENT_RECORDING_RMS)
        reject(new Error(SILENT_MIC_MESSAGE));
      else
        resolve(
          frames && (!automatic || vad.heardSpeech)
            ? wav(chunks, frames, rate)
            : null,
        );
    }
    const abort = () => end(signal.reason);
    const disconnected = () =>
      end(new Error("The microphone was disconnected."));
    const interrupted = () => {
      if (context.state !== "running")
        end(new Error("Microphone audio was interrupted. Tap to start again."));
    };
    const timer = setTimeout(() => end(), (maxFrames / rate) * 1000 + 1_000);
    const startTimer = setTimeout(() => {
      end(new Error("No audio arrived from the microphone. Tap to try again."));
    }, 3_000);
    finish = () => end();
    signal.addEventListener("abort", abort, { once: true });
    track.addEventListener("ended", disconnected, { once: true });
    context.addEventListener("statechange", interrupted);
    node.port.onmessage = ({
      data,
    }: MessageEvent<{ pcm: Int16Array; rms: number }>) => {
      clearTimeout(startTimer);
      const pcm = data.pcm.subarray(0, maxFrames - frames);
      chunks.push(pcm);
      frames += pcm.length;
      peakRms = Math.max(peakRms, data.rms);
      const silence =
        automatic && vad.feed(data.rms, (pcm.length * 1000) / rate);
      if (silence || frames >= maxFrames) end();
    };
    track.enabled = true;
    source.connect(node).connect(context.destination);
  });
  return { result, finish };
}
