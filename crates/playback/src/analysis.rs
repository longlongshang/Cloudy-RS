//! Real-time stereo FFT spectrum, loudness (dBFS), peak, and bass energy
//! computed from decoded audio blocks without touching the audio callback.
use cloudy_core::spectrum::log_spectrum_bars;

pub const SPECTRUM_BANDS: usize = 48;

#[derive(Clone, Debug)]
pub struct AnalysisSnapshot {
    pub left: [f32; SPECTRUM_BANDS],
    pub right: [f32; SPECTRUM_BANDS],
    pub rms_db_left: f32,
    pub rms_db_right: f32,
    pub peak: f32,
    pub bass_energy: f32,
    pub sample_rate: u32,
}

impl Default for AnalysisSnapshot {
    fn default() -> Self {
        Self {
            left: [0.0; SPECTRUM_BANDS],
            right: [0.0; SPECTRUM_BANDS],
            rms_db_left: -72.0,
            rms_db_right: -72.0,
            peak: 0.0,
            bass_energy: 0.0,
            sample_rate: 48_000,
        }
    }
}

pub(crate) struct Analyzer {
    left_ring: [f32; 1024],
    right_ring: [f32; 1024],
    pos: usize,
    filled: usize,
    sample_rate: u32,
    smooth_left: [f32; SPECTRUM_BANDS],
    smooth_right: [f32; SPECTRUM_BANDS],
}

impl Analyzer {
    pub fn new(sample_rate: u32) -> Self {
        Self {
            left_ring: [0.0; 1024],
            right_ring: [0.0; 1024],
            pos: 0,
            filled: 0,
            sample_rate: sample_rate.max(8000),
            smooth_left: [0.0; SPECTRUM_BANDS],
            smooth_right: [0.0; SPECTRUM_BANDS],
        }
    }

    pub fn reset(&mut self) {
        self.left_ring.fill(0.0);
        self.right_ring.fill(0.0);
        self.pos = 0;
        self.filled = 0;
        self.smooth_left.fill(0.0);
        self.smooth_right.fill(0.0);
    }

    pub fn push(&mut self, block: &[[f32; 2]]) -> Option<AnalysisSnapshot> {
        if block.is_empty() {
            return None;
        }
        let mut sum_l = 0.0f64;
        let mut sum_r = 0.0f64;
        let mut peak = 0.0f32;
        for &[l, r] in block {
            self.left_ring[self.pos] = l;
            self.right_ring[self.pos] = r;
            self.pos = (self.pos + 1) & 1023;
            sum_l += f64::from(l) * f64::from(l);
            sum_r += f64::from(r) * f64::from(r);
            peak = peak.max(l.abs()).max(r.abs());
        }
        self.filled = (self.filled + block.len()).min(1024);
        if self.filled < 1024 {
            return None;
        }

        let mut win_l = [0.0f32; 1024];
        let mut win_r = [0.0f32; 1024];
        for i in 0..1024 {
            let idx = (self.pos + i) & 1023;
            win_l[i] = self.left_ring[idx];
            win_r[i] = self.right_ring[idx];
        }
        let mut raw_l = [0.0f32; SPECTRUM_BANDS];
        let mut raw_r = [0.0f32; SPECTRUM_BANDS];
        log_spectrum_bars(&win_l, self.sample_rate, &mut raw_l);
        log_spectrum_bars(&win_r, self.sample_rate, &mut raw_r);

        for i in 0..SPECTRUM_BANDS {
            self.smooth_left[i] = smooth_bar(self.smooth_left[i], raw_l[i]);
            self.smooth_right[i] = smooth_bar(self.smooth_right[i], raw_r[i]);
        }

        let n = block.len() as f64;
        let rms_l = (sum_l / n).sqrt();
        let rms_r = (sum_r / n).sqrt();
        let to_db = |v: f64| (20.0 * (v + 1e-6).log10()).clamp(-72.0, 0.0) as f32;
        let bass: f32 = (0..6)
            .map(|i| (self.smooth_left[i] + self.smooth_right[i]) * 0.5)
            .sum::<f32>()
            / 6.0;

        Some(AnalysisSnapshot {
            left: self.smooth_left,
            right: self.smooth_right,
            rms_db_left: to_db(rms_l),
            rms_db_right: to_db(rms_r),
            peak: peak.clamp(0.0, 1.0),
            bass_energy: bass.clamp(0.0, 1.0),
            sample_rate: self.sample_rate,
        })
    }
}

fn smooth_bar(prev: f32, next: f32) -> f32 {
    if next > prev {
        prev + (next - prev) * 0.65
    } else {
        prev + (next - prev) * 0.25
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    // A 1 kHz sine wave produces energy concentrated in mid bands and accurate peak/RMS.
    #[test]
    fn analyzer_detects_tone_and_peak() {
        let mut a = Analyzer::new(48_000);
        let mut block = [[0.0f32; 2]; 512];
        let mut snap = None;
        for chunk in 0..3 {
            for (i, slot) in block.iter_mut().enumerate() {
                let t = (chunk * 512 + i) as f32 / 48_000.0;
                let s = (std::f32::consts::TAU * 1000.0 * t).sin() * 0.5;
                *slot = [s, s * 0.5];
            }
            snap = a.push(&block);
        }
        let s = snap.expect("should emit snapshot after 1024 frames");
        assert!(s.peak > 0.45 && s.peak <= 0.51);
        assert!(s.rms_db_left > s.rms_db_right);
        assert!(s.left.iter().copied().fold(0.0f32, f32::max) > 0.6);
    }
}
