import { describe, expect, it } from "vitest";
import { SilenceDetector, wav } from "./audio";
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
