//! The complete stereo effects chain. Each decoder owns its state, including
//! envelopes and delay lines. No timer or process-global setting drives it.
pub use super::reverb::Room;
use super::{
    filter::{Biquad, History},
    reverb::Reverb,
    spatial::{Orbit, Speakers},
};

pub const BANDS: [f64; 10] = [
    31., 62., 125., 250., 500., 1000., 2000., 4000., 8000., 16000.,
];
pub const ORBIT: u32 = 1;
pub const SPEAKERS: u32 = 2;
const STEP: u32 = 512;

#[derive(Default, Clone, Copy, Debug, PartialEq)]
#[repr(C)]
pub struct Settings {
    pub bands: [f64; 10],
    pub bass: f64,
    pub treble: f64,
    pub width: f64,
    pub depth: f64,
    pub vocal: f64,
    pub loudness: f64,
    pub orbit: f64,
    pub room: Room,
    pub spatial: u32,
}

impl Settings {
    fn blend(self, to: Self, t: f64) -> Self {
        let mix = |a: f64, b: f64| a + (b - a) * t;
        Self {
            bands: std::array::from_fn(|i| mix(self.bands[i], to.bands[i])),
            bass: mix(self.bass, to.bass),
            treble: mix(self.treble, to.treble),
            width: mix(self.width, to.width),
            depth: mix(self.depth, to.depth),
            vocal: mix(self.vocal, to.vocal),
            loudness: mix(self.loudness, to.loudness),
            orbit: mix(self.orbit, to.orbit),
            ..to
        }
    }
}

pub struct Processor {
    rate: f64,
    applied: Settings,
    target: Option<Settings>,
    from: Settings,
    remaining: u32,
    coeff: [Biquad; 12],
    active: [usize; 12],
    used: usize,
    history: [[History; 2]; 12],
    pre: f64,
    vocal: Biquad,
    voice: History,
    depth: Vec<[f64; 2]>,
    at: usize,
    orbit: Option<Orbit>,
    speakers: Option<Box<Speakers>>,
    room: Option<Box<Reverb>>,
    envelope: f64,
    attack: f64,
    release: f64,
    makeup: f64,
}

impl Processor {
    pub fn new(rate: u32) -> Self {
        let rate = rate.clamp(1, 768000) as f64;
        Self {
            rate,
            applied: Settings::default(),
            target: None,
            from: Settings::default(),
            remaining: 0,
            coeff: [Biquad::FLAT; 12],
            active: [0; 12],
            used: 0,
            history: Default::default(),
            pre: 1.0,
            vocal: Biquad::FLAT,
            voice: History::default(),
            depth: vec![],
            at: 0,
            orbit: None,
            speakers: None,
            room: None,
            envelope: 0.0,
            attack: 1.0 - (-1.0 / (0.005 * rate)).exp(),
            release: 1.0 - (-1.0 / (0.25 * rate)).exp(),
            makeup: 1.0,
        }
    }

    fn tune(&mut self, p: Settings) {
        let mut most = 0.0f64;
        for (i, hz) in BANDS.into_iter().enumerate() {
            self.coeff[i] = Biquad::peak(self.rate, hz, p.bands[i]);
            if hz < self.rate * 0.45 {
                most = most.max(p.bands[i]);
            }
        }
        let bass = p.bass * 9.0;
        let treble = p.treble * 9.0;
        self.coeff[10] = Biquad::shelf(self.rate, 100., bass, false);
        self.coeff[11] = Biquad::shelf(self.rate, 6000., treble, true);
        self.used = 0;
        for (i, f) in self.coeff.iter().enumerate() {
            if *f != Biquad::FLAT {
                self.active[self.used] = i;
                self.used += 1;
            }
        }
        self.vocal = Biquad::peak(self.rate, 2800., p.vocal * 6.0);
        most = most
            .max(bass + p.bands[0].max(p.bands[1]).max(0.0))
            .max(treble + p.bands[8].max(p.bands[9]).max(0.0))
            .max(p.vocal * 3.0);
        self.pre = 10f64.powf(-most * 0.8 / 20.);
        self.makeup = 10f64.powf(p.loudness * 8.0 / 20.);
        if p.room != self.applied.room {
            self.room = (p.room.wet > 0.0).then(|| Box::new(Reverb::new(p.room, self.rate)));
        }
        if p.depth > 0.0 && self.depth.is_empty() {
            self.depth.resize((0.012 * self.rate) as usize, [0.0; 2]);
        }
        if p.spatial == ORBIT && self.orbit.is_none() {
            self.orbit = Some(Orbit::new(self.rate));
        }
        if p.spatial == SPEAKERS && self.speakers.is_none() {
            self.speakers = Some(Box::new(Speakers::new(self.rate)));
        }
        self.applied = p;
    }

    /// A seek discards old audio but keeps the controls and any active glide.
    pub fn seek(&mut self) {
        self.history = Default::default();
        self.voice = History::default();
        self.envelope = 0.0;
        self.depth.fill([0.0; 2]);
        self.at = 0;
        if self.orbit.is_some() {
            self.orbit = Some(Orbit::new(self.rate));
        }
        if let Some(s) = &mut self.speakers {
            **s = Speakers::new(self.rate);
        }
        if let Some(r) = &mut self.room {
            **r = Reverb::new(self.applied.room, self.rate);
        }
    }

