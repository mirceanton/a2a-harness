import { describe, expect, it, vi } from "vitest";
import {
  captureFromGesture,
  openRecorder,
  SilenceDetector,
  SILENT_MIC_MESSAGE,
  wav,
  type Capture,
} from "./audio";
import type { VoiceCapabilities } from "./api";
import { speechChunks } from "./playback";

describe("voice audio", () => {
  it("encodes the actual mono sample count and rate in a PCM WAV", async () => {
    const blob = wav(
      [Int16Array.of(-32768, 0), Int16Array.of(32767)],
      3,
      48000,
    );
    const bytes = await new Promise<ArrayBuffer>((resolve, reject) => {
      const reader = new FileReader();
      reader.onload = () => resolve(reader.result as ArrayBuffer);
      reader.onerror = reject;
      reader.readAsArrayBuffer(blob);
    });
    const view = new DataView(bytes);
    expect(blob.type).toBe("audio/wav");
    expect(view.getUint32(0)).toBe(0x52494646);
    expect(view.getUint32(4, true)).toBe(bytes.byteLength - 8);
    expect(view.getUint16(20, true)).toBe(1);
    expect(view.getUint16(22, true)).toBe(1);
    expect(view.getUint32(24, true)).toBe(48000);
    expect(view.getUint32(40, true)).toBe(6);
    expect([44, 46, 48].map((offset) => view.getInt16(offset, true))).toEqual([
      -32768, 0, 32767,
    ]);
  });

  it("round-trips a sine wave through the WAV header and samples", async () => {
    const rate = 48_000;
    const samples = new Int16Array(rate / 10);
    for (let i = 0; i < samples.length; i++) {
      const v = 0.6 * Math.sin((i * 2 * Math.PI * 440) / rate);
      samples[i] = Math.trunc(v * (v < 0 ? 32768 : 32767));
    }
    const blob = wav(
      [samples.subarray(0, 1024), samples.subarray(1024)],
      samples.length,
      rate,
    );
    const bytes = await blob.arrayBuffer();
    const view = new DataView(bytes);
    expect(view.getUint32(0)).toBe(0x52494646); // RIFF
    expect(view.getUint32(4, true)).toBe(bytes.byteLength - 8);
    expect(view.getUint32(8)).toBe(0x57415645); // WAVE
    expect(view.getUint32(12)).toBe(0x666d7420); // fmt
    expect(view.getUint32(16, true)).toBe(16);
    expect(view.getUint16(20, true)).toBe(1); // PCM
    expect(view.getUint16(22, true)).toBe(1); // mono
    expect(view.getUint32(24, true)).toBe(rate);
    expect(view.getUint32(28, true)).toBe(rate * 2); // byte rate
    expect(view.getUint16(32, true)).toBe(2); // block align
    expect(view.getUint16(34, true)).toBe(16); // bits per sample
    expect(view.getUint32(36)).toBe(0x64617461); // data
    expect(view.getUint32(40, true)).toBe(samples.length * 2);
    let energy = 0;
    for (let i = 0; i < samples.length; i++) {
      const sample = view.getInt16(44 + i * 2, true);
      expect(sample).toBe(samples[i]);
      energy += sample * sample;
    }
    expect(Math.sqrt(energy / samples.length) / 32768).toBeGreaterThan(0.3);
  });

  it("ignores brief noise and finishes after speech followed by silence", () => {
    const vad = new SilenceDetector();
    expect(vad.feed(0.06, 40)).toBe(false);
    expect(vad.feed(0.001, 1000)).toBe(false);
    expect(vad.heardSpeech).toBe(false);
    expect(vad.feed(0.06, 200)).toBe(false);
    expect(vad.heardSpeech).toBe(true);
    expect(vad.feed(0.001, 800)).toBe(false);
    expect(vad.feed(0.001, 100)).toBe(true);
  });

  it("times out without treating silence as speech", () => {
    const vad = new SilenceDetector();
    expect(vad.feed(0, 19900)).toBe(false);
    expect(vad.feed(0, 100)).toBe(true);
    expect(vad.heardSpeech).toBe(false);
  });

  it("splits long replies without breaking surrogate pairs", () => {
    const text = "a".repeat(1499) + "🙂" + "b".repeat(1500);
    const chunks = [...speechChunks(text)];
    expect(chunks[1].startsWith("🙂")).toBe(true);
    expect(chunks.join("")).toBe(text);
    expect(chunks.every((chunk) => chunk.length <= 1500)).toBe(true);
  });
});

