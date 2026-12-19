//! Cross-platform cover decoding (WIC on Windows, pure-Rust `image` on Linux /
//! `soft-renderer`) and atmospheric cover-palette extraction for Cloudy's dynamic
//! Now Playing backdrop and cover-accent mode.
use cloudy_playback::Result;

pub const SIDE: u32 = 512;
pub const THUMB_SIDE: u32 = 160;

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub struct CoverPalette {
    /// Deep top-left atmospheric ground color.
    pub top: u32,
    /// Deeper bottom-right ground color.
    pub bottom: u32,
    /// Primary vibrant glow tint extracted from the cover.
    pub glow_a: u32,
    /// Secondary complementary glow tint extracted from the cover.
    pub glow_b: u32,
    /// Accent color suitable for UI highlights when AccentCover is enabled.
    pub accent: u32,
}

impl Default for CoverPalette {
    fn default() -> Self {
        Self {
            top: 0x3b3d46,
            bottom: 0x1e1f26,
            glow_a: 0x5c5d6a,
            glow_b: 0x383a46,
            accent: 0xfa586a,
        }
    }
}

pub fn decode(data: &[u8]) -> Result<Vec<u8>> {
    decode_sized(data, SIDE)
}

#[cfg(all(windows, not(feature = "soft-renderer")))]
pub fn decode_sized(data: &[u8], target_side: u32) -> Result<Vec<u8>> {
    use windows::Win32::{Graphics::Imaging::*, System::Com::*};
    if data.is_empty() {
        return Ok(vec![]);
    }
    // SAFETY: the worker owns this COM apartment. The stream borrows data
    // only until CopyPixels finishes and all WIC objects drop here.
    unsafe {
        let com_init = CoInitializeEx(None, COINIT_MULTITHREADED);
        let need_uninit = com_init.is_ok();
        let result = (|| -> Result<Vec<u8>> {
            let factory: IWICImagingFactory =
                CoCreateInstance(&CLSID_WICImagingFactory, None, CLSCTX_INPROC_SERVER)?;
            let stream = factory.CreateStream()?;
            stream.InitializeFromMemory(data)?;
            let decoder = factory.CreateDecoderFromStream(
                &stream,
                std::ptr::null(),
                WICDecodeMetadataCacheOnDemand,
            )?;
            let source = decoder.GetFrame(0)?;
            let (mut width, mut height) = (0, 0);
            source.GetSize(&mut width, &mut height)?;
            if u64::from(width) * u64::from(height) > 64_000_000 || width.min(height) == 0 {
                return Err("invalid cover size".into());
            }
            let side = width.min(height);
            let crop = factory.CreateBitmapClipper()?;
            crop.Initialize(
                &source,
                &WICRect {
                    X: ((width - side) / 2) as i32,
                    Y: ((height - side) / 2) as i32,
                    Width: side as i32,
                    Height: side as i32,
                },
            )?;
            let scaler = factory.CreateBitmapScaler()?;
            scaler.Initialize(
                &crop,
                target_side,
                target_side,
                WICBitmapInterpolationModeFant,
            )?;
            let converter = factory.CreateFormatConverter()?;
            converter.Initialize(
                &scaler,
                &GUID_WICPixelFormat32bppPBGRA,
                WICBitmapDitherTypeNone,
                None,
                0.,
                WICBitmapPaletteTypeCustom,
            )?;
            let mut pixels = vec![0; (target_side * target_side * 4) as usize];
            converter.CopyPixels(std::ptr::null(), target_side * 4, &mut pixels)?;
            Ok(pixels)
        })();
        if need_uninit {
            CoUninitialize();
        }
        result
    }
}

/// Pure-Rust cover decoder for Linux/Unix (and `soft-renderer` test mode):
/// decodes PNG/JPEG/WebP, center-crops to square, scales to `target_side`,
/// and outputs 32bpp premultiplied BGRA pixels identical to Windows WIC.
#[cfg(any(not(windows), feature = "soft-renderer"))]
pub fn decode_sized(data: &[u8], target_side: u32) -> Result<Vec<u8>> {
    use image::imageops::FilterType;
    if data.is_empty() {
        return Ok(vec![]);
    }
    let img = image::load_from_memory(data)?;
    let (width, height) = (img.width(), img.height());
    if u64::from(width) * u64::from(height) > 64_000_000 || width.min(height) == 0 {
        return Err("invalid cover size".into());
    }
    let side = width.min(height);
    let cropped = img.crop_imm((width - side) / 2, (height - side) / 2, side, side);
    let resized = cropped.resize_exact(target_side, target_side, FilterType::Triangle);
    let rgba = resized.to_rgba8();
    let mut pbgra = vec![0u8; (target_side * target_side * 4) as usize];
    for (src, dst) in rgba
        .as_raw()
        .as_chunks::<4>()
        .0
        .iter()
        .zip(pbgra.as_chunks_mut::<4>().0.iter_mut())
    {
        let a = u16::from(src[3]);
        dst[0] = ((u16::from(src[2]) * a + 127) / 255) as u8;
        dst[1] = ((u16::from(src[1]) * a + 127) / 255) as u8;
        dst[2] = ((u16::from(src[0]) * a + 127) / 255) as u8;
        dst[3] = src[3];
    }
    Ok(pbgra)
}

