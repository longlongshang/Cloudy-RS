//! Pure-Rust cross-platform 2D renderer using `tiny-skia` + `cosmic-text`.
//! Powers the native Linux desktop client (X11 & Wayland via `softbuffer`) and
//! can be tested headlessly on any OS via `--features soft-renderer`.
use crate::{
    art::CoverPalette,
    canvas::{Rect, rect},
    theme::Color,
};
use cloudy_playback::Result;
use cosmic_text::{
    Attrs, Buffer, Family, FontSystem, Metrics, Shaping, SwashCache, SwashContent, Weight, Wrap,
};
use std::{
    cell::RefCell,
    collections::HashMap,
    io::Write,
    path::{Path, PathBuf},
    sync::Arc,
};
use tiny_skia::{
    BlendMode, Color as SkiaColor, FillRule, FilterQuality, GradientStop, LineCap, LineJoin,
    LinearGradient, Mask, Paint, Path as SkiaPath, PathBuilder, Pixmap, PixmapPaint, Point,
    RadialGradient, Rect as SkiaRect, SpreadMode, Stroke, Transform,
};

#[derive(Clone)]
pub struct Text {
    buffer: Arc<Buffer>,
    utf16_offsets: Arc<Vec<f32>>,
    pub width: f32,
    pub height: f32,
}

impl Text {
    pub fn offset(&self, index: usize) -> f32 {
        if self.utf16_offsets.is_empty() {
            return 0.0;
        }
        let clamped = index.min(self.utf16_offsets.len() - 1);
        self.utf16_offsets[clamped]
    }
}

struct SoftState {
    pixmap: Pixmap,
    scale: f32,
    transform: Transform,
    transform_stack: Vec<Transform>,
    clip_stack: Vec<Rect>,
    clip_mask: Option<Mask>,
    font_system: FontSystem,
    swash: SwashCache,
    text_cache: HashMap<(String, u32, u16, u32), Text>,
    art_cache: HashMap<u64, Pixmap>,
}

impl SoftState {
    fn new() -> Result<Self> {
        let mut font_system = FontSystem::new();
        load_bundled_fonts(&mut font_system);
        let pixmap = Pixmap::new(1, 1).ok_or("failed to create initial pixmap")?;
        Ok(Self {
            pixmap,
            scale: 1.0,
            transform: Transform::identity(),
            transform_stack: Vec::new(),
            clip_stack: Vec::new(),
            clip_mask: None,
            font_system,
            swash: SwashCache::new(),
            text_cache: HashMap::new(),
            art_cache: HashMap::new(),
        })
    }

    fn resize(&mut self, phys_w: u32, phys_h: u32, scale: f32) -> Result<()> {
        let w = phys_w.max(1);
        let h = phys_h.max(1);
        if self.pixmap.width() != w || self.pixmap.height() != h {
            self.pixmap = Pixmap::new(w, h).ok_or("failed to allocate framebuffer pixmap")?;
        }
        self.scale = scale.max(0.5);
        self.transform = Transform::from_scale(self.scale, self.scale);
        self.transform_stack.clear();
        self.clip_stack.clear();
        self.clip_mask = None;
        Ok(())
    }

    fn current_phys_clip(&self) -> (i32, i32, i32, i32) {
        let pw = self.pixmap.width() as i32;
        let ph = self.pixmap.height() as i32;
        let Some(&r) = self.clip_stack.last() else {
            return (0, 0, pw, ph);
        };
        let x0 = (r.left.floor() as i32).clamp(0, pw);
        let y0 = (r.top.floor() as i32).clamp(0, ph);
        let x1 = (r.right.ceil() as i32).clamp(0, pw);
        let y1 = (r.bottom.ceil() as i32).clamp(0, ph);
        (x0, y0, x1, y1)
    }

    fn rebuild_clip_mask(&mut self) {
        let Some(&r) = self.clip_stack.last() else {
            self.clip_mask = None;
            return;
        };
        let w = self.pixmap.width();
        let h = self.pixmap.height();
        let Some(mut mask) = Mask::new(w, h) else {
            self.clip_mask = None;
            return;
        };
        if let Some(sk) = SkiaRect::from_ltrb(
            r.left.clamp(0.0, w as f32),
            r.top.clamp(0.0, h as f32),
            r.right.clamp(0.0, w as f32),
            r.bottom.clamp(0.0, h as f32),
        ) {
            let path = PathBuilder::from_rect(sk);
            mask.fill_path(&path, FillRule::Winding, false, Transform::identity());
        }
        self.clip_mask = Some(mask);
    }

    fn push_clip(&mut self, logical: Rect) {
        let (x0, y0) = map_point(self.transform, logical.left, logical.top);
        let (x1, y1) = map_point(self.transform, logical.right, logical.bottom);
        let mut phys = Rect {
            left: x0.min(x1),
            top: y0.min(y1),
            right: x0.max(x1),
            bottom: y0.max(y1),
        };
        if let Some(&prev) = self.clip_stack.last() {
            phys = Rect {
                left: phys.left.max(prev.left),
                top: phys.top.max(prev.top),
                right: phys.right.min(prev.right),
                bottom: phys.bottom.min(prev.bottom),
            };
        }
        self.clip_stack.push(phys);
        self.rebuild_clip_mask();
    }

