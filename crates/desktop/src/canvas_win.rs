//! Windows Direct2D & DirectWrite rendering backend shared by live Win32 windows,
//! floating desktop lyrics, and isolated offscreen captures.
use crate::{
    art::CoverPalette,
    canvas::{Rect, rect},
    theme::Color,
};
use cloudy_playback::Result;
use std::{collections::HashMap, io::Write, mem::ManuallyDrop, path::Path};
use windows::{
    Foundation::Numerics::Matrix3x2,
    Win32::{
        Foundation::*,
        Graphics::{
            Direct2D::{Common::*, *},
            DirectWrite::*,
            Dxgi::Common::*,
            Gdi::*,
        },
    },
    core::{Interface, PCWSTR, w},
};

type Point = D2D_POINT_2F;

fn d2d_rect(r: Rect) -> D2D_RECT_F {
    D2D_RECT_F {
        left: r.left,
        top: r.top,
        right: r.right,
        bottom: r.bottom,
    }
}

fn d2d_color(v: u32, a: f32) -> D2D1_COLOR_F {
    D2D1_COLOR_F {
        r: ((v >> 16) & 255) as f32 / 255.,
        g: ((v >> 8) & 255) as f32 / 255.,
        b: (v & 255) as f32 / 255.,
        a: a.clamp(0., 1.),
    }
}

pub struct Text {
    layout: IDWriteTextLayout,
    pub width: f32,
    pub height: f32,
}

impl Text {
    pub fn offset(&self, index: usize) -> f32 {
        let (mut x, mut y) = (0., 0.);
        let mut metric = DWRITE_HIT_TEST_METRICS::default();
        // SAFETY: the text layout is live and owns the string, all outputs are local.
        unsafe {
            self.layout
                .HitTestTextPosition(index as u32, false, &mut x, &mut y, &mut metric)
        }
        .map_or(self.width, |_| x)
    }
}

pub struct Canvas {
    factory: ID2D1Factory,
    dwrite: IDWriteFactory,
    target: ID2D1DCRenderTarget,
    brush: ID2D1SolidColorBrush,
    cache: HashMap<(String, u32, u16, u32), Text>,
    bitmaps: HashMap<u64, ID2D1Bitmap>,
    transform_stack: Vec<Matrix3x2>,
    pub width: f32,
    pub height: f32,
}

impl Canvas {
    pub fn new() -> Result<Self> {
        // SAFETY: COM is initialized by the window thread and all graphics objects stay on it.
        unsafe {
            let factory: ID2D1Factory = D2D1CreateFactory(D2D1_FACTORY_TYPE_SINGLE_THREADED, None)?;
            let dwrite = DWriteCreateFactory(DWRITE_FACTORY_TYPE_SHARED)?;
            let target = factory.CreateDCRenderTarget(&D2D1_RENDER_TARGET_PROPERTIES {
                pixelFormat: D2D1_PIXEL_FORMAT {
                    format: DXGI_FORMAT_B8G8R8A8_UNORM,
                    alphaMode: D2D1_ALPHA_MODE_PREMULTIPLIED,
                },
                dpiX: 96.,
                dpiY: 96.,
                ..Default::default()
            })?;
            let brush = target.CreateSolidColorBrush(&d2d_color(0xffffff, 1.), None)?;
            target.SetTextAntialiasMode(D2D1_TEXT_ANTIALIAS_MODE_GRAYSCALE);
            Ok(Self {
                factory,
                dwrite,
                target,
                brush,
                cache: HashMap::new(),
                bitmaps: HashMap::new(),
                transform_stack: Vec::new(),
                width: 0.,
                height: 0.,
            })
        }
    }

    pub fn paint(
        &mut self,
        dc: HDC,
        r: RECT,
        dpi: f32,
        draw: impl FnOnce(&mut Self) -> Result<()>,
    ) -> Result<()> {
        self.width = r.right as f32 * 96. / dpi;
        self.height = r.bottom as f32 * 96. / dpi;
        self.transform_stack.clear();
        // SAFETY: the caller owns the DC throughout the paired BeginDraw/EndDraw.
        unsafe {
            self.target.BindDC(dc, &r)?;
            self.target.SetDpi(dpi, dpi);
            self.target.BeginDraw();
            self.target.SetTransform(&Matrix3x2::identity());
            let result = draw(self);
            self.target.EndDraw(None, None)?;
            result
        }
    }

