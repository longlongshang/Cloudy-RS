//! Native parts of the Cloudy-RS player. The host owns every input and output
//! buffer. No pointer or reference supplied by the host survives a call.
pub mod audio;
mod bridge;
pub mod lyrics;
pub mod spectrum;

use lyrics::Mark;
use std::{panic::catch_unwind, slice, str};

/// Parse one whole lyric file. Returns the number of records, or -1 to
/// request the original parser (invalid UTF-8, overflow or insufficient room).
///
/// # Safety
/// The caller supplies a readable byte slice and a disjoint, aligned,
/// initialized, writable array of `capacity` marks for the duration of the call.
#[unsafe(no_mangle)]
pub unsafe extern "C" fn cloudy_lyrics_v1(
    format: u32,
    input: *const u8,
    len: usize,
    output: *mut Mark,
    capacity: usize,
) -> isize {
    if input.is_null()
        || output.is_null()
        || len > u32::MAX as usize
        || capacity > isize::MAX as usize / size_of::<Mark>()
    {
        return -1;
    }
    catch_unwind(|| {
        // SAFETY: slices are disjoint and valid for this call per the ABI.
        let text = str::from_utf8(unsafe { slice::from_raw_parts(input, len) }).ok()?;
        let marks = unsafe { slice::from_raw_parts_mut(output, capacity) };
        match format {
            1 => lyrics::lrc(text, marks),
            2 => lyrics::yrc(text, marks),
            _ => None,
        }
    })
    .ok()
    .flatten()
    .map_or(-1, |n| n as isize)
}

/// Forward, unnormalized FFT. A zero return leaves the input unchanged.
///
/// # Safety
/// `samples` must point to `len` consecutive, writable pairs of f64 (real,
/// imaginary), exclusively borrowed for this call.
#[unsafe(no_mangle)]
pub unsafe extern "C" fn cloudy_fft_v1(
    samples: *mut rustfft::num_complex::Complex64,
    len: usize,
) -> u32 {
    if samples.is_null() || !matches!(len, 1024 | 4096) {
        return 0;
    }
    catch_unwind(|| {
        // SAFETY: fixed supported sizes, exclusive buffer supplied by the caller.
        let data = unsafe { slice::from_raw_parts_mut(samples, len) };
        spectrum::forward(data);
        1
    })
    .unwrap_or(0)
}