    fn pop_clip(&mut self) {
        self.clip_stack.pop();
        self.rebuild_clip_mask();
    }

    fn fill_path(&mut self, path: &SkiaPath, paint: &Paint<'_>) {
        self.pixmap.fill_path(
            path,
            paint,
            FillRule::Winding,
            self.transform,
            self.clip_mask.as_ref(),
        );
    }

    fn pane_inner(&mut self, r: Rect, radius: f32, rgb: u32, alpha: f32) {
        if alpha <= 0.001 || r.right <= r.left || r.bottom <= r.top {
            return;
        }
        let Some(path) = rounded_rect_path(r, radius) else {
            return;
        };
        let mut paint = Paint::default();
        paint.set_color(skia_color(rgb, alpha));
        paint.anti_alias = true;
        self.fill_path(&path, &paint);
    }

    fn fill_rect_inner(&mut self, r: Rect, c: Color) {
        if c.alpha <= 0.001 || r.right <= r.left || r.bottom <= r.top {
            return;
        }
        let Some(sk) = SkiaRect::from_ltrb(r.left, r.top, r.right, r.bottom) else {
            return;
        };
        let mut paint = Paint::default();
        paint.set_color(skia_color(c.rgb, c.alpha));
        paint.anti_alias = true;
        self.pixmap
            .fill_rect(sk, &paint, self.transform, self.clip_mask.as_ref());
    }

    fn radial_glow_inner(&mut self, cx: f32, cy: f32, rx: f32, ry: f32, rgb: u32, alpha: f32) {
        if alpha <= 0.002 || rx <= 1.0 || ry <= 1.0 {
            return;
        }
        let Some(bounds) = SkiaRect::from_ltrb(cx - rx, cy - ry, cx + rx, cy + ry) else {
            return;
        };
        let aspect = ry / rx;
        let grad_tx = Transform::from_translate(cx, cy)
            .pre_scale(1.0, aspect)
            .pre_translate(-cx, -cy);
        let stops = vec![
            GradientStop::new(0.0, skia_color(rgb, alpha)),
            GradientStop::new(0.52, skia_color(rgb, alpha * 0.36)),
            GradientStop::new(1.0, skia_color(rgb, 0.0)),
        ];
        let Some(shader) = RadialGradient::new(
            Point::from_xy(cx, cy),
            Point::from_xy(cx, cy),
            rx,
            stops,
            SpreadMode::Pad,
            grad_tx,
        ) else {
            return;
        };
        let paint = Paint {
            shader,
            blend_mode: BlendMode::SourceOver,
            anti_alias: true,
            ..Default::default()
        };
        self.pixmap
            .fill_rect(bounds, &paint, self.transform, self.clip_mask.as_ref());
    }

    fn draw_text_inner(&mut self, t: &Text, x: f32, center_y: f32, rgb: u32, alpha: f32) {
        if alpha <= 0.001 {
            return;
        }
        let top_y = center_y - t.height * 0.5;
        let (ox, oy) = map_point(self.transform, x, top_y);
        let scale_x = self.transform.sx;
        let scale_y = self.transform.sy;
        let (cx0, cy0, cx1, cy1) = self.current_phys_clip();
        let pw = self.pixmap.width() as i32;
        let ph = self.pixmap.height() as i32;
        let dst = self.pixmap.data_mut();
        let sr = ((rgb >> 16) & 255) as f32;
        let sg = ((rgb >> 8) & 255) as f32;
        let sb = (rgb & 255) as f32;
        let base_a = alpha.clamp(0.0, 1.0);

        for run in t.buffer.layout_runs() {
            for glyph in run.glyphs.iter() {
                let phys = glyph.physical((0.0, run.line_y), scale_x.max(scale_y));
                let Some(img) = self
                    .swash
                    .get_image_uncached(&mut self.font_system, phys.cache_key)
                else {
                    continue;
                };
                if img.placement.width == 0 || img.placement.height == 0 {
                    continue;
                }
                let gx = ox.round() as i32 + phys.x + img.placement.left;
                let gy = oy.round() as i32 + phys.y - img.placement.top;
                let gw = img.placement.width as i32;
                let gh = img.placement.height as i32;

                match img.content {
                    SwashContent::Mask => {
                        for row in 0..gh {
                            let py = gy + row;
                            if py < cy0 || py >= cy1 || py < 0 || py >= ph {
                                continue;
                            }
                            for col in 0..gw {
                                let px = gx + col;
                                if px < cx0 || px >= cx1 || px < 0 || px >= pw {
                                    continue;
                                }
                                let cov = img.data[(row * gw + col) as usize];
                                if cov == 0 {
                                    continue;
                                }
                                let a = (f32::from(cov) / 255.0) * base_a;
                                blend_pixel_premul(dst, (py * pw + px) as usize * 4, sr, sg, sb, a);
                            }
                        }
                    }
                    SwashContent::Color => {
                        for row in 0..gh {
                            let py = gy + row;
                            if py < cy0 || py >= cy1 || py < 0 || py >= ph {
                                continue;
                            }
                            for col in 0..gw {
                                let px = gx + col;
                                if px < cx0 || px >= cx1 || px < 0 || px >= pw {
                                    continue;
                                }
                                let si = (row * gw + col) as usize * 4;
                                let a = (f32::from(img.data[si + 3]) / 255.0) * base_a;
                                if a <= 0.001 {
                                    continue;
                                }
                                blend_pixel_premul(
                                    dst,
                                    (py * pw + px) as usize * 4,
                                    f32::from(img.data[si]),
                                    f32::from(img.data[si + 1]),
                                    f32::from(img.data[si + 2]),
                                    a,
                                );
                            }
                        }
                    }
                    SwashContent::SubpixelMask => {
                        for row in 0..gh {
                            let py = gy + row;
                            if py < cy0 || py >= cy1 || py < 0 || py >= ph {
                                continue;
                            }
                            for col in 0..gw {
                                let px = gx + col;
                                if px < cx0 || px >= cx1 || px < 0 || px >= pw {
                                    continue;
                                }
                                let si = (row * gw + col) as usize * 3;
                                let cov = (u16::from(img.data[si])
                                    + u16::from(img.data[si + 1])
                                    + u16::from(img.data[si + 2]))
                                    / 3;
                                if cov == 0 {
                                    continue;
                                }
                                let a = (f32::from(cov) / 255.0) * base_a;
                                blend_pixel_premul(dst, (py * pw + px) as usize * 4, sr, sg, sb, a);
                            }
                        }
                    }
                }
            }
        }
    }

