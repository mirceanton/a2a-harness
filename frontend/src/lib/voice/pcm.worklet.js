const { AudioWorkletProcessor, registerProcessor } =
  /** @type {typeof globalThis & {
  AudioWorkletProcessor: new () => { port: MessagePort },
  registerProcessor: (name: string, processor: typeof PCMRecorder) => void,
}} */ (globalThis);

class PCMRecorder extends AudioWorkletProcessor {
  pcm = new Int16Array(1024);
  offset = 0;
  power = 0;

  /** @param {Float32Array[][]} inputs */
  process(inputs) {
    const channel = inputs[0]?.[0];
    if (!channel) return true;
    for (const sample of channel) {
      const value = Math.max(-1, Math.min(1, sample));
      this.pcm[this.offset++] = value * (value < 0 ? 32768 : 32767);
      this.power += value * value;
      if (this.offset === this.pcm.length) {
        this.port.postMessage(
          { pcm: this.pcm, rms: Math.sqrt(this.power / this.offset) },
          [this.pcm.buffer],
        );
        this.pcm = new Int16Array(1024);
        this.offset = 0;
        this.power = 0;
      }
    }
    // The output is left silent; the microphone is never played back.
    return true;
  }
}

registerProcessor("voice-pcm", PCMRecorder);
