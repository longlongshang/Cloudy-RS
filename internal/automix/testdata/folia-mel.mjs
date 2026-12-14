// The log-mel spectrogram as Folia makes it for Beat This!, the reference
// TestMelMatchesFolia checks the Go one against. Copied, with the types
// taken out, from chthollyphile/folia-major (AGPL-3.0):
// src/services/analysis/beatThis.ts (hzToMel, melToHz, buildFilterbank,
// melSpectrogram) and src/services/automix/signalAnalysis.ts (fft).
//
//   node folia-mel.mjs IN.f32 OUT.f32
import { readFileSync, writeFileSync } from 'node:fs';

const BEAT_THIS_SAMPLE_RATE = 22050;
const N_FFT = 1024;
const HOP = 441;
const N_MELS = 128;
const F_MIN = 30;
const F_MAX = 11000;
const LOG_MULTIPLIER = 1000;
const AMIN = 1e-10;

const hzToMel = (hz) => {
    const fSp = 200 / 3;
    if (hz < 1000) return hz / fSp;
    return 1000 / fSp + Math.log(hz / 1000) / (Math.log(6.4) / 27);
};

const melToHz = (mel) => {
    const fSp = 200 / 3;
    const minLogMel = 1000 / fSp;
    if (mel < minLogMel) return fSp * mel;
    return 1000 * Math.exp((Math.log(6.4) / 27) * (mel - minLogMel));
};

const buildFilterbank = () => {
    const bins = N_FFT / 2 + 1;
    const melMin = hzToMel(F_MIN);
    const melMax = hzToMel(F_MAX);
    const corners = Array.from({ length: N_MELS + 2 }, (_, index) =>
        melToHz(melMin + ((melMax - melMin) * index) / (N_MELS + 1)));
    return Array.from({ length: N_MELS }, (_, band) => {
        const row = new Float64Array(bins);
        const [left, centre, right] = [corners[band], corners[band + 1], corners[band + 2]];
        for (let bin = 0; bin < bins; bin += 1) {
            const hz = (bin * BEAT_THIS_SAMPLE_RATE) / N_FFT;
            const rising = centre === left ? 0 : (hz - left) / (centre - left);
            const falling = right === centre ? 0 : (right - hz) / (right - centre);
            row[bin] = Math.max(0, Math.min(rising, falling));
        }
        let start = 0;
        while (start < bins && row[start] === 0) start += 1;
        let end = bins;
        while (end > start && row[end - 1] === 0) end -= 1;
        return { weights: row, start, end };
    });
};

const fft = (real, imag) => {
    const n = real.length;
    for (let i = 1, j = 0; i < n; i += 1) {
        let bit = n >> 1;
        for (; j & bit; bit >>= 1) j ^= bit;
        j ^= bit;
        if (i < j) {
            let swap = real[i]; real[i] = real[j]; real[j] = swap;
            swap = imag[i]; imag[i] = imag[j]; imag[j] = swap;
        }
    }
    for (let len = 2; len <= n; len <<= 1) {
        const angle = (-2 * Math.PI) / len;
        const wReal = Math.cos(angle);
        const wImag = Math.sin(angle);
        for (let i = 0; i < n; i += len) {
            let curReal = 1;
            let curImag = 0;
            for (let k = 0; k < len / 2; k += 1) {
                const aReal = real[i + k];
                const aImag = imag[i + k];
                const bReal = real[i + k + len / 2] * curReal - imag[i + k + len / 2] * curImag;
                const bImag = real[i + k + len / 2] * curImag + imag[i + k + len / 2] * curReal;
                real[i + k] = aReal + bReal;
                imag[i + k] = aImag + bImag;
                real[i + k + len / 2] = aReal - bReal;
                imag[i + k + len / 2] = aImag - bImag;
                const nextReal = curReal * wReal - curImag * wImag;
                curImag = curReal * wImag + curImag * wReal;
                curReal = nextReal;
            }
        }
    }
};

const melSpectrogram = (mono) => {
    const filterbank = buildFilterbank();
    const hann = new Float64Array(N_FFT);
    for (let index = 0; index < N_FFT; index += 1) {
        hann[index] = 0.5 * (1 - Math.cos((2 * Math.PI * index) / N_FFT));
    }
    const pad = N_FFT / 2;
    const padded = new Float64Array(mono.length + 2 * pad);
    for (let index = 0; index < pad; index += 1) {
        padded[index] = mono[Math.min(pad - index, mono.length - 1)];
        padded[padded.length - 1 - index] = mono[Math.max(0, mono.length - 1 - (pad - index))];
    }
    padded.set(mono, pad);
    const frames = Math.floor((padded.length - N_FFT) / HOP) + 1;
    const data = new Float32Array(frames * N_MELS);
    const real = new Float64Array(N_FFT);
    const imag = new Float64Array(N_FFT);
    const magnitude = new Float64Array(N_FFT / 2 + 1);
    const scale = 1 / Math.sqrt(N_FFT);
    for (let frame = 0; frame < frames; frame += 1) {
        const start = frame * HOP;
        for (let index = 0; index < N_FFT; index += 1) {
            real[index] = padded[start + index] * hann[index];
            imag[index] = 0;
        }
        fft(real, imag);
        for (let bin = 0; bin < magnitude.length; bin += 1) {
            magnitude[bin] = Math.sqrt(real[bin] * real[bin] + imag[bin] * imag[bin]) * scale;
        }
        for (let band = 0; band < N_MELS; band += 1) {
            const { weights, start: from, end: to } = filterbank[band];
            let energy = 0;
            for (let bin = from; bin < to; bin += 1) energy += magnitude[bin] * weights[bin];
            data[frame * N_MELS + band] = Math.log1p(LOG_MULTIPLIER * Math.max(energy, AMIN));
        }
    }
    return data;
};

const raw = readFileSync(process.argv[2]);
const mono = new Float32Array(raw.buffer, raw.byteOffset, raw.byteLength / 4);
writeFileSync(process.argv[3], Buffer.from(melSpectrogram(mono).buffer));
