//! C interface to the Rust audio engine. No call retains a host buffer.
use crate::audio::effects::{Processor, Settings};
use crate::audio::pcm::Format;
use std::{panic::catch_unwind, slice};

struct EffectStream {
    engine: Processor,
    block: Vec<f32>,
}

#[unsafe(no_mangle)]
pub extern "C" fn cloudy_fx_create_v1(rate: u32) -> *mut std::ffi::c_void {
    if !(1..=768000).contains(&rate) {
        return std::ptr::null_mut();
    }
    catch_unwind(|| {
        Box::into_raw(Box::new(EffectStream {
            engine: Processor::new(rate),
            block: Vec::new(),
        }))
        .cast()
    })
    .unwrap_or(std::ptr::null_mut())
}

/// # Safety
/// handle is the sole live handle from create, unused after this call.
#[unsafe(no_mangle)]
pub unsafe extern "C" fn cloudy_fx_free_v1(handle: *mut std::ffi::c_void) {
    if !handle.is_null() {
        // SAFETY: ownership returns exactly once, serialized with reads and seeks.
        drop(unsafe { Box::from_raw(handle.cast::<EffectStream>()) });
    }
}

/// # Safety
/// handle is exclusively held, returned by create and not yet freed.
#[unsafe(no_mangle)]
pub unsafe extern "C" fn cloudy_fx_seek_v1(handle: *mut std::ffi::c_void) -> u32 {
    if handle.is_null() {
        return 0;
    }
    catch_unwind(|| {
        // SAFETY: exclusive access to the decoder's own effect state.
        unsafe { (*handle.cast::<EffectStream>()).engine.seek() };
        1
    })
    .unwrap_or(0)
}

/// # Safety
/// handle belongs to this decoder and is exclusively held. cfg is a valid
/// Settings or null for bypass. samples is writable and disjoint from both.
#[unsafe(no_mangle)]
pub unsafe extern "C" fn cloudy_fx_process_v1(
    handle: *mut std::ffi::c_void,
    cfg: *const Settings,
    glide: u32,
    samples: *mut f32,
    count: usize,
) -> u32 {
    if handle.is_null()
        || (count != 0 && samples.is_null())
        || count > isize::MAX as usize / size_of::<f32>()
    {
        return 0;
    }
    catch_unwind(|| {
        // SAFETY: each decoder owns one serialized handle. No host pointer is stored.
        let (state, settings) =
            unsafe { (&mut *handle.cast::<EffectStream>(), cfg.as_ref().copied()) };
        if count == 0 || settings.is_none() {
            state.engine.process(&mut [], settings, glide != 0);
            return 1;
        }
        let data = unsafe { slice::from_raw_parts_mut(samples, count) };
        // Commit a complete block only. On failure the host still has the input.
        state.block.clear();
        state.block.extend_from_slice(data);
        state.engine.process(&mut state.block, settings, glide != 0);
        data.copy_from_slice(&state.block);
        1
    })
    .unwrap_or(0)
}

/// # Safety
/// input is readable for len bytes. out points to one disjoint writable Format.
#[unsafe(no_mangle)]
pub unsafe extern "C" fn cloudy_header_v1(
    input: *const u8,
    len: usize,
    total: u64,
    out: *mut Format,
) -> u32 {
    if input.is_null() || out.is_null() || len > isize::MAX as usize {
        return 0;
    }
    catch_unwind(|| {
        // SAFETY: borrowed for this call only, as required by the host ABI.
        let data = unsafe { slice::from_raw_parts(input, len) };
        let Some(fmt) = Format::parse(data, total) else {
            return 0;
        };
        unsafe { out.write(fmt) };
        1
    })
    .unwrap_or(0)
}

/// # Safety
/// fmt is a valid Format. The input of len bytes and writable output of
/// count f32 elements are aligned, initialized, and disjoint.
#[unsafe(no_mangle)]
pub unsafe extern "C" fn cloudy_pcm_v1(
    fmt: *const Format,
    input: *const u8,
    len: usize,
    out: *mut f32,
    count: usize,
) -> u32 {
    if fmt.is_null()
        || input.is_null()
        || out.is_null()
        || len > isize::MAX as usize
        || count > isize::MAX as usize / size_of::<f32>()
    {
        return 0;
    }
    catch_unwind(|| {
        // SAFETY: lengths checked above, pointer validity supplied by the caller.
        let (format, src, dst) = unsafe {
            (
                &*fmt,
                slice::from_raw_parts(input, len),
                slice::from_raw_parts_mut(out, count),
            )
        };
        format.decode(src, dst) as u32
    })
    .unwrap_or(0)
}