/// Extract a harmonious dark atmospheric backdrop palette and vibrant accent
/// from decoded 32bpp PBGRA cover pixels.
pub fn extract_palette(pixels: &[u8]) -> CoverPalette {
    if pixels.len() < 16 {
        return CoverPalette::default();
    }
    // Quantize into 12 hue buckets + average color by sampling every 17th pixel.
    let mut sum_r = 0.0f64;
    let mut sum_g = 0.0f64;
    let mut sum_b = 0.0f64;
    let mut count = 0.0f64;

    let mut buckets = [(0.0f64, 0.0f64, 0.0f64, 0.0f64); 12];
    for px in pixels.as_chunks::<4>().0.iter().step_by(17) {
        let a = f64::from(px[3]);
        if a < 64.0 {
            continue;
        }
        let b = f64::from(px[0]) / 255.0;
        let g = f64::from(px[1]) / 255.0;
        let r = f64::from(px[2]) / 255.0;
        sum_r += r;
        sum_g += g;
        sum_b += b;
        count += 1.0;

        let max_c = r.max(g).max(b);
        let min_c = r.min(g).min(b);
        let delta = max_c - min_c;
        let sat = if max_c > 0.01 { delta / max_c } else { 0.0 };
        let lum = 0.299 * r + 0.587 * g + 0.114 * b;
        if sat > 0.14 && lum > 0.10 && lum < 0.92 {
            let hue = if delta < 1e-6 {
                0.0
            } else if (max_c - r).abs() < 1e-6 {
                ((g - b) / delta).rem_euclid(6.0)
            } else if (max_c - g).abs() < 1e-6 {
                (b - r) / delta + 2.0
            } else {
                (r - g) / delta + 4.0
            };
            let idx = ((hue * 2.0) as usize).min(11);
            let weight = sat * sat * (0.4 + 0.6 * (1.0 - (lum - 0.52).abs()));
            buckets[idx].0 += r * weight;
            buckets[idx].1 += g * weight;
            buckets[idx].2 += b * weight;
            buckets[idx].3 += weight;
        }
    }
    if count < 1.0 {
        return CoverPalette::default();
    }

    let avg = (sum_r / count, sum_g / count, sum_b / count);
    let mut ranked: Vec<(usize, f64)> = buckets
        .iter()
        .enumerate()
        .filter(|(_, b)| b.3 > 0.5)
        .map(|(i, b)| (i, b.3))
        .collect();
    ranked.sort_by(|a, b| b.1.total_cmp(&a.1));

    let primary = ranked
        .first()
        .map(|&(i, _)| {
            let b = buckets[i];
            (b.0 / b.3, b.1 / b.3, b.2 / b.3)
        })
        .unwrap_or(avg);
    let secondary = ranked
        .iter()
        .find(|&&(i, _)| {
            let first = ranked[0].0;
            let dist = i.abs_diff(first);
            (2..=10).contains(&dist)
        })
        .map(|&(i, _)| {
            let b = buckets[i];
            (b.0 / b.3, b.1 / b.3, b.2 / b.3)
        })
        .unwrap_or(avg);

    // Clamp brightness so white lyrics always remain crisp & readable over Now Playing.
    let pack_scaled = |(r, g, b): (f64, f64, f64), scale: f64, floor: f64, ceil: f64| -> u32 {
        let lum = (0.299 * r + 0.587 * g + 0.114 * b).max(0.05);
        let gain = (scale / lum).clamp(floor, ceil);
        let rr = (r * gain * 255.0).clamp(14.0, 235.0) as u32;
        let gg = (g * gain * 255.0).clamp(14.0, 235.0) as u32;
        let bb = (b * gain * 255.0).clamp(16.0, 240.0) as u32;
        (rr << 16) | (gg << 8) | bb
    };

    CoverPalette {
        top: pack_scaled(avg, 0.24, 0.25, 0.85),
        bottom: pack_scaled(avg, 0.12, 0.15, 0.55),
        glow_a: pack_scaled(primary, 0.44, 0.5, 1.35),
        glow_b: pack_scaled(secondary, 0.34, 0.4, 1.2),
        accent: pack_scaled(primary, 0.58, 0.8, 1.6),
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    // Corrupt covers are discarded; a valid image becomes a square premultiplied texture with a palette.
    #[test]
    fn cover_pixels() -> Result<()> {
        assert!(decode(&[1, 2, 3, 4]).is_err());
        let p = decode(include_bytes!("../../../resources/icon.png"))?;
        assert_eq!(p.len(), (SIDE * SIDE * 4) as usize);
        assert!(p.as_chunks::<4>().0.iter().any(|v| v[3] > 0));
        let pal = extract_palette(&p);
        assert_ne!(pal.glow_a, 0);
        Ok(())
    }
}