    /// True 3-pass separable Gaussian blur for Apple Music depth-of-field lyrics.
    fn draw_blurred_text_inner(
        &mut self,
        t: &Text,
        x: f32,
        center_y: f32,
        rgb: u32,
        alpha: f32,
        blur_px: f32,
    ) {
        if alpha <= 0.001 {
            return;
        }
        let scale = self.transform.sx.max(self.transform.sy);
        let sigma = (blur_px * scale).clamp(0.4, 16.0);
        let radius = (sigma * 1.15).round().max(1.0) as usize;
        let pad = (radius * 3 + 4) as i32;
        let bw = ((t.width * scale).ceil() as i32 + pad * 2).clamp(8, 2200) as usize;
        let bh = ((t.height * scale).ceil() as i32 + pad * 2).clamp(8, 420) as usize;

        let mut grid = vec![0.0f32; bw * bh];
        for run in t.buffer.layout_runs() {
            for glyph in run.glyphs.iter() {
                let phys = glyph.physical((0.0, run.line_y), scale);
                let Some(img) = self
                    .swash
                    .get_image_uncached(&mut self.font_system, phys.cache_key)
                else {
                    continue;
                };
                if img.placement.width == 0 || img.placement.height == 0 {
                    continue;
                }
                let gx = pad + phys.x + img.placement.left;
                let gy = pad + phys.y - img.placement.top;
                let gw = img.placement.width as i32;
                let gh = img.placement.height as i32;
                for row in 0..gh {
                    let y0 = gy + row;
                    if y0 < 0 || y0 >= bh as i32 {
                        continue;
                    }
                    for col in 0..gw {
                        let x0 = gx + col;
                        if x0 < 0 || x0 >= bw as i32 {
                            continue;
                        }
                        let cov = match img.content {
                            SwashContent::Mask => img.data[(row * gw + col) as usize],
                            SwashContent::Color => img.data[(row * gw + col) as usize * 4 + 3],
                            SwashContent::SubpixelMask => {
                                let si = (row * gw + col) as usize * 3;
                                ((u16::from(img.data[si])
                                    + u16::from(img.data[si + 1])
                                    + u16::from(img.data[si + 2]))
                                    / 3) as u8
                            }
                        };
                        if cov > 0 {
                            let idx = y0 as usize * bw + x0 as usize;
                            grid[idx] = grid[idx].max(f32::from(cov) / 255.0);
                        }
                    }
                }
            }
        }

        // 3-pass separable box blur approximates a true smooth Gaussian kernel.
        let mut scratch = vec![0.0f32; bw * bh];
        for _ in 0..3 {
            box_blur_h(&grid, &mut scratch, bw, bh, radius);
            box_blur_v(&scratch, &mut grid, bw, bh, radius);
        }

        let top_y = center_y - t.height * 0.5;
        let (ox, oy) = map_point(self.transform, x, top_y);
        let dst_x0 = ox.round() as i32 - pad;
        let dst_y0 = oy.round() as i32 - pad;
        let (cx0, cy0, cx1, cy1) = self.current_phys_clip();
        let pw = self.pixmap.width() as i32;
        let ph = self.pixmap.height() as i32;
        let dst = self.pixmap.data_mut();
        let sr = ((rgb >> 16) & 255) as f32;
        let sg = ((rgb >> 8) & 255) as f32;
        let sb = (rgb & 255) as f32;
        let base_a = alpha.clamp(0.0, 1.0);

        for row in 0..bh as i32 {
            let py = dst_y0 + row;
            if py < cy0 || py >= cy1 || py < 0 || py >= ph {
                continue;
            }
            let row_off = row as usize * bw;
            for col in 0..bw as i32 {
                let px = dst_x0 + col;
                if px < cx0 || px >= cx1 || px < 0 || px >= pw {
                    continue;
                }
                let cov = grid[row_off + col as usize];
                if cov <= 0.002 {
                    continue;
                }
                blend_pixel_premul(dst, (py * pw + px) as usize * 4, sr, sg, sb, cov * base_a);
            }
        }
    }
}

