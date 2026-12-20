"use strict";

class PCMStreamProcessor extends AudioWorkletProcessor {
  constructor(options) {
    super();
    const sr = options?.processorOptions?.sampleRate || sampleRate || 48000;
    this.frameSize = Math.max(256, Math.round(sr * 0.02)); // ~20ms per packet
    this.buffer = new Int16Array(this.frameSize);
    this.offset = 0;
    this.energy = 0;
  }

  process(inputs) {
    const channel = inputs[0]?.[0];
    if (!channel) return true;
    for (let i = 0; i < channel.length; i++) {
      let s = channel[i];
      if (s > 1) s = 1;
      else if (s < -1) s = -1;
      this.energy += s * s;
      this.buffer[this.offset++] = s < 0 ? Math.round(s * 32768) : Math.round(s * 32767);
      if (this.offset >= this.frameSize) {
        const rms = Math.sqrt(this.energy / this.frameSize);
        const out = this.buffer;
        this.buffer = new Int16Array(this.frameSize);
        this.offset = 0;
        this.energy = 0;
        this.port.postMessage({ pcm: out.buffer, rms }, [out.buffer]);
      }
    }
    return true;
  }
}

registerProcessor("pcm-stream-processor", PCMStreamProcessor);
