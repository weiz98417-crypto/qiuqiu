export function blobToDataURL(blob: Blob): Promise<string> {
  return new Promise((resolve, reject) => {
    const reader = new FileReader();
    reader.onerror = () => reject(reader.error || new Error('读取录音失败'));
    reader.onload = () => resolve(String(reader.result || ''));
    reader.readAsDataURL(blob);
  });
}

export function pcmToWAV(chunks: Float32Array[], sampleRate: number): Blob {
  const sampleCount = chunks.reduce((total, chunk) => total + chunk.length, 0);
  const buffer = new ArrayBuffer(44 + sampleCount * 2);
  const view = new DataView(buffer);
  const writeText = (offset: number, text: string) =>
    [...text].forEach((character, index) => view.setUint8(offset + index, character.charCodeAt(0)));
  writeText(0, 'RIFF');
  view.setUint32(4, 36 + sampleCount * 2, true);
  writeText(8, 'WAVE');
  writeText(12, 'fmt ');
  view.setUint32(16, 16, true);
  view.setUint16(20, 1, true);
  view.setUint16(22, 1, true);
  view.setUint32(24, sampleRate, true);
  view.setUint32(28, sampleRate * 2, true);
  view.setUint16(32, 2, true);
  view.setUint16(34, 16, true);
  writeText(36, 'data');
  view.setUint32(40, sampleCount * 2, true);
  let offset = 44;
  chunks.forEach((chunk) => {
    chunk.forEach((sample) => {
      const normalized = Math.max(-1, Math.min(1, sample));
      view.setInt16(offset, normalized < 0 ? normalized * 32768 : normalized * 32767, true);
      offset += 2;
    });
  });
  return new Blob([buffer], { type: 'audio/wav' });
}

export function resamplePCM(chunks: Float32Array[], sourceRate: number, targetRate = 16000): Float32Array {
  const sampleCount = chunks.reduce((total, chunk) => total + chunk.length, 0);
  const source = new Float32Array(sampleCount);
  let sourceOffset = 0;
  chunks.forEach((chunk) => {
    source.set(chunk, sourceOffset);
    sourceOffset += chunk.length;
  });
  if (sourceRate === targetRate) return source;
  const target = new Float32Array(Math.max(1, Math.round((source.length * targetRate) / sourceRate)));
  const ratio = sourceRate / targetRate;
  for (let index = 0; index < target.length; index++) {
    const start = Math.floor(index * ratio);
    const end = Math.min(source.length, Math.max(start + 1, Math.floor((index + 1) * ratio)));
    let total = 0;
    for (let sourceIndex = start; sourceIndex < end; sourceIndex++) total += source[sourceIndex];
    target[index] = total / Math.max(1, end - start);
  }
  return target;
}

export function audioMetrics(chunks: Float32Array[], sampleRate: number): { durationSeconds: number; rms: number } {
  let sampleCount = 0;
  let sumSquares = 0;
  for (const chunk of chunks) {
    sampleCount += chunk.length;
    for (const sample of chunk) sumSquares += sample * sample;
  }
  return {
    durationSeconds: sampleCount / Math.max(1, Number(sampleRate || 1)),
    rms: sampleCount ? Math.sqrt(sumSquares / sampleCount) : 0,
  };
}