pub struct Canvas {
    state: RefCell<SoftState>,
    pub width: f32,
    pub height: f32,
}

impl Canvas {
    pub fn new() -> Result<Self> {
        Ok(Self {
            state: RefCell::new(SoftState::new()?),
            width: 0.0,
            height: 0.0,
        })
    }

    /// Render a frame into the internal pixmap at physical pixel size `(phys_w, phys_h)`
    /// and DPI scale factor (`1.0` for 96 DPI).
    pub fn paint_frame(
        &mut self,
        phys_w: u32,
        phys_h: u32,
        scale: f32,
        draw: impl FnOnce(&mut Self) -> Result<()>,
    ) -> Result<()> {
        let scale = scale.max(0.5);
        self.width = phys_w as f32 / scale;
        self.height = phys_h as f32 / scale;
        self.state.borrow_mut().resize(phys_w, phys_h, scale)?;
        draw(self)
    }

    /// Copy rendered premultiplied RGBA pixels into a `softbuffer` 0x00RRGGBB slice.
    pub fn copy_to_xrgb(&self, dst: &mut [u32]) {
        let st = self.state.borrow();
        let src = st.pixmap.data();
        for (px, out) in src.as_chunks::<4>().0.iter().zip(dst.iter_mut()) {
            *out = (u32::from(px[0]) << 16) | (u32::from(px[1]) << 8) | u32::from(px[2]);
        }
    }

    pub fn clear(&self, c: Color) {
        self.state
            .borrow_mut()
            .pixmap
            .fill(skia_color(c.rgb, c.alpha));
    }

    pub fn fill_rect(&self, r: Rect, c: Color) {
        self.state.borrow_mut().fill_rect_inner(r, c);
    }

    pub fn push_scale(&mut self, cx: f32, cy: f32, sx: f32, sy: f32) {
        let mut st = self.state.borrow_mut();
        let prev = st.transform;
        st.transform_stack.push(prev);
        st.transform = prev
            .pre_translate(cx, cy)
            .pre_scale(sx, sy)
            .pre_translate(-cx, -cy);
    }

    pub fn pop_transform(&mut self) {
        let mut st = self.state.borrow_mut();
        let prev = st
            .transform_stack
            .pop()
            .unwrap_or_else(|| Transform::from_scale(st.scale, st.scale));
        st.transform = prev;
    }

    pub fn backdrop_cover(
        &self,
        pal: CoverPalette,
        phase: f32,
        bass: f32,
        motion: bool,
    ) -> Result<()> {
        let w = self.width;
        let h = self.height;
        let mut st = self.state.borrow_mut();
        if let Some(full) = SkiaRect::from_ltrb(0.0, 0.0, w, h)
            && let Some(shader) = LinearGradient::new(
                Point::from_xy(0.0, 0.0),
                Point::from_xy(w * 0.35, h),
                vec![
                    GradientStop::new(0.0, skia_color(pal.top, 1.0)),
                    GradientStop::new(1.0, skia_color(pal.bottom, 1.0)),
                ],
                SpreadMode::Pad,
                Transform::identity(),
            )
        {
            let paint = Paint {
                shader,
                blend_mode: BlendMode::Source,
                ..Default::default()
            };
            let st_ref = &mut *st;
            st_ref
                .pixmap
                .fill_rect(full, &paint, st_ref.transform, st_ref.clip_mask.as_ref());
        }

        let t = if motion { phase } else { 0.0 };
        let pulse = if motion { 1.0 + bass * 0.16 } else { 1.0 };
        st.radial_glow_inner(
            w * (0.24 + 0.06 * (t * 0.31).sin()),
            h * (0.34 + 0.07 * (t * 0.23).cos()),
            w * 0.56 * pulse,
            h * 0.62 * pulse,
            pal.glow_a,
            0.44,
        );
        st.radial_glow_inner(
            w * (0.78 + 0.07 * (t * 0.27 + 1.4).cos()),
            h * (0.64 + 0.08 * (t * 0.19 + 0.8).sin()),
            w * 0.54 * pulse,
            h * 0.58 * pulse,
            pal.glow_b,
            0.38,
        );
        st.radial_glow_inner(
            w * (0.52 + 0.05 * (t * 0.17 + 2.5).sin()),
            h * (0.16 + 0.05 * (t * 0.29).cos()),
            w * 0.48,
            h * 0.44,
            pal.accent,
            0.16 + bass * 0.08,
        );
        st.fill_rect_inner(rect(0.0, 0.0, w, h), Color::rgba(0x0b0b0e, 0.28));
        Ok(())
    }