    pub fn clear(&self, c: Color) {
        unsafe {
            self.target.Clear(Some(&d2d_color(c.rgb, c.alpha)));
        }
    }

    pub fn fill_rect(&self, r: Rect, c: Color) {
        if c.alpha <= 0.001 {
            return;
        }
        unsafe {
            self.target
                .FillRectangle(&d2d_rect(r), self.ink(c.rgb, c.alpha));
        }
    }

    pub fn push_scale(&mut self, cx: f32, cy: f32, sx: f32, sy: f32) {
        let mut prev = Matrix3x2::identity();
        unsafe {
            self.target.GetTransform(&mut prev);
        }
        self.transform_stack.push(prev);
        let scale = Matrix3x2 {
            M11: sx,
            M12: 0.0,
            M21: 0.0,
            M22: sy,
            M31: cx - cx * sx,
            M32: cy - cy * sy,
        };
        let next = mul_m3x2(scale, prev);
        unsafe {
            self.target.SetTransform(&next);
        }
    }

    pub fn pop_transform(&mut self) {
        let prev = self
            .transform_stack
            .pop()
            .unwrap_or_else(Matrix3x2::identity);
        unsafe {
            self.target.SetTransform(&prev);
        }
    }

    /// Atmospheric cover-color backdrop with smooth drifting silk glows & bass pulse.
    pub fn backdrop_cover(
        &self,
        pal: CoverPalette,
        phase: f32,
        bass: f32,
        motion: bool,
    ) -> Result<()> {
        let w = self.width;
        let h = self.height;
        unsafe {
            let stops = self.target.CreateGradientStopCollection(
                &[
                    D2D1_GRADIENT_STOP {
                        position: 0.,
                        color: d2d_color(pal.top, 1.),
                    },
                    D2D1_GRADIENT_STOP {
                        position: 1.,
                        color: d2d_color(pal.bottom, 1.),
                    },
                ],
                D2D1_GAMMA_2_2,
                D2D1_EXTEND_MODE_CLAMP,
            )?;
            let linear = self.target.CreateLinearGradientBrush(
                &D2D1_LINEAR_GRADIENT_BRUSH_PROPERTIES {
                    startPoint: Point { x: 0., y: 0. },
                    endPoint: Point { x: w * 0.35, y: h },
                },
                None,
                &stops,
            )?;
            self.target
                .FillRectangle(&d2d_rect(rect(0., 0., w, h)), &linear);
        }

        let t = if motion { phase } else { 0.0 };
        let pulse = if motion { 1.0 + bass * 0.16 } else { 1.0 };
        self.radial_glow(
            w * (0.24 + 0.06 * (t * 0.31).sin()),
            h * (0.34 + 0.07 * (t * 0.23).cos()),
            w * 0.56 * pulse,
            h * 0.62 * pulse,
            pal.glow_a,
            0.44,
        )?;
        self.radial_glow(
            w * (0.78 + 0.07 * (t * 0.27 + 1.4).cos()),
            h * (0.64 + 0.08 * (t * 0.19 + 0.8).sin()),
            w * 0.54 * pulse,
            h * 0.58 * pulse,
            pal.glow_b,
            0.38,
        )?;
        self.radial_glow(
            w * (0.52 + 0.05 * (t * 0.17 + 2.5).sin()),
            h * (0.16 + 0.05 * (t * 0.29).cos()),
            w * 0.48,
            h * 0.44,
            pal.accent,
            0.16 + bass * 0.08,
        )?;
        self.fill_rect(rect(0., 0., w, h), Color::rgba(0x0b0b0e, 0.28));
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
        if alpha <= 0.002 || rx <= 1.0 || ry <= 1.0 {
            return Ok(());
        }
        unsafe {
            let stops = self.target.CreateGradientStopCollection(
                &[
                    D2D1_GRADIENT_STOP {
                        position: 0.0,
                        color: d2d_color(color, alpha),
                    },
                    D2D1_GRADIENT_STOP {
                        position: 0.52,
                        color: d2d_color(color, alpha * 0.36),
                    },
                    D2D1_GRADIENT_STOP {
                        position: 1.0,
                        color: d2d_color(color, 0.0),
                    },
                ],
                D2D1_GAMMA_2_2,
                D2D1_EXTEND_MODE_CLAMP,
            )?;
            let brush = self.target.CreateRadialGradientBrush(
                &D2D1_RADIAL_GRADIENT_BRUSH_PROPERTIES {
                    center: Point { x: cx, y: cy },
                    gradientOriginOffset: Point { x: 0., y: 0. },
                    radiusX: rx,
                    radiusY: ry,
                },
                None,
                &stops,
            )?;
            self.target.FillEllipse(
                &D2D1_ELLIPSE {
                    point: Point { x: cx, y: cy },
                    radiusX: rx,
                    radiusY: ry,
                },
                &brush,
            );
        }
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
        let dr = d2d_rect(r);
        unsafe {
            if !self.bitmaps.contains_key(&key) {
                if self.bitmaps.len() >= 96 {
                    self.bitmaps.clear();
                }
                let bmp = self.target.CreateBitmap(
                    D2D_SIZE_U {
                        width: side,
                        height: side,
                    },
                    Some(pixels.as_ptr().cast()),
                    4 * side,
                    &D2D1_BITMAP_PROPERTIES {
                        pixelFormat: D2D1_PIXEL_FORMAT {
                            format: DXGI_FORMAT_B8G8R8A8_UNORM,
                            alphaMode: D2D1_ALPHA_MODE_PREMULTIPLIED,
                        },
                        dpiX: 96.,
                        dpiY: 96.,
                    },
                )?;
                self.bitmaps.insert(key, bmp);
            }
            if let Some(bmp) = self.bitmaps.get(&key) {
                let mask = self
                    .factory
                    .CreateRoundedRectangleGeometry(&D2D1_ROUNDED_RECT {
                        rect: dr,
                        radiusX: radius,
                        radiusY: radius,
                    })?;
                let layer = self.target.CreateLayer(None)?;
                let mut params = D2D1_LAYER_PARAMETERS {
                    contentBounds: dr,
                    geometricMask: ManuallyDrop::new(Some(mask.cast()?)),
                    opacity: 1.,
                    maskTransform: Matrix3x2::identity(),
                    ..Default::default()
                };
                self.target.PushLayer(&params, &layer);
                self.target.DrawBitmap(
                    bmp,
                    Some(&dr),
                    1.,
                    D2D1_BITMAP_INTERPOLATION_MODE_LINEAR,
                    None,
                );
                self.target.PopLayer();
                ManuallyDrop::drop(&mut params.geometricMask);
                return Ok(true);
            }
        }
        Ok(false)
    }

