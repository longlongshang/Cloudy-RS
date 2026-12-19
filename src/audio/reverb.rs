//! Stereo Freeverb, with Cloudy's room parameters.
#[repr(C)]
#[derive(Debug, Clone, Copy, PartialEq, Default)]
pub struct Room {
    pub size: f64,
    pub damp: f64,
    pub wet: f64,
}

struct Line {
    samples: Vec<f64>,
    at: usize,
    store: f64,
}

impl Line {
    fn new(n: usize) -> Self {
        Self {
            samples: vec![0.0; n],
            at: 0,
            store: 0.0,
        }
    }
    fn write(&mut self, x: f64) {
        self.samples[self.at] = x;
        self.at += 1;
        if self.at == self.samples.len() {
            self.at = 0;
        }
    }
}

struct Channel {
    combs: [Line; 8],
    all_pass: [Line; 4],
}

impl Channel {
    fn new(rate: f64, spread: usize) -> Self {
        let scale = rate / 44100.0;
        let delay = |n: usize| Line::new(((n + spread) as f64 * scale) as usize + 1);
        Self {
            combs: [1116, 1188, 1277, 1356, 1422, 1491, 1557, 1617].map(delay),
            all_pass: [556, 441, 341, 225].map(delay),
        }
    }
    fn run(&mut self, x: f64, damp: f64, feedback: f64) -> f64 {
        let mut sum = 0.0;
        for line in &mut self.combs {
            let y = line.samples[line.at];
            line.store = y * (1.0 - damp) + line.store * damp;
            line.write(x + line.store * feedback);
            sum += y;
        }
        for line in &mut self.all_pass {
            let delay = line.samples[line.at];
            line.write(sum + delay * 0.5);
            sum = delay - sum;
        }
        sum
    }
}

pub(super) struct Reverb {
    channels: [Channel; 2],
    damp: f64,
    feedback: f64,
    wet: f64,
}
impl Reverb {
    pub(super) fn new(room: Room, rate: f64) -> Self {
        Self {
            channels: [Channel::new(rate, 0), Channel::new(rate, 23)],
            damp: room.damp * 0.4,
            feedback: room.size * 0.28 + 0.7,
            wet: room.wet,
        }
    }

    pub(super) fn run(&mut self, mut pair: [f64; 2]) -> [f64; 2] {
        let x = (pair[0] + pair[1]) * 0.015;
        let dry = 1.0 - self.wet * 0.4;
        for (v, ch) in pair.iter_mut().zip(&mut self.channels) {
            *v = *v * dry + ch.run(x, self.damp, self.feedback) * self.wet * 3.0;
        }
        pair
    }
}