    pub fn radial_glow(
        &self,
        cx: f32,
        cy: f32,
        rx: f32,
        ry: f32,
        color: u32,
        alpha: f32,
    ) -> Result<()> {
        self.state
            .borrow_mut()
            .radial_glow_inner(cx, cy, rx, ry, color, alpha);
        Ok(())
    }

    pub fn artwork_cached(
        &mut self,
        r: Rect,
        radius: f32,
        key: u64,
        side: u32,
        pixels: &[u8],
    ) -> Result<bool> {
        if pixels.len() != (side * side * 4) as usize || key == 0 {
            return Ok(false);
        }
        let mut st = self.state.borrow_mut();
        if !st.art_cache.contains_key(&key) {
            if st.art_cache.len() >= 96 {
                st.art_cache.clear();
            }
            let Some(mut pm) = Pixmap::new(side, side) else {
                return Ok(false);
            };
            // Incoming pixels are premultiplied BGRA; tiny-skia uses premultiplied RGBA.
            for (src, dst) in pixels
                .as_chunks::<4>()
                .0
                .iter()
                .zip(pm.data_mut().as_chunks_mut::<4>().0.iter_mut())
            {
                dst[0] = src[2];
                dst[1] = src[1];
                dst[2] = src[0];
                dst[3] = src[3];
            }
            st.art_cache.insert(key, pm);
        }

        let Some(round_path) = rounded_rect_path(r, radius) else {
            return Ok(false);
        };
        let pw = st.pixmap.width();
        let ph = st.pixmap.height();
        let Some(mut mask) = Mask::new(pw, ph) else {
            return Ok(false);
        };
        mask.fill_path(&round_path, FillRule::Winding, true, st.transform);
        if let Some(existing) = st.clip_mask.as_ref() {
            for (m, e) in mask.data_mut().iter_mut().zip(existing.data().iter()) {
                *m = ((u16::from(*m) * u16::from(*e) + 127) / 255) as u8;
            }
        }
        let dst_w = (r.right - r.left).max(1.0);
        let dst_h = (r.bottom - r.top).max(1.0);
        let sx = dst_w / side as f32;
        let sy = dst_h / side as f32;
        let img_tx = st.transform.pre_translate(r.left, r.top).pre_scale(sx, sy);
        let paint = PixmapPaint {
            opacity: 1.0,
            blend_mode: BlendMode::SourceOver,
            quality: FilterQuality::Bilinear,
        };
        let st_ref = &mut *st;
        if let Some(pm) = st_ref.art_cache.get(&key) {
            st_ref
                .pixmap
                .draw_pixmap(0, 0, pm.as_ref(), &paint, img_tx, Some(&mask));
            return Ok(true);
        }
        Ok(false)
    }

    pub fn draw_blurred_text(
        &self,
        t: &Text,
        x: f32,
        center_y: f32,
        color: u32,
        alpha: f32,
        blur_px: f32,
    ) -> Result<()> {
        if blur_px <= 0.35 || t.width <= 1.0 || t.height <= 1.0 {
            self.text_colored(t, x, center_y, color, alpha);
            return Ok(());
        }
        self.state
            .borrow_mut()
            .draw_blurred_text_inner(t, x, center_y, color, alpha, blur_px);
        Ok(())
    }

    pub fn pane(&self, r: Rect, radius: f32, color: u32, a: f32) {
        self.state.borrow_mut().pane_inner(r, radius, color, a);
    }

    pub fn pane_color(&self, r: Rect, radius: f32, c: Color) {
        self.pane(r, radius, c.rgb, c.alpha);
    }

    pub fn pane_outline(&self, r: Rect, radius: f32, c: Color, stroke_w: f32) {
        if c.alpha <= 0.001 || r.right <= r.left || r.bottom <= r.top {
            return;
        }
        let Some(path) = rounded_rect_path(r, radius) else {
            return;
        };
        let mut paint = Paint::default();
        paint.set_color(skia_color(c.rgb, c.alpha));
        paint.anti_alias = true;
        let stroke = Stroke {
            width: stroke_w,
            ..Default::default()
        };
        let mut st = self.state.borrow_mut();
        let tx = st.transform;
        let st_ref = &mut *st;
        st_ref
            .pixmap
            .stroke_path(&path, &paint, &stroke, tx, st_ref.clip_mask.as_ref());
    }

    pub fn shadow(&self, r: Rect, radius: f32, spread: i32, offset_y: f32, strength: f32) {
        let steps = spread.clamp(2, 20);
        let mut st = self.state.borrow_mut();
        for i in 1..=steps {
            let t = i as f32;
            let frac = 1.0 - t / (steps as f32 + 2.0);
            let expand = t * 1.15;
            st.pane_inner(
                Rect {
                    left: r.left - expand,
                    top: r.top + offset_y - expand * 0.65,
                    right: r.right + expand,
                    bottom: r.bottom + offset_y + expand,
                },
                radius + expand * 0.7,
                0x000000,
                strength * frac / steps as f32,
            );
        }
    }

