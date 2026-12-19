//! Platform-neutral 2D drawing surface dispatching to Direct2D (`canvas_win`)
//! on Windows and pure-Rust `tiny-skia` + `cosmic-text` (`canvas_soft`) on Linux
//! (or whenever `--features soft-renderer` is enabled).

#[derive(Clone, Copy, Debug, Default, PartialEq)]
pub struct Rect {
    pub left: f32,
    pub top: f32,
    pub right: f32,
    pub bottom: f32,
}

pub fn rect(x: f32, y: f32, w: f32, h: f32) -> Rect {
    Rect {
        left: x,
        top: y,
        right: x + w,
        bottom: y + h,
    }
}

pub fn contains(r: Rect, x: f32, y: f32) -> bool {
    x >= r.left && x <= r.right && y >= r.top && y <= r.bottom
}

#[cfg(all(windows, not(feature = "soft-renderer")))]
#[path = "canvas_win.rs"]
mod backend;

#[cfg(any(not(windows), feature = "soft-renderer"))]
#[path = "canvas_soft.rs"]
mod backend;

pub use backend::{Canvas, Text};
