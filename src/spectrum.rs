use rustfft::{Fft, FftPlanner, num_complex::Complex64};
use std::{
    cell::RefCell,
    sync::{Arc, OnceLock},
};

type Plan = OnceLock<Arc<dyn Fft<f64>>>;
static SPECTRUM: Plan = OnceLock::new();
static PITCH: Plan = OnceLock::new();

thread_local! {
    // A decoder, the analysis pane and AutoMix can run concurrently.
    static WORK: RefCell<Vec<Complex64>> = const { RefCell::new(Vec::new()) };
}

pub fn forward(data: &mut [Complex64]) {
    let cache = match data.len() {
        1024 => &SPECTRUM,
        4096 => &PITCH,
        _ => unreachable!(),
    };
    let plan = cache.get_or_init(|| FftPlanner::new().plan_fft_forward(data.len()));
    WORK.with_borrow_mut(|work| {
        let needed = data.len() + plan.get_immutable_scratch_len();
        if work.len() < needed {
            work.resize(needed, Complex64::default());
        }
        let (output, scratch) = work.split_at_mut(data.len());
        // Publish only a complete transform. The host can still run its Go
        // implementation on the original samples if the native call fails.
        plan.process_immutable_with_scratch(data, output, scratch);
        data.copy_from_slice(output);
    });
}

/// Compute 512 positive-frequency magnitudes from a 1024-sample mono Hann window.
pub fn magnitudes_1024(samples: &[f32; 1024], out: &mut [f32; 512]) {
    let mut fft = [Complex64::default(); 1024];
    for (i, &s) in samples.iter().enumerate() {
        let w = 0.5 * (1.0 - (std::f64::consts::TAU * i as f64 / 1023.0).cos());
        fft[i] = Complex64::new(f64::from(s) * w, 0.0);
    }
    forward(&mut fft);
    for (k, slot) in out.iter_mut().enumerate() {
        *slot = (fft[k].re * fft[k].re + fft[k].im * fft[k].im).sqrt() as f32;
    }
}

/// Compute normalized [0, 1] log-spaced spectrum bars from a 1024-sample mono
/// window using a Hann window and `cloudy_core::spectrum::forward`.
pub fn log_spectrum_bars(samples: &[f32; 1024], sample_rate: u32, out: &mut [f32]) {
    if out.is_empty() {
        return;
    }
    let mut fft = [Complex64::default(); 1024];
    for (i, &s) in samples.iter().enumerate() {
        let w = 0.5 * (1.0 - (std::f64::consts::TAU * i as f64 / 1023.0).cos());
        fft[i] = Complex64::new(f64::from(s) * w, 0.0);
    }
    forward(&mut fft);
    let nyquist = (sample_rate.max(8000) as f64) * 0.5;
    let f_min = 32.0f64;
    let f_max = 16_000.0f64.min(nyquist);
    let ratio = (f_max / f_min).max(1.1);
    let n = out.len();
    for (i, slot) in out.iter_mut().enumerate() {
        let lo_f = f_min * ratio.powf(i as f64 / n as f64);
        let hi_f = f_min * ratio.powf((i + 1) as f64 / n as f64);
        let lo =
            ((lo_f * 1024.0 / f64::from(sample_rate.max(8000))).floor() as usize).clamp(1, 511);
        let hi =
            ((hi_f * 1024.0 / f64::from(sample_rate.max(8000))).ceil() as usize).clamp(lo + 1, 512);
        let mut mag = 0.0f64;
        for bin in &fft[lo..hi] {
            mag = mag.max(bin.norm() / 512.0);
        }
        let db = 20.0 * (mag + 1e-6).log10();
        *slot = ((db + 64.0) / 64.0).clamp(0.0, 1.0) as f32;
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    // An impulse after the first frame distinguishes the forward sign and scale.
    #[test]
    fn delayed_impulse() {
        for n in [1024, 4096, 1024] {
            let mut data = vec![Complex64::default(); n];
            data[1].re = 1.0;
            forward(&mut data);
            for (i, bin) in data.iter().enumerate() {
                let want = Complex64::from_polar(1.0, -std::f64::consts::TAU * i as f64 / n as f64);
                assert!((*bin - want).norm() < 1e-12);
            }
        }
    }
}