    pub fn stroke_colored(&self, from: (f32, f32), to: (f32, f32), size: f32, color: u32, a: f32) {
        if a <= 0.001 {
            return;
        }
        let mut pb = PathBuilder::new();
        pb.move_to(from.0, from.1);
        pb.line_to(to.0, to.1);
        let Some(path) = pb.finish() else { return };
        let mut paint = Paint::default();
        paint.set_color(skia_color(color, a));
        paint.anti_alias = true;
        let stroke = Stroke {
            width: size,
            line_cap: LineCap::Round,
            line_join: LineJoin::Round,
            ..Default::default()
        };
        let mut st = self.state.borrow_mut();
        let tx = st.transform;
        let st_ref = &mut *st;
        st_ref
            .pixmap
            .stroke_path(&path, &paint, &stroke, tx, st_ref.clip_mask.as_ref());
    }

    pub fn stroke(&self, from: (f32, f32), to: (f32, f32), size: f32, a: f32) {
        self.stroke_colored(from, to, size, 0xffffff, a);
    }

    pub fn shape_colored(&self, points: &[(f32, f32)], color: u32, a: f32) -> Result<()> {
        if points.len() < 3 || a <= 0.001 {
            return Ok(());
        }
        let mut pb = PathBuilder::new();
        pb.move_to(points[0].0, points[0].1);
        for &(x, y) in &points[1..] {
            pb.line_to(x, y);
        }
        pb.close();
        if let Some(path) = pb.finish() {
            let mut paint = Paint::default();
            paint.set_color(skia_color(color, a));
            paint.anti_alias = true;
            self.state.borrow_mut().fill_path(&path, &paint);
        }
        Ok(())
    }

    pub fn shape(&self, points: &[(f32, f32)], a: f32) -> Result<()> {
        self.shape_colored(points, 0xffffff, a)
    }

    pub fn draw_qr(&self, r: Rect, side: usize, bits: &[bool]) {
        if side == 0 || bits.len() != side * side {
            return;
        }
        let mut st = self.state.borrow_mut();
        st.pane_inner(r, 14.0, 0xffffff, 1.0);
        let pad = 14.0;
        let inner = ((r.right - r.left).min(r.bottom - r.top) - pad * 2.0).max(16.0);
        let cell = inner / side as f32;
        let x0 = r.left + ((r.right - r.left) - inner) * 0.5;
        let y0 = r.top + ((r.bottom - r.top) - inner) * 0.5;
        for row in 0..side {
            for col in 0..side {
                if bits[row * side + col] {
                    st.fill_rect_inner(
                        rect(
                            x0 + col as f32 * cell,
                            y0 + row as f32 * cell,
                            cell + 0.35,
                            cell + 0.35,
                        ),
                        Color::hex(0x111114),
                    );
                }
            }
        }
    }

    pub fn clip(&self, r: Rect) {
        self.state.borrow_mut().push_clip(r);
    }

    pub fn pop(&self) {
        self.state.borrow_mut().pop_clip();
    }

    pub fn layout(&mut self, s: &str, size: f32, bold: bool) -> Result<Text> {
        self.layout_weight(s, size, if bold { 700 } else { 400 }, 65536.0)
    }

    pub fn layout_weight(
        &mut self,
        s: &str,
        size: f32,
        weight: u16,
        max_width: f32,
    ) -> Result<Text> {
        let key = (s.to_owned(), size.to_bits(), weight, max_width.to_bits());
        let mut st = self.state.borrow_mut();
        if !st.text_cache.contains_key(&key) {
            if st.text_cache.len() >= 1024 {
                st.text_cache.clear();
            }
            let metrics = Metrics::new(size.max(6.0), (size * 1.25).max(8.0));
            let mut buffer = Buffer::new(&mut st.font_system, metrics);
            buffer.set_wrap(
                &mut st.font_system,
                if max_width < 60000.0 {
                    Wrap::WordOrGlyph
                } else {
                    Wrap::None
                },
            );
            buffer.set_size(&mut st.font_system, Some(max_width), None);
            let attrs = Attrs::new()
                .family(Family::SansSerif)
                .weight(Weight(weight.min(700)));
            buffer.set_text(&mut st.font_system, s, attrs, Shaping::Advanced);
            buffer.shape_until_scroll(&mut st.font_system, false);

            let mut max_w = 0.0f32;
            let mut total_h = 0.0f32;
            let utf16_len = s.encode_utf16().count();
            let mut offsets = vec![0.0f32; utf16_len + 1];

            // Precompute byte -> utf16 code unit mapping for single-line karaoke indexing
            let mut byte_to_utf16 = vec![0usize; s.len() + 1];
            let mut u16_pos = 0usize;
            for (bi, ch) in s.char_indices() {
                byte_to_utf16[bi] = u16_pos;
                u16_pos += ch.len_utf16();
            }
            byte_to_utf16[s.len()] = u16_pos;

            let mut first_run = true;
            for run in buffer.layout_runs() {
                max_w = max_w.max(run.line_w);
                total_h = total_h.max(run.line_top + run.line_height);
                if first_run {
                    first_run = false;
                    for glyph in run.glyphs.iter() {
                        let start_u16 = *byte_to_utf16.get(glyph.start.min(s.len())).unwrap_or(&0);
                        let end_u16 = *byte_to_utf16
                            .get(glyph.end.min(s.len()))
                            .unwrap_or(&utf16_len);
                        if start_u16 < offsets.len() {
                            offsets[start_u16] = glyph.x;
                        }
                        if end_u16 < offsets.len() {
                            offsets[end_u16] = glyph.x + glyph.w;
                        }
                    }
                    // Monotonic fill for any multi-unit clusters
                    let mut last = 0.0f32;
                    for v in &mut offsets {
                        if *v < last {
                            *v = last;
                        } else {
                            last = *v;
                        }
                    }
                    if let Some(end) = offsets.last_mut() {
                        *end = run.line_w;
                    }
                }
            }
            if total_h <= 0.0 {
                total_h = metrics.line_height;
            }
            st.text_cache.insert(
                key.clone(),
                Text {
                    buffer: Arc::new(buffer),
                    utf16_offsets: Arc::new(offsets),
                    width: max_w,
                    height: total_h,
                },
            );
        }
        Ok(st.text_cache[&key].clone())
    }