/** The pieces of AudioContext that unlockAudio() touches inside the tap. */
class GestureContext {
  sampleRate = 48_000;
  destination = {};
  createBufferSource() {
    return {
      buffer: null as unknown,
      onended: null as (() => void) | null,
      connect() {},
      disconnect() {},
      start() {},
    };
  }
  createBuffer(_channels: number, length: number) {
    return { length };
  }
  resume() {
    return Promise.resolve();
  }
  close() {
    return Promise.resolve();
  }
}

function stubMicrophone(
  getUserMedia: (constraints?: MediaStreamConstraints) => Promise<unknown>,
) {
  vi.stubGlobal("AudioContext", GestureContext);
  vi.stubGlobal("AudioWorkletNode", class {});
  Object.defineProperty(navigator, "mediaDevices", {
    value: { getUserMedia },
    configurable: true,
  });
  return () => {
    vi.unstubAllGlobals();
    Reflect.deleteProperty(navigator, "mediaDevices");
  };
}

describe("microphone permissions", () => {
  it("turns a denied permission into actionable guidance", async () => {
    const restore = stubMicrophone(async () => {
      throw new DOMException("Permission denied", "NotAllowedError");
    });
    try {
      const capture = captureFromGesture();
      await expect(capture.stream).rejects.toThrow(
        "Microphone access was denied. Allow microphone access in browser or device settings, then try again.",
      );
      capture.close();
    } finally {
      restore();
    }
  });

  it("stops a microphone granted only after Stop was tapped", async () => {
    let grant!: (stream: unknown) => void;
    const restore = stubMicrophone(
      () => new Promise((resolve) => (grant = resolve)),
    );
    try {
      const capture = captureFromGesture();
      capture.close();
      const track = { enabled: true, stop: vi.fn() };
      grant({ getTracks: () => [track] });
      await expect(capture.stream).rejects.toMatchObject({
        name: "AbortError",
      });
      expect(track.stop).toHaveBeenCalledOnce();
      expect(track.enabled).toBe(false);
    } finally {
      restore();
    }
  });

  it("requests raw audio: no echo cancellation, noise suppression or auto gain", async () => {
    let constraints: MediaStreamConstraints | undefined;
    const restore = stubMicrophone(async (c) => {
      constraints = c;
      throw new DOMException("Permission denied", "NotAllowedError");
    });
    try {
      const capture = captureFromGesture();
      await expect(capture.stream).rejects.toThrow();
      capture.close();
      expect(constraints?.audio).toMatchObject({
        channelCount: 1,
        echoCancellation: false,
        noiseSuppression: false,
        autoGainControl: false,
      });
    } finally {
      restore();
    }
  });
});

