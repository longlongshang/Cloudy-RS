//! Source-rate DSP and a fractional, band-limited converter to the device clock.
use crate::{Result, Track};
use cloudy_core::audio::effects::{Processor, Settings};
use std::{f64::consts::PI, path::Path, time::Duration};

const TAPS: usize = 48;
const HALF: usize = TAPS / 2;
const PHASES: usize = 1024;

/// Render the exact same frames for the device and for silent verification.
/// A fixed rational phase prevents accumulated clock drift across short reads.
pub struct Renderer {
    track: Track,
    rate: u32,
    processor: Processor,
    settings: Option<Settings>,
    table: Vec<[f32; TAPS]>,
    input: Vec<f32>,
    packet: Vec<f32>,
    index: usize,
    phase: u64,
    done: bool,
}

impl Renderer {
    pub fn open(path: impl AsRef<Path>, output_rate: u32) -> Result<Self> {
        let track = Track::open(path)?;
        if !(8000..=768000).contains(&output_rate) {
            return Err("unsupported output rate".into());
        }
        let rate = track.rate;
        let table = if rate == output_rate {
            vec![]
        } else {
            kernels(rate, output_rate)
        };
        Ok(Self {
            track,
            rate: output_rate,
            processor: Processor::new(rate),
            settings: None,
            table,
            input: vec![0.; 2 * (HALF - 1)],
            packet: vec![],
            index: HALF - 1,
            phase: 0,
            done: false,
        })
    }
    pub fn source_rate(&self) -> u32 {
        self.track.rate
    }
    pub fn duration(&self) -> Option<Duration> {
        self.track.duration()
    }
    pub fn effects(&mut self, settings: Option<Settings>) {
        self.settings = settings;
    }
    pub fn seek(&mut self, position: Duration) -> Result<()> {
        let frame = (position.as_nanos() * self.track.rate as u128 + 500_000_000) / 1_000_000_000;
        let frame = u64::try_from(frame)?;
        self.track.seek(frame)?;
        self.processor.seek();
        self.input.clear();
        self.input.resize(2 * (HALF - 1), 0.);
        self.index = HALF - 1;
        self.phase = 0;
        self.done = false;
        Ok(())
    }
    fn fill(&mut self) -> Result<bool> {
        let lookahead = if self.table.is_empty() { 0 } else { HALF };
        while !self.done && self.index + lookahead >= self.input.len() / 2 {
            let discard = (self.index - (HALF - 1)).min(self.input.len() / 2);
            self.input.drain(..discard * 2);
            self.index -= discard;
            if !self.track.read(&mut self.packet)? {
                self.done = true;
                self.input.resize(self.input.len() + 2 * lookahead, 0.);
                break;
            }
            for x in &mut self.packet {
                if !x.is_finite() {
                    *x = 0.;
                }
            }
            self.processor
                .process(&mut self.packet, self.settings, true);
            self.input.extend_from_slice(&self.packet);
        }
        Ok(self.index + lookahead < self.input.len() / 2)
    }
    /// Returns frames written. A short block signals end of stream.
    pub fn render(&mut self, output: &mut [[f32; 2]]) -> Result<usize> {
        let step = self.track.rate as u64;
        let denom = self.rate as u64;
        for (n, frame) in output.iter_mut().enumerate() {
            if !self.fill()? {
                return Ok(n);
            }
            if self.table.is_empty() {
                *frame = [self.input[2 * self.index], self.input[2 * self.index + 1]];
                self.index += 1;
                continue;
            }
            let taps = &self.table[(self.phase * PHASES as u64 / denom) as usize];
            let start = 2 * (self.index - (HALF - 1));
            let data = &self.input[start..start + TAPS * 2];
            let mut sum = [0.; 2];
            for (pair, &k) in data.as_chunks::<2>().0.iter().zip(taps) {
                sum[0] += pair[0] * k;
                sum[1] += pair[1] * k;
            }
            *frame = sum;
            self.phase += step;
            self.index += (self.phase / denom) as usize;
            self.phase %= denom;
        }
        Ok(output.len())
    }
}

// Blackman-windowed sinc. Normalize each phase for unity DC gain.
fn kernels(input: u32, output: u32) -> Vec<[f32; TAPS]> {
    let cutoff = (output as f64 / input as f64).min(1.0) * 0.95;
    (0..PHASES)
        .map(|phase| {
            let weights: [f64; TAPS] = std::array::from_fn(|i| {
                let x = i as f64 - (HALF - 1) as f64 - phase as f64 / PHASES as f64;
                let angle = PI * x / HALF as f64;
                let window = 0.42 + 0.50 * angle.cos() + 0.08 * (2. * angle).cos();
                let v = x * PI * cutoff;
                window * if v == 0. { 1. } else { v.sin() / v }
            });
            let sum = weights.iter().sum::<f64>();
            weights.map(|w| (w / sum) as f32)
        })
        .collect()
}

#[cfg(test)]
mod tests {
    use super::*;
    // Conversion must not add trailing silence, lose fractional frames or reuse a pre-seek tail.
    #[test]
    fn converted_duration_and_seek() -> Result<()> {
        let path =
            Path::new(env!("CARGO_MANIFEST_DIR")).join("../../internal/player/testdata/seek.flac");
        let mut src = Track::open(&path)?;
        let mut block = vec![];
        let mut total = 0u64;
        while src.read(&mut block)? {
            total += block.len() as u64 / 2;
        }
        for rate in [src.rate, 32000, 48000] {
            let mut r = Renderer::open(&path, rate)?;
            let mut buf = [[0.; 2]; 317];
            let mut rendered = 0;
            let mut first = None;
            loop {
                let n = r.render(&mut buf)?;
                first.get_or_insert(buf);
                rendered += n as u64;
                if n == 0 {
                    break;
                }
            }
            assert_eq!(rendered, (total * rate as u64).div_ceil(src.rate as u64));
            r.seek(Duration::ZERO)?;
            assert_eq!(r.render(&mut buf)?, buf.len());
            assert!(buf == first.unwrap());
        }
        Ok(())
    }
}