    /// Controls change at the start of a read. Interpolation advances in
    /// frames, even across short reads and in the middle of a previous glide.
    pub fn process(&mut self, samples: &mut [f32], settings: Option<Settings>, glide: bool) {
        let Some(p) = settings else {
            self.target = None;
            return;
        };
        if self.target != Some(p) {
            if glide && self.target.is_some() {
                self.from = self.applied;
                self.remaining = (2.0 * self.rate) as u32;
            } else {
                self.remaining = 0;
                self.tune(p);
            }
            self.target = Some(p);
        }
        for pair in samples.as_chunks_mut::<2>().0 {
            if self.remaining != 0 {
                if self.remaining.is_multiple_of(STEP) {
                    let k = 1.0 - self.remaining as f64 / (2.0 * self.rate);
                    self.tune(self.from.blend(p, k));
                }
                self.remaining -= 1;
                if self.remaining == 0 {
                    self.tune(p);
                }
            }
            *pair = self.frame(*pair);
        }
    }

    #[inline]
    fn frame(&mut self, pair: [f32; 2]) -> [f32; 2] {
        let [mut l, mut r] = pair.map(|x| f64::from(x) * self.pre);
        for &i in &self.active[..self.used] {
            let f = self.coeff[i];
            let [left, right] = &mut self.history[i];
            l = f.run(left, l);
            r = f.run(right, r);
        }
        let p = &self.applied;
        let width = (1.0 + p.width) * (1.0 - 0.3 * p.vocal);
        if width != 1.0 || p.vocal > 0.0 {
            let mut mid = (l + r) * 0.5;
            let side = (l - r) * 0.5 * width;
            if p.vocal > 0.0 {
                mid = self.vocal.run(&mut self.voice, mid);
            }
            l = mid + side;
            r = mid - side;
        }
        if p.depth > 0.0 && !self.depth.is_empty() {
            let delay = std::mem::replace(&mut self.depth[self.at], [l, r]);
            self.at += 1;
            if self.at == self.depth.len() {
                self.at = 0;
            }
            l -= 0.45 * p.depth * delay[1];
            r -= 0.45 * p.depth * delay[0];
        }
        let mut out = [l, r];
        match p.spatial {
            ORBIT => {
                if let Some(o) = &mut self.orbit {
                    out = o.run(out, p.orbit);
                }
            }
            SPEAKERS => {
                if let Some(s) = &mut self.speakers {
                    out = s.run(out);
                }
            }
            _ => (),
        }
        if let Some(reverb) = &mut self.room {
            out = reverb.run(out);
        }
        if p.loudness > 0.0 {
            let level = out[0].abs().max(out[1].abs());
            let response = if level > self.envelope {
                self.attack
            } else {
                self.release
            };
            self.envelope += response * (level - self.envelope);
            let mut gain = self.makeup;
            let db = 20.0 * (self.envelope + 1e-9).log10();
            if db > -20.0 {
                let ratio = 1.0 + 3.0 * p.loudness;
                gain *= 10f64.powf((db + 20.0) * (1.0 / ratio - 1.0) / 20.0);
            }
            out = out.map(|x| x * gain);
        }
        out.map(|x| {
            if x.abs() > 0.9 {
                (0.9 + 0.1 * ((x.abs() - 0.9) / 0.1).tanh()).copysign(x) as f32
            } else {
                x as f32
            }
        })
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    // Interrupting a transition must not introduce a block-size dependent jump.
    #[test]
    fn glide_follows_samples() {
        let mut whole = Processor::new(22050);
        let mut split = Processor::new(22050);
        for (bass, frames) in [(0.1, 1024), (0.9, 12791), (-0.3, 44100)] {
            let control = Settings {
                bass,
                depth: 0.7,
                width: 0.4,
                ..Settings::default()
            };
            let mut a: Vec<_> = (0..2 * frames).map(|i| (i as f32 * 0.04).sin()).collect();
            let mut b = a.clone();
            whole.process(&mut a, Some(control), true);
            for chunk in b.chunks_mut(346) {
                split.process(chunk, Some(control), true);
            }
            assert!(a == b);
        }
        assert_eq!(split.applied.bass, -0.3);
        assert_eq!(split.remaining, 0);
    }

    // Seeking during a glide clears delayed audio while preserving its remaining time.
    #[test]
    fn seek_empties_delay() {
        let mut processor = Processor::new(44100);
        let control = Settings {
            depth: 1.,
            vocal: 0.6,
            spatial: SPEAKERS,
            ..Settings::default()
        };
        processor.process(&mut [0.5; 8192], Some(control), false);
        let next = Settings {
            width: -0.8,
            ..control
        };
        processor.process(&mut [0.3; 200], Some(next), true);
        processor.seek();
        let mut silence = [0.; 8192];
        processor.process(&mut silence, Some(next), true);
        assert!(silence.iter().all(|&x| x == 0.));
        assert_eq!(processor.remaining, 88200 - 100 - 4096);
    }
}
