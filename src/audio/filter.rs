//! Normalized Audio EQ Cookbook coefficients. History is kept even when
//! a band goes flat for part of an effects transition.
use std::f64::consts::{SQRT_2, TAU};

#[derive(Default, Clone, Copy)]
pub(super) struct History {
    x1: f64,
    x2: f64,
    y1: f64,
    y2: f64,
}

#[derive(Clone, Copy, PartialEq)]
pub(super) struct Biquad([f64; 5]);

impl Biquad {
    pub(super) const FLAT: Self = Self([1., 0., 0., 0., 0.]);
    pub(super) fn peak(rate: f64, hz: f64, gain: f64) -> Self {
        if gain == 0.0 || hz >= rate * 0.45 {
            return Self::FLAT;
        }
        let a = 10.0f64.powf(gain / 40.0);
        let (s, c) = (TAU * hz / rate).sin_cos();
        let alpha = s / (2.0 * 1.41);
        let norm = 1.0 + alpha / a;
        Self([
            (1.0 + alpha * a) / norm,
            -2.0 * c / norm,
            (1.0 - alpha * a) / norm,
            -2.0 * c / norm,
            (1.0 - alpha / a) / norm,
        ])
    }
    pub(super) fn shelf(rate: f64, hz: f64, gain: f64, high: bool) -> Self {
        if gain == 0.0 {
            return Self::FLAT;
        }
        let a = 10.0f64.powf(gain / 40.0);
        let (s, c) = (TAU * hz / rate).sin_cos();
        let d = 2.0 * a.sqrt() * (s / 2.0 * SQRT_2);
        let sign = if high { 1.0 } else { -1.0 };
        let p = a + 1.0;
        let m = a - 1.0;
        let c = c * sign;
        let norm = p - m * c + d;
        Self([
            a * (p + m * c + d) / norm,
            -2.0 * sign * a * (m + p * c) / norm,
            a * (p + m * c - d) / norm,
            2.0 * sign * (m - p * c) / norm,
            (p - m * c - d) / norm,
        ])
    }
    #[inline]
    pub(super) fn run(self, h: &mut History, x: f64) -> f64 {
        let [b0, b1, b2, a1, a2] = self.0;
        let y = b0 * x + b1 * h.x1 + b2 * h.x2 - a1 * h.y1 - a2 * h.y2;
        *h = History {
            x1: x,
            x2: h.x1,
            y1: y,
            y2: h.y1,
        };
        y
    }
}
