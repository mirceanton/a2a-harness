import { describe, expect, it, vi } from "vitest";
import { captureFromGesture, SilenceDetector, wav } from "./audio";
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

function stubMicrophone(getUserMedia: () => Promise<unknown>) {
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
});