describe("pcm worklet", () => {
  /** Load pcm.worklet.js against stub worklet globals and capture its messages. */
  async function loadWorklet() {
    vi.resetModules();
    const messages: { pcm: Int16Array; rms: number }[] = [];
    class Base {
      port = {
        postMessage(msg: { pcm: Int16Array; rms: number }) {
          messages.push(msg);
        },
      };
    }
    let Registered: new () => {
      process: (inputs: Float32Array[][]) => boolean;
    } = class {
      process() {
        return true;
      }
    };
    vi.stubGlobal("AudioWorkletProcessor", Base);
    vi.stubGlobal(
      "registerProcessor",
      (_name: string, ctor: typeof Registered) => {
        Registered = ctor;
      },
    );
    // @ts-expect-error Worklet script registers processors on globals; it has no exports.
    await import("./pcm.worklet.js");
    vi.unstubAllGlobals();
    return { processor: new Registered(), messages };
  }

  it("converts float samples to int16 with the right scale and RMS", async () => {
    const { processor, messages } = await loadWorklet();
    const channel = new Float32Array(1024);
    for (let i = 0; i < channel.length; i++)
      channel[i] = 0.5 * Math.sin((i * 2 * Math.PI * 440) / 48_000);
    expect(processor.process([[channel]])).toBe(true);
    expect(messages).toHaveLength(1);
    const { pcm, rms } = messages[0];
    for (let i = 0; i < channel.length; i++) {
      const v = channel[i];
      // || 0: Int16Array has no signed zero, Math.trunc can produce -0.
      expect(pcm[i]).toBe(Math.trunc(v * (v < 0 ? 32768 : 32767)) || 0);
    }
    expect(rms).toBeCloseTo(0.5 / Math.SQRT2, 2);
  });

  it("clamps out-of-range samples instead of wrapping", async () => {
    const { processor, messages } = await loadWorklet();
    const channel = new Float32Array(1024);
    channel.set([2, -2, 1, -1]);
    processor.process([[channel]]);
    expect([...messages[0].pcm.subarray(0, 5)]).toEqual([
      32767, -32768, 32767, -32768, 0,
    ]);
  });

  it("reports digital silence as zero RMS so the recorder can reject it", async () => {
    const { processor, messages } = await loadWorklet();
    processor.process([[new Float32Array(1024)]]);
    expect(messages[0].rms).toBe(0);
    expect(messages[0].pcm.every((sample) => sample === 0)).toBe(true);
  });

  it("accumulates 128-frame render quanta into 1024-sample messages", async () => {
    const { processor, messages } = await loadWorklet();
    for (let i = 0; i < 8; i++)
      processor.process([[new Float32Array(128).fill(0.1)]]);
    expect(messages).toHaveLength(1);
    expect(messages[0].pcm.length).toBe(1024);
  });
});

describe("silent recordings", () => {
  /** The pieces of the graph record() touches, with a hand-driven worklet port. */
  function stubRecorder() {
    let port: {
      onmessage:
        ((e: { data: { pcm: Int16Array; rms: number } }) => void) | null;
      close: () => void;
    };
    class Node {
      port = {
        onmessage: null as
          ((e: { data: { pcm: Int16Array; rms: number } }) => void) | null,
        close() {},
      };
      connect() {
        return this;
      }
      disconnect() {}
      constructor() {
        port = this.port;
      }
    }
    vi.stubGlobal("AudioWorkletNode", Node);
    const track = {
      readyState: "live",
      enabled: false,
      addEventListener() {},
      removeEventListener() {},
      stop() {},
    };
    const source = { connect: (node: unknown) => node, disconnect() {} };
    const context = {
      sampleRate: 48_000,
      destination: {},
      audioWorklet: { addModule: async () => {} },
      createMediaStreamSource: () => source,
      addEventListener() {},
      removeEventListener() {},
    };
    const capture = {
      context,
      stream: Promise.resolve({ getAudioTracks: () => [track] }),
      close() {},
    };
    const caps = {
      maxRecordSeconds: 60,
      maxUploadBytes: 12 << 20,
    } as VoiceCapabilities;
    return {
      capture: capture as unknown as Capture,
      caps,
      track,
      port: () => port,
    };
  }

  it("rejects a silent recording with guidance instead of uploading it", async () => {
    const { capture, caps, track, port } = stubRecorder();
    try {
      const record = await openRecorder(capture, new AbortController().signal);
      const recording = record(caps, false);
      expect(track.enabled).toBe(true);
      port().onmessage!({ data: { pcm: new Int16Array(1024), rms: 0 } });
      recording.finish();
      await expect(recording.result).rejects.toThrow(SILENT_MIC_MESSAGE);
      expect(track.enabled).toBe(false);
    } finally {
      vi.unstubAllGlobals();
    }
  });

  it("keeps a quiet signal just above the threshold even after silent blocks", async () => {
    const { capture, caps, port } = stubRecorder();
    try {
      const record = await openRecorder(capture, new AbortController().signal);
      const recording = record(caps, false);
      const pcm = new Int16Array(1024).fill(33);
      port().onmessage!({ data: { pcm, rms: 33 / 32768 } });
      const silence = new Int16Array(1024);
      for (let i = 0; i < 10; i++)
        port().onmessage!({ data: { pcm: silence, rms: 0 } });
      recording.finish();
      const blob = await recording.result;
      expect(blob?.type).toBe("audio/wav");
      expect(blob?.size).toBe(44 + 11 * 1024 * 2);
    } finally {
      vi.unstubAllGlobals();
    }
  });
});