    /// Smooth depth-of-field blur for Apple Music lyrics using an offscreen
    /// downsampled Direct2D compatible bitmap target blitted back with bilinear
    /// interpolation.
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
        let pad = (blur_px * 2.2).ceil().max(6.0);
        let logical_w = (t.width + pad * 2.0).min(1600.0);
        let logical_h = (t.height + pad * 2.0).min(320.0);
        let down = (1.0 / (1.0 + blur_px * 0.62)).clamp(0.14, 0.72);
        let pw = (logical_w * down).round().max(8.0) as u32;
        let ph = (logical_h * down).round().max(4.0) as u32;

        unsafe {
            let compat = self.target.CreateCompatibleRenderTarget(
                Some(&D2D_SIZE_F {
                    width: logical_w,
                    height: logical_h,
                }),
                Some(&D2D_SIZE_U {
                    width: pw,
                    height: ph,
                }),
                Some(&D2D1_PIXEL_FORMAT {
                    format: DXGI_FORMAT_B8G8R8A8_UNORM,
                    alphaMode: D2D1_ALPHA_MODE_PREMULTIPLIED,
                }),
                D2D1_COMPATIBLE_RENDER_TARGET_OPTIONS_NONE,
            )?;
            let brush = compat.CreateSolidColorBrush(&d2d_color(color, 1.0), None)?;
            compat.SetTextAntialiasMode(D2D1_TEXT_ANTIALIAS_MODE_GRAYSCALE);
            compat.BeginDraw();
            compat.Clear(Some(&D2D1_COLOR_F {
                r: 0.,
                g: 0.,
                b: 0.,
                a: 0.,
            }));
            compat.DrawTextLayout(
                Point { x: pad, y: pad },
                &t.layout,
                &brush,
                D2D1_DRAW_TEXT_OPTIONS_NO_SNAP,
            );
            compat.EndDraw(None, None)?;
            let bmp = compat.GetBitmap()?;
            let dst = d2d_rect(rect(
                x - pad,
                center_y - t.height / 2.0 - pad,
                logical_w,
                logical_h,
            ));
            self.target.DrawBitmap(
                &bmp,
                Some(&dst),
                alpha.clamp(0.0, 1.0),
                D2D1_BITMAP_INTERPOLATION_MODE_LINEAR,
                None,
            );
        }
        Ok(())
    }

    fn ink(&self, color: u32, alpha: f32) -> &ID2D1SolidColorBrush {
        unsafe {
            self.brush.SetColor(&d2d_color(color, alpha.clamp(0., 1.)));
        }
        &self.brush
    }

    pub fn pane(&self, r: Rect, radius: f32, color: u32, a: f32) {
        if a <= 0.001 {
            return;
        }
        unsafe {
            self.target.FillRoundedRectangle(
                &D2D1_ROUNDED_RECT {
                    rect: d2d_rect(r),
                    radiusX: radius,
                    radiusY: radius,
                },
                self.ink(color, a),
            );
        }
    }

    pub fn pane_color(&self, r: Rect, radius: f32, c: Color) {
        self.pane(r, radius, c.rgb, c.alpha);
    }

    pub fn pane_outline(&self, r: Rect, radius: f32, c: Color, stroke: f32) {
        if c.alpha <= 0.001 {
            return;
        }
        unsafe {
            self.target.DrawRoundedRectangle(
                &D2D1_ROUNDED_RECT {
                    rect: d2d_rect(r),
                    radiusX: radius,
                    radiusY: radius,
                },
                self.ink(c.rgb, c.alpha),
                stroke,
                None,
            );
        }
    }

    pub fn shadow(&self, r: Rect, radius: f32, spread: i32, offset_y: f32, strength: f32) {
        let steps = spread.clamp(2, 24);
        for i in 1..=steps {
            let t = i as f32;
            let frac = 1.0 - t / (steps as f32 + 2.0);
            let expand = t * 1.15;
            self.pane(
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
        unsafe {
            self.target.DrawLine(
                Point {
                    x: from.0,
                    y: from.1,
                },
                Point { x: to.0, y: to.1 },
                self.ink(color, a),
                size,
                None,
            );
        }
    }

    pub fn stroke(&self, from: (f32, f32), to: (f32, f32), size: f32, a: f32) {
        self.stroke_colored(from, to, size, 0xffffff, a);
    }

    pub fn shape_colored(&self, points: &[(f32, f32)], color: u32, a: f32) -> Result<()> {
        if points.len() < 3 || a <= 0.001 {
            return Ok(());
        }
        let pts: Vec<_> = points.iter().map(|&(x, y)| Point { x, y }).collect();
        unsafe {
            let path = self.factory.CreatePathGeometry()?;
            let sink = path.Open()?;
            sink.BeginFigure(pts[0], D2D1_FIGURE_BEGIN_FILLED);
            sink.AddLines(&pts[1..]);
            sink.EndFigure(D2D1_FIGURE_END_CLOSED);
            sink.Close()?;
            self.target.FillGeometry(&path, self.ink(color, a), None);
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
        self.pane(r, 14.0, 0xffffff, 1.0);
        let pad = 14.0;
        let inner = ((r.right - r.left).min(r.bottom - r.top) - pad * 2.0).max(16.0);
        let cell = inner / side as f32;
        let x0 = r.left + ((r.right - r.left) - inner) * 0.5;
        let y0 = r.top + ((r.bottom - r.top) - inner) * 0.5;
        for row in 0..side {
            for col in 0..side {
                if bits[row * side + col] {
                    self.fill_rect(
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
        unsafe {
            self.target
                .PushAxisAlignedClip(&d2d_rect(r), D2D1_ANTIALIAS_MODE_PER_PRIMITIVE);
        }
    }

    pub fn pop(&self) {
        unsafe {
            self.target.PopAxisAlignedClip();
        }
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
        if !self.cache.contains_key(&key) {
            if self.cache.len() >= 1024 {
                self.cache.clear();
            }
            let family: PCWSTR = w!("Microsoft YaHei UI");
            unsafe {
                let format = self.dwrite.CreateTextFormat(
                    family,
                    None,
                    DWRITE_FONT_WEIGHT(weight as i32),
                    DWRITE_FONT_STYLE_NORMAL,
                    DWRITE_FONT_STRETCH_NORMAL,
                    size,
                    w!("zh-CN"),
                )?;
                let wrap = if max_width < 60000.0 {
                    DWRITE_WORD_WRAPPING_WRAP
                } else {
                    DWRITE_WORD_WRAPPING_NO_WRAP
                };
                format.SetWordWrapping(wrap)?;
                let utf16: Vec<_> = s.encode_utf16().collect();
                let layout = self
                    .dwrite
                    .CreateTextLayout(&utf16, &format, max_width, 512.)?;
                let mut metrics = DWRITE_TEXT_METRICS::default();
                layout.GetMetrics(&mut metrics)?;
                self.cache.insert(
                    key.clone(),
                    Text {
                        layout,
                        width: metrics.width,
                        height: metrics.height,
                    },
                );
            }
        }
        let t = &self.cache[&key];
        Ok(Text {
            layout: t.layout.clone(),
            width: t.width,
            height: t.height,
        })
    }

    pub fn text_colored(&self, t: &Text, x: f32, center_y: f32, color: u32, a: f32) {
        if a <= 0.001 {
            return;
        }
        unsafe {
            self.target.DrawTextLayout(
                Point {
                    x,
                    y: center_y - t.height / 2.,
                },
                &t.layout,
                self.ink(color, a),
                D2D1_DRAW_TEXT_OPTIONS_NO_SNAP,
            );
        }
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
        let length = (w * h * 4) as usize;
        let bi = BITMAPINFO {
            bmiHeader: BITMAPINFOHEADER {
                biSize: 40,
                biWidth: w,
                biHeight: -h,
                biPlanes: 1,
                biBitCount: 32,
                biCompression: BI_RGB.0,
                ..Default::default()
            },
            ..Default::default()
        };
        unsafe {
            let dc = CreateCompatibleDC(None);
            if dc.0 == 0 {
                return Err(windows::core::Error::from_win32().into());
            }
            let mut ptr = std::ptr::null_mut();
            let bmp = match CreateDIBSection(dc, &bi, DIB_RGB_COLORS, &mut ptr, None, 0) {
                Ok(b) => b,
                Err(e) => {
                    let _ = DeleteDC(dc);
                    return Err(e.into());
                }
            };
            let old = SelectObject(dc, bmp);
            let result = (|| -> Result<()> {
                self.paint(
                    dc,
                    RECT {
                        right: w,
                        bottom: h,
                        ..Default::default()
                    },
                    96.,
                    draw,
                )?;
                let _ = GdiFlush();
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
                let pixels = std::slice::from_raw_parts(ptr.cast::<u8>(), length);
                let mut file = std::fs::File::create_new(path)?;
                file.write_all(&header)?;
                file.write_all(pixels)?;
                Ok(())
            })();
            let _ = SelectObject(dc, old);
            let _ = DeleteObject(bmp);
            let _ = DeleteDC(dc);
            result
        }
    }
}

fn mul_m3x2(a: Matrix3x2, b: Matrix3x2) -> Matrix3x2 {
    Matrix3x2 {
        M11: a.M11 * b.M11 + a.M12 * b.M21,
        M12: a.M11 * b.M12 + a.M12 * b.M22,
        M21: a.M21 * b.M11 + a.M22 * b.M21,
        M22: a.M21 * b.M12 + a.M22 * b.M22,
        M31: a.M31 * b.M11 + a.M32 * b.M21 + b.M31,
        M32: a.M31 * b.M12 + a.M32 * b.M22 + b.M32,
    }
}