    pub fn text_colored(&self, t: &Text, x: f32, center_y: f32, color: u32, a: f32) {
        self.state
            .borrow_mut()
            .draw_text_inner(t, x, center_y, color, a);
    }

    pub fn text(&self, t: &Text, x: f32, center_y: f32, a: f32) {
        self.text_colored(t, x, center_y, 0xffffff, a);
    }

    pub fn label(&mut self, s: &str, x: f32, y: f32, size: f32, bold: bool, a: f32) -> Result<()> {
        let t = self.layout(s, size, bold)?;
        self.text(&t, x, y, a);
        Ok(())
    }

    pub fn label_color(
        &mut self,
        s: &str,
        x: f32,
        y: f32,
        size: f32,
        weight: u16,
        c: Color,
    ) -> Result<f32> {
        let t = self.layout_weight(s, size, weight, 65536.0)?;
        self.text_colored(&t, x, y, c.rgb, c.alpha);
        Ok(t.width)
    }

    /// Save an isolated offscreen capture as BMP (or PNG when extension is `.png`).
    pub fn capture(
        &mut self,
        path: &Path,
        w: i32,
        h: i32,
        draw: impl FnOnce(&mut Self) -> Result<()>,
    ) -> Result<()> {
        if !(320..=7680).contains(&w) || !(240..=4320).contains(&h) {
            return Err("invalid capture dimensions".into());
        }
        self.paint_frame(w as u32, h as u32, 1.0, draw)?;
        let st = self.state.borrow();
        let rgba = st.pixmap.data();
        if path
            .extension()
            .and_then(|s| s.to_str())
            .is_some_and(|e| e.eq_ignore_ascii_case("png"))
        {
            // Unpremultiply for standard PNG output
            let mut straight = vec![0u8; rgba.len()];
            for (src, dst) in rgba
                .as_chunks::<4>()
                .0
                .iter()
                .zip(straight.as_chunks_mut::<4>().0.iter_mut())
            {
                let a = src[3];
                if a == 0 {
                    *dst = [0, 0, 0, 0];
                } else if a == 255 {
                    *dst = *src;
                } else {
                    let inv = 255.0 / f32::from(a);
                    dst[0] = (f32::from(src[0]) * inv).min(255.0) as u8;
                    dst[1] = (f32::from(src[1]) * inv).min(255.0) as u8;
                    dst[2] = (f32::from(src[2]) * inv).min(255.0) as u8;
                    dst[3] = a;
                }
            }
            let img = image::RgbaImage::from_raw(w as u32, h as u32, straight)
                .ok_or("invalid image buffer")?;
            let mut file = std::fs::File::create_new(path)?;
            image::DynamicImage::ImageRgba8(img).write_to(&mut file, image::ImageFormat::Png)?;
            return Ok(());
        }

        let length = (w * h * 4) as usize;
        let mut bgra = vec![0u8; length];
        for (src, dst) in rgba
            .as_chunks::<4>()
            .0
            .iter()
            .zip(bgra.as_chunks_mut::<4>().0.iter_mut())
        {
            dst[0] = src[2];
            dst[1] = src[1];
            dst[2] = src[0];
            dst[3] = src[3];
        }
        let mut header = [0u8; 54];
        header[..2].copy_from_slice(b"BM");
        for (i, n) in [
            (2, 54 + length as i32),
            (10, 54),
            (14, 40),
            (18, w),
            (22, -h),
            (26, 1 + (32 << 16)),
        ] {
            header[i..i + 4].copy_from_slice(&n.to_le_bytes());
        }
        let mut file = std::fs::File::create_new(path)?;
        file.write_all(&header)?;
        file.write_all(&bgra)?;
        Ok(())
    }
}

