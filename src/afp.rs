//! Pure-Rust NetEase Cloud Music audio fingerprint (AFP) extractor:
//! mirrors `afp.wasm` (8 kHz mono, 2048-sample Hamming FFT, 160-sample hop,
//! log-magnitude peak picking + neighborhood filter + NMS + zlib serialization).
use flate2::{Compression, write::ZlibEncoder};
use rustfft::{Fft, FftPlanner, num_complex::Complex32};
use std::{
    f64::consts::PI,
    io::Write,
    sync::{Arc, OnceLock},
};

pub const FINGERPRINT_RATE: u32 = 8000;
pub const FINGERPRINT_SECONDS: usize = 6;
const FFT_LEN: usize = 2048;
const HOP_LEN: usize = 160;
const SPEC_BINS: usize = FFT_LEN / 2 + 1; // 1025
const FREQ_LO_BIN: usize = 25;
const FREQ_HI_BIN: usize = 1024;
const BAND_BINS: usize = FREQ_HI_BIN - FREQ_LO_BIN; // 999
const NMS_FREQ_RAD: isize = 30;
const NMS_TIME_RAD: isize = 8;
const FILTER_FREQ: isize = 10;
const FILTER_TIME: isize = 5;
const VER_STR: &str = "hyai_1.2.0_client_1.0.0";

const ADAPTIVE_BUCKETS: &[u32] = &[2, 3, 4, 6, 9, 12, 15];
const ADAPTIVE_TOLERANCE: f64 = 1.0;
const ADAPTIVE_MAX_SEC: f64 = 16.0;
const ADAPTIVE_MIN_SEC: f64 = 1.0;

static FFT2048: OnceLock<Arc<dyn Fft<f32>>> = OnceLock::new();
static HAMMING: OnceLock<Vec<f32>> = OnceLock::new();

fn fft_plan() -> Arc<dyn Fft<f32>> {
    FFT2048
        .get_or_init(|| FftPlanner::<f32>::new().plan_fft_forward(FFT_LEN))
        .clone()
}

fn hamming_window() -> &'static [f32] {
    HAMMING.get_or_init(|| {
        (0..FFT_LEN)
            .map(|i| (0.54 - 0.46 * (2.0 * PI * i as f64 / (FFT_LEN - 1) as f64).cos()) as f32)
            .collect()
    })
}

#[derive(Clone, Copy, Debug)]
pub struct AdaptiveWindow {
    pub used_sec: f64,
    pub form_duration: u32,
}

/// Maps an arbitrary clip duration to the nearest NetEase audio-match duration bucket.
pub fn choose_adaptive_length(sec: f64) -> Result<AdaptiveWindow, String> {
    if !sec.is_finite() {
        return Err("invalid duration".into());
    }
    if sec < ADAPTIVE_MIN_SEC {
        return Err(format!(
            "audio too short: need at least {ADAPTIVE_MIN_SEC:.1}s"
        ));
    }
    let mut best = 0u32;
    let mut best_diff = f64::INFINITY;
    for &b in ADAPTIVE_BUCKETS {
        let d = (f64::from(b) - sec).abs();
        if d <= ADAPTIVE_TOLERANCE && d <= best_diff {
            best = b;
            best_diff = d;
        }
    }
    if best != 0 {
        return Ok(AdaptiveWindow {
            used_sec: sec,
            form_duration: best,
        });
    }
    if sec > ADAPTIVE_MAX_SEC {
        return Ok(AdaptiveWindow {
            used_sec: ADAPTIVE_MAX_SEC,
            form_duration: *ADAPTIVE_BUCKETS.last().unwrap(),
        });
    }
    let mut lower_f = 0u32;
    let mut lower_target = 0.0f64;
    let mut upper_f = 0u32;
    let mut upper_target = 0.0f64;
    for &b in ADAPTIVE_BUCKETS {
        let bf = f64::from(b);
        if bf + ADAPTIVE_TOLERANCE < sec {
            lower_f = b;
            lower_target = bf + ADAPTIVE_TOLERANCE;
        }
        if bf - ADAPTIVE_TOLERANCE > sec && upper_f == 0 {
            upper_f = b;
            upper_target = bf - ADAPTIVE_TOLERANCE;
        }
    }
    if lower_f == 0 || upper_f == 0 {
        return Ok(AdaptiveWindow {
            used_sec: ADAPTIVE_MAX_SEC,
            form_duration: *ADAPTIVE_BUCKETS.last().unwrap(),
        });
    }
    if upper_target - sec <= sec - lower_target {
        Ok(AdaptiveWindow {
            used_sec: upper_target,
            form_duration: upper_f,
        })
    } else {
        Ok(AdaptiveWindow {
            used_sec: lower_target,
            form_duration: lower_f,
        })
    }
}

