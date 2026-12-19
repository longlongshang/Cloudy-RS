//! Interaural delays and head shadow for the 8D and virtual speaker modes.
use super::reverb::{Reverb, Room};
use std::f64::consts::{FRAC_PI_6, TAU};

fn itd(sin: f64) -> f64 {
    let a = sin.asin().abs();
    0.0875 / 343.0 * (a + a.sin())
}

#[derive(Clone, Copy, Default)]
struct Shadow {
    k: f64,
    y: f64,
}
impl Shadow {
    fn tune(&mut self, rate: f64, amount: f64) {
        let corner = 20000.0 * 0.08f64.powf(amount);
        self.k = 1.0 - (-TAU * corner / rate).exp();
    }
    fn run(&mut self, x: f64) -> f64 {
        self.y += self.k * (x - self.y);
        self.y
    }
}

struct Delay {
    line: Vec<f64>,
    next: usize,
}
impl Delay {
    fn new(n: usize) -> Self {
        Self {
            line: vec![0.0; n + 4],
            next: 0,
        }
    }
    fn push(&mut self, x: f64) {
        self.line[self.next] = x;
        self.next += 1;
        if self.next == self.line.len() {
            self.next = 0;
        }
    }
    fn back(&self, d: f64) -> f64 {
        let n = self.line.len();
        let d = d.clamp(1.0, (n - 1) as f64);
        let offset = d as usize;
        let a = if self.next < offset {
            self.next + n - offset
        } else {
            self.next - offset
        };
        let b = if a == 0 { n - 1 } else { a - 1 };
        self.line[a] + (self.line[b] - self.line[a]) * (d - offset as f64)
    }
}

pub(super) struct Orbit {
    rate: f64,
    angle: f64,
    mid: Delay,
    near: [Shadow; 2],
    far: [Shadow; 2],
    retune: u8,
}
impl Orbit {
    pub(super) fn new(rate: f64) -> Self {
        Self {
            rate,
            angle: 0.0,
            mid: Delay::new((rate * 0.002) as usize),
            near: Default::default(),
            far: Default::default(),
            retune: 0,
        }
    }
    pub(super) fn run(&mut self, [l, r]: [f64; 2], speed: f64) -> [f64; 2] {
        self.angle += TAU / ((16.0 - 12.0 * speed) * self.rate);
        if self.angle > TAU {
            self.angle -= TAU;
        }
        self.mid.push((l + r) * 0.5);
        let side = (l - r) * 0.5 * 0.35;
        let sin = self.angle.sin();
        if self.retune == 0 {
            let behind = (-self.angle.cos()).max(0.0) * 0.25;
            for filter in &mut self.near {
                filter.tune(self.rate, behind);
            }
            for filter in &mut self.far {
                filter.tune(self.rate, sin.abs() * 0.9 + behind);
            }
            self.retune = 32;
        }
        self.retune -= 1;
        let near = usize::from(sin >= 0.0);
        let far = 1 - near;
        let mut out = [side, -side];
        out[near] += self.near[near].run(self.mid.back(1.0));
        out[far] +=
            self.far[far].run(self.mid.back(1.0 + itd(sin) * self.rate)) * (1.0 - 0.55 * sin.abs());
        out
    }
}

pub(super) struct Speakers {
    left: Delay,
    right: Delay,
    side: Delay,
    cross: [Shadow; 2],
    rear: [Shadow; 2],
    front_delay: f64,
    rear_delay: f64,
    early: Reverb,
}
impl Speakers {
    pub(super) fn new(rate: f64) -> Self {
        let line = || Delay::new((rate * 0.03) as usize);
        let filters = |amount| {
            let mut filter = Shadow::default();
            filter.tune(rate, amount);
            [filter; 2]
        };
        Self {
            left: line(),
            right: line(),
            side: line(),
            cross: filters(0.55),
            rear: filters(0.7),
            front_delay: itd(FRAC_PI_6.sin()) * rate,
            rear_delay: 0.012 * rate,
            early: Reverb::new(
                Room {
                    size: 0.35,
                    damp: 0.6,
                    wet: 0.14,
                },
                rate,
            ),
        }
    }
    pub(super) fn run(&mut self, [l, r]: [f64; 2]) -> [f64; 2] {
        self.left.push(l);
        self.right.push(r);
        self.side.push((l - r) * 0.5);
        let el = l
            + 0.62 * self.cross[0].run(self.right.back(self.front_delay))
            + 0.3 * self.rear[0].run(self.side.back(self.rear_delay));
        let er = r + 0.62 * self.cross[1].run(self.left.back(self.front_delay))
            - 0.3 * self.rear[1].run(self.side.back(self.rear_delay * 1.3));
        self.early.run([el, er]).map(|v| v * 0.62)
    }
}