fn load_bundled_fonts(fs: &mut FontSystem) {
    let mut dirs = Vec::new();
    if let Ok(exe) = std::env::current_exe()
        && let Some(parent) = exe.parent()
    {
        dirs.push(parent.join("fonts"));
        dirs.push(parent.join("../share/cloudy-rs/fonts"));
    }
    dirs.push(PathBuf::from("/usr/share/cloudy-rs/fonts"));
    dirs.push(PathBuf::from("resources/fonts"));
    for dir in dirs {
        if let Ok(entries) = std::fs::read_dir(&dir) {
            for entry in entries.flatten() {
                let p = entry.path();
                if p.extension()
                    .and_then(|s| s.to_str())
                    .is_some_and(|e| e.eq_ignore_ascii_case("ttf") || e.eq_ignore_ascii_case("otf"))
                {
                    let _ = fs.db_mut().load_font_file(&p);
                }
            }
        }
    }
}

fn skia_color(rgb: u32, a: f32) -> SkiaColor {
    SkiaColor::from_rgba(
        ((rgb >> 16) & 255) as f32 / 255.0,
        ((rgb >> 8) & 255) as f32 / 255.0,
        (rgb & 255) as f32 / 255.0,
        a.clamp(0.0, 1.0),
    )
    .unwrap_or(SkiaColor::TRANSPARENT)
}

fn map_point(tx: Transform, x: f32, y: f32) -> (f32, f32) {
    (tx.sx * x + tx.kx * y + tx.tx, tx.ky * x + tx.sy * y + tx.ty)
}

fn rounded_rect_path(r: Rect, radius: f32) -> Option<SkiaPath> {
    let w = r.right - r.left;
    let h = r.bottom - r.top;
    if w <= 0.0 || h <= 0.0 {
        return None;
    }
    let rad = radius.clamp(0.0, (w * 0.5).min(h * 0.5));
    if rad <= 0.1 {
        let sk = SkiaRect::from_ltrb(r.left, r.top, r.right, r.bottom)?;
        return Some(PathBuilder::from_rect(sk));
    }
    const K: f32 = 0.552_284_8;
    let c = rad * K;
    let mut pb = PathBuilder::new();
    pb.move_to(r.left + rad, r.top);
    pb.line_to(r.right - rad, r.top);
    pb.cubic_to(
        r.right - rad + c,
        r.top,
        r.right,
        r.top + rad - c,
        r.right,
        r.top + rad,
    );
    pb.line_to(r.right, r.bottom - rad);
    pb.cubic_to(
        r.right,
        r.bottom - rad + c,
        r.right - rad + c,
        r.bottom,
        r.right - rad,
        r.bottom,
    );
    pb.line_to(r.left + rad, r.bottom);
    pb.cubic_to(
        r.left + rad - c,
        r.bottom,
        r.left,
        r.bottom - rad + c,
        r.left,
        r.bottom - rad,
    );
    pb.line_to(r.left, r.top + rad);
    pb.cubic_to(
        r.left,
        r.top + rad - c,
        r.left + rad - c,
        r.top,
        r.left + rad,
        r.top,
    );
    pb.close();
    pb.finish()
}

#[inline]
fn blend_pixel_premul(dst: &mut [u8], idx: usize, sr: f32, sg: f32, sb: f32, sa: f32) {
    let inv = 1.0 - sa;
    let dr = f32::from(dst[idx]);
    let dg = f32::from(dst[idx + 1]);
    let db = f32::from(dst[idx + 2]);
    let da = f32::from(dst[idx + 3]);
    dst[idx] = (sr * sa + dr * inv).clamp(0.0, 255.0) as u8;
    dst[idx + 1] = (sg * sa + dg * inv).clamp(0.0, 255.0) as u8;
    dst[idx + 2] = (sb * sa + db * inv).clamp(0.0, 255.0) as u8;
    dst[idx + 3] = (sa * 255.0 + da * inv).clamp(0.0, 255.0) as u8;
}

fn box_blur_h(src: &[f32], dst: &mut [f32], w: usize, h: usize, r: usize) {
    let inv = 1.0 / (2 * r + 1) as f32;
    for y in 0..h {
        let row = y * w;
        let mut acc = 0.0f32;
        for dx in 0..=r {
            acc += src[row + dx.min(w - 1)];
        }
        acc += src[row] * r as f32;
        for x in 0..w {
            dst[row + x] = acc * inv;
            let add_x = (x + r + 1).min(w - 1);
            let sub_x = x.saturating_sub(r);
            acc += src[row + add_x] - src[row + sub_x];
        }
    }
}

fn box_blur_v(src: &[f32], dst: &mut [f32], w: usize, h: usize, r: usize) {
    let inv = 1.0 / (2 * r + 1) as f32;
    for x in 0..w {
        let mut acc = 0.0f32;
        for dy in 0..=r {
            acc += src[dy.min(h - 1) * w + x];
        }
        acc += src[x] * r as f32;
        for y in 0..h {
            dst[y * w + x] = acc * inv;
            let add_y = (y + r + 1).min(h - 1);
            let sub_y = y.saturating_sub(r);
            acc += src[add_y * w + x] - src[sub_y * w + x];
        }
    }
}