/// Linearly resamples mono PCM starting at `offset_sec` to 8 kHz for `out_len` samples.
pub fn resample_8khz(pcm: &[f32], sample_rate: u32, offset_sec: f64, out_len: usize) -> Vec<f32> {
    if out_len == 0 || sample_rate == 0 {
        return Vec::new();
    }
    let mut out = vec![0.0f32; out_len];
    let start = offset_sec * f64::from(sample_rate);
    let step = f64::from(sample_rate) / f64::from(FINGERPRINT_RATE);
    for (i, slot) in out.iter_mut().enumerate() {
        let pos = start + i as f64 * step;
        if pos < 0.0 {
            continue;
        }
        let k = pos as usize;
        if k >= pcm.len() {
            break;
        }
        let frac = (pos - k as f64) as f32;
        if frac == 0.0 || k + 1 >= pcm.len() {
            *slot = pcm[k];
        } else {
            *slot = pcm[k] * (1.0 - frac) + pcm[k + 1] * frac;
        }
    }
    out
}

/// Computes the zlib-compressed AFP plaintext payload and matching form duration for mono PCM.
pub fn extract_adaptive_zlib(
    pcm: &[f32],
    sample_rate: u32,
    offset_sec: f64,
    seconds: f64,
) -> Result<(Vec<u8>, u32), String> {
    if sample_rate == 0 {
        return Err("invalid sample rate".into());
    }
    let avail = (pcm.len() as f64 / f64::from(sample_rate) - offset_sec).max(0.0);
    let req = if seconds <= 0.0 {
        avail.min(ADAPTIVE_MAX_SEC)
    } else {
        seconds.min(avail)
    };
    let win = choose_adaptive_length(req)?;
    let n = (win.used_sec * f64::from(FINGERPRINT_RATE)).round() as usize;
    let resampled = resample_8khz(pcm, sample_rate, offset_sec, n);
    let payload = extract_zlib_8khz(&resampled)?;
    Ok((payload, win.form_duration))
}

/// Computes the zlib-compressed AFP payload directly from 8 kHz mono PCM.
pub fn extract_zlib_8khz(pcm_8k: &[f32]) -> Result<Vec<u8>, String> {
    if pcm_8k.len() < FFT_LEN {
        return Err("audio too short for fingerprint".into());
    }
    let frames = 1 + (pcm_8k.len() - FFT_LEN) / HOP_LEN;
    let plan = fft_plan();
    let win = hamming_window();
    let mut scratch = vec![Complex32::default(); plan.get_inplace_scratch_len()];
    let mut buf = vec![Complex32::default(); FFT_LEN];
    let mut spec = vec![0.0f32; frames * SPEC_BINS];

    for f in 0..frames {
        let base = f * HOP_LEN;
        for i in 0..FFT_LEN {
            buf[i] = Complex32::new(pcm_8k[base + i] * win[i], 0.0);
        }
        plan.process_with_scratch(&mut buf, &mut scratch);
        let row = &mut spec[f * SPEC_BINS..(f + 1) * SPEC_BINS];
        for b in 0..SPEC_BINS {
            row[b] = buf[b].re * buf[b].re + buf[b].im * buf[b].im;
        }
    }

    let peaks = extract_peaks(&spec, frames);
    let plain = build_plaintext(&peaks, pcm_8k.len() as f32 / FINGERPRINT_RATE as f32);
    let mut enc = ZlibEncoder::new(Vec::new(), Compression::new(6));
    enc.write_all(&plain).map_err(|e| e.to_string())?;
    enc.finish().map_err(|e| e.to_string())
}

#[derive(Clone, Copy)]
struct Peak {
    bin: u32,
    frame: u32,
    val: f32,
}

fn extract_peaks(spec: &[f32], frames: usize) -> Vec<Peak> {
    const EPS: f32 = 1.119_209_3e-6;
    let mut mat = vec![0.0f32; BAND_BINS * frames];
    let mut sum = 0.0f64;
    let mut idx = 0usize;
    for b in 0..BAND_BINS {
        let off = b + FREQ_LO_BIN;
        for f in 0..frames {
            let v = spec[f * SPEC_BINS + off].sqrt().max(EPS).ln();
            mat[idx] = v;
            sum += f64::from(v);
            idx += 1;
        }
    }
    let mean = (sum / mat.len().max(1) as f64) as f32;
    for v in &mut mat {
        *v -= mean;
    }

    // 3x3 local maxima (skipping next frame after a peak)
    let mut peaks = Vec::new();
    for b in 0..BAND_BINS {
        let b0 = b.saturating_sub(1);
        let b1 = (b + 2).min(BAND_BINS);
        let row = b * frames;
        let mut f = 0usize;
        while f < frames {
            let c = mat[row + f];
            let f0 = f.saturating_sub(1);
            let f1 = (f + 2).min(frames);
            let mut shadowed = false;
            'outer: for bb in b0..b1 {
                let r = bb * frames;
                for ff in f0..f1 {
                    if mat[r + ff] > c {
                        shadowed = true;
                        break 'outer;
                    }
                }
            }
            if !shadowed {
                peaks.push(Peak {
                    bin: b as u32,
                    frame: f as u32,
                    val: c,
                });
                f += 2;
            } else {
                f += 1;
            }
        }
    }

    // Interference filter over +-10 bin / +-5 frame neighborhood
    let mut filtered = Vec::with_capacity(peaks.len());
    for p in peaks {
        if p.val <= 0.0 {
            continue;
        }
        let b0 = (p.bin as isize - FILTER_FREQ).max(0) as usize;
        let b1 = (p.bin as isize + FILTER_FREQ + 1).min(BAND_BINS as isize) as usize;
        let f0 = (p.frame as isize - FILTER_TIME).max(0) as usize;
        let f1 = (p.frame as isize + FILTER_TIME + 1).min(frames as isize) as usize;
        let mut s = 0.0f32;
        let mut count = 0u32;
        for bb in b0..b1 {
            let r = bb * frames;
            for ff in f0..f1 {
                s += mat[r + ff];
                count += 1;
            }
        }
        let m = s / count.max(1) as f32;
        if m > 2.0 || (p.val - m) > 1.0 {
            filtered.push(p);
        }
    }

    // Rival-maximum NMS over +-30 bin / +-8 frame neighborhood
    let mut survived = Vec::with_capacity(filtered.len());
    for p in filtered {
        let b0 = (p.bin as isize - NMS_FREQ_RAD).max(0) as usize;
        let b1 = (p.bin as isize + NMS_FREQ_RAD + 1).min(BAND_BINS as isize) as usize;
        let f0 = (p.frame as isize - NMS_TIME_RAD).max(0) as usize;
        let f1 = (p.frame as isize + NMS_TIME_RAD + 1).min(frames as isize) as usize;
        let mut shadowed = false;
        'nms: for bb in b0..b1 {
            let r = bb * frames;
            for ff in f0..f1 {
                if mat[r + ff] > p.val {
                    shadowed = true;
                    break 'nms;
                }
            }
        }
        if !shadowed {
            survived.push(Peak {
                bin: p.bin + FREQ_LO_BIN as u32,
                frame: p.frame,
                val: p.val,
            });
        }
    }
    survived.sort_by(|a, b| a.frame.cmp(&b.frame).then(a.bin.cmp(&b.bin)));
    survived
}

fn build_plaintext(peaks: &[Peak], duration: f32) -> Vec<u8> {
    let mut b = Vec::with_capacity(128 + peaks.len() * 12);
    b.extend_from_slice(&(VER_STR.len() as u32).to_le_bytes());
    b.extend_from_slice(VER_STR.as_bytes());
    b.extend_from_slice(&0u32.to_le_bytes());
    b.extend_from_slice(&0.0f32.to_le_bytes());
    b.extend_from_slice(&duration.to_le_bytes());
    b.extend_from_slice(b"FPVER");
    b.extend_from_slice(&(VER_STR.len() as u32).to_le_bytes());
    b.extend_from_slice(VER_STR.as_bytes());
    b.extend_from_slice(b"Peak");
    b.extend_from_slice(&(peaks.len() as u32).to_le_bytes());
    for p in peaks {
        b.extend_from_slice(&p.bin.to_le_bytes());
        b.extend_from_slice(&p.frame.to_le_bytes());
        b.extend_from_slice(&p.val.to_le_bytes());
    }
    b
}

#[cfg(test)]
mod tests {
    use super::*;
    use flate2::read::ZlibDecoder;
    use std::io::Read;

    // Adaptive duration buckets and zlib AFP plaintext framing match NetEase afp.wasm conventions.
    #[test]
    fn adaptive_buckets_and_plaintext_roundtrip() {
        assert!(choose_adaptive_length(0.5).is_err());
        assert_eq!(choose_adaptive_length(6.0).unwrap().form_duration, 6);
        assert_eq!(choose_adaptive_length(7.5).unwrap().form_duration, 9);
        assert_eq!(choose_adaptive_length(22.0).unwrap().form_duration, 15);

        // Synthetic 3-second dual-tone chirp at 48 kHz produces valid peaks inside compressed AFP.
        let rate = 48000u32;
        let pcm: Vec<f32> = (0..(rate * 3))
            .map(|i| {
                let t = i as f32 / rate as f32;
                0.5 * (2.0 * std::f32::consts::PI * (440.0 + 180.0 * t) * t).sin()
                    + 0.3 * (2.0 * std::f32::consts::PI * 1320.0 * t).sin()
            })
            .collect();
        let (zlib_bytes, dur) = extract_adaptive_zlib(&pcm, rate, 0.0, 0.0).unwrap();
        assert_eq!(dur, 3);
        let mut dec = ZlibDecoder::new(&zlib_bytes[..]);
        let mut plain = Vec::new();
        dec.read_to_end(&mut plain).unwrap();
        assert!(
            plain
                .windows(VER_STR.len())
                .any(|w| w == VER_STR.as_bytes())
        );
        assert!(plain.windows(5).any(|w| w == b"FPVER"));
        assert!(plain.windows(4).any(|w| w == b"Peak"));
    }
}
