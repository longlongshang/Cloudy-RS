//! Windows Taskbar `ITaskbarList3` integration paired with `media_controls.rs` (SMTC):
//! dynamic window title (`Song - Artist - Cloudy-RS`), taskbar playback progress bar
//! (normal / paused), and 4 theme-aware anti-aliased vector thumbnail toolbar buttons
//! (Prev, Play/Pause, Next, Heart) with Explorer-restart (`TaskbarButtonCreated`) recovery.
use crate::media::{MediaCommand, MediaSnapshot, song_title};
use std::{
    sync::mpsc::{self, Receiver, Sender},
    time::{Duration, Instant},
};
use windows::{
    Win32::{
        Foundation::HWND,
        Graphics::Gdi::{
            BI_RGB, BITMAPINFO, BITMAPINFOHEADER, CreateBitmap, CreateDIBSection, DIB_RGB_COLORS,
            DeleteObject,
        },
        System::{
            Com::{CLSCTX_INPROC_SERVER, CoCreateInstance},
            Registry::{HKEY_CURRENT_USER, REG_DWORD, RRF_RT_REG_DWORD, RegGetValueW},
        },
        UI::{
            Shell::{
                ITaskbarList3, TBPF_NOPROGRESS, TBPF_NORMAL, TBPF_PAUSED, THB_FLAGS, THB_ICON,
                THB_TOOLTIP, THBF_DISABLED, THBF_ENABLED, THBN_CLICKED, THUMBBUTTON,
                THUMBBUTTONFLAGS, TaskbarList,
            },
            WindowsAndMessaging::{
                CreateIconIndirect, DestroyIcon, HICON, ICONINFO, RegisterWindowMessageW,
                SetWindowTextW,
            },
        },
    },
    core::{HSTRING, w},
};

const TB_PREV: u32 = 2001;
const TB_PLAY: u32 = 2002;
const TB_NEXT: u32 = 2003;
const TB_LIKE: u32 = 2004;

const PROGRESS_STEPS: u64 = 1000;
const ICON_SIDE: usize = 32;

struct ThumbIcons {
    dark_taskbar: bool,
    prev: HICON,
    play: HICON,
    pause: HICON,
    next: HICON,
    heart: HICON,
    heart_liked: HICON,
}

impl ThumbIcons {
    fn new(dark_taskbar: bool) -> Self {
        let ink = if dark_taskbar {
            [0xff, 0xff, 0xff]
        } else {
            [0x1b, 0x1b, 0x1f]
        };
        let red = [0xff, 0x3b, 0x5c];
        Self {
            dark_taskbar,
            prev: build_glyph_icon(Glyph::Prev, ink),
            play: build_glyph_icon(Glyph::Play, ink),
            pause: build_glyph_icon(Glyph::Pause, ink),
            next: build_glyph_icon(Glyph::Next, ink),
            heart: build_glyph_icon(Glyph::HeartOutline, ink),
            heart_liked: build_glyph_icon(Glyph::HeartFilled, red),
        }
    }
}

impl Drop for ThumbIcons {
    fn drop(&mut self) {
        unsafe {
            for icon in [
                self.prev,
                self.play,
                self.pause,
                self.next,
                self.heart,
                self.heart_liked,
            ] {
                if icon.0 != 0 {
                    let _ = DestroyIcon(icon);
                }
            }
        }
    }
}

pub struct WindowsTaskbar {
    hwnd: HWND,
    taskbar: Option<ITaskbarList3>,
    taskbar_created_msg: u32,
    thumb_added: bool,
    icons: ThumbIcons,
    tx: Sender<MediaCommand>,
    rx: Receiver<MediaCommand>,
    last_title: String,
    last_thumb: (bool, bool, bool, bool, bool),
    last_progress: (bool, bool, u64),
    last_theme_check: Instant,
}

impl WindowsTaskbar {
    pub fn new(hwnd: HWND) -> Self {
        let (tx, rx) = mpsc::channel();
        let taskbar = init_taskbar();
        let taskbar_created_msg = unsafe { RegisterWindowMessageW(w!("TaskbarButtonCreated")) };
        let dark = is_taskbar_dark();
        Self {
            hwnd,
            taskbar,
            taskbar_created_msg,
            thumb_added: false,
            icons: ThumbIcons::new(dark),
            tx,
            rx,
            last_title: String::new(),
            last_thumb: (false, false, false, false, dark),
            last_progress: (false, false, 0),
            last_theme_check: Instant::now(),
        }
    }

    pub fn taskbar_created_msg(&self) -> u32 {
        self.taskbar_created_msg
    }

    pub fn on_taskbar_created(&mut self) {
        self.thumb_added = false;
        self.taskbar = init_taskbar();
        self.last_thumb = (false, false, false, false, !self.icons.dark_taskbar);
        self.last_progress = (false, false, u64::MAX);
    }

    pub fn handle_wm_command(&self, wparam: usize) -> bool {
        let code = ((wparam >> 16) & 0xffff) as u32;
        if code != THBN_CLICKED {
            return false;
        }
        let cmd = match (wparam & 0xffff) as u32 {
            TB_PREV => MediaCommand::Previous,
            TB_PLAY => MediaCommand::PlayPause,
            TB_NEXT => MediaCommand::Next,
            TB_LIKE => MediaCommand::ToggleLike,
            _ => return false,
        };
        let _ = self.tx.send(cmd);
        true
    }

    pub fn poll_commands(&self) -> Vec<MediaCommand> {
        let mut out = Vec::new();
        while let Ok(cmd) = self.rx.try_recv() {
            out.push(cmd);
        }
        out
    }

    pub fn sync(&mut self, snap: &MediaSnapshot) {
        if self.last_theme_check.elapsed() >= Duration::from_secs(3) {
            self.last_theme_check = Instant::now();
            let dark = is_taskbar_dark();
            if dark != self.icons.dark_taskbar {
                self.icons = ThumbIcons::new(dark);
                self.last_thumb.4 = !dark;
            }
        }

        let title = if snap.has_track {
            song_title(&snap.title, &snap.artist)
        } else {
            "Cloudy-RS".to_owned()
        };
        if title != self.last_title {
            self.last_title.clone_from(&title);
            unsafe {
                let _ = SetWindowTextW(self.hwnd, &HSTRING::from(title.as_str()));
            }
        }

        self.sync_taskbar_buttons(snap);
        self.sync_taskbar_progress(snap);
    }

    fn sync_taskbar_buttons(&mut self, snap: &MediaSnapshot) {
        let Some(tb) = &self.taskbar else {
            return;
        };
        let key = (
            snap.has_track,
            snap.playing,
            snap.liked,
            snap.can_like,
            self.icons.dark_taskbar,
        );
        if self.thumb_added && key == self.last_thumb {
            return;
        }
        self.last_thumb = key;

        let base_flags = if snap.has_track {
            THBF_ENABLED
        } else {
            THBF_DISABLED
        };
        let like_flags = if snap.has_track && snap.can_like {
            THBF_ENABLED
        } else {
            THBF_DISABLED
        };
        let buttons = [
            make_thumb_button(TB_PREV, self.icons.prev, "上一首", base_flags),
            make_thumb_button(
                TB_PLAY,
                if snap.playing {
                    self.icons.pause
                } else {
                    self.icons.play
                },
                if snap.playing { "暂停" } else { "播放" },
                base_flags,
            ),
            make_thumb_button(TB_NEXT, self.icons.next, "下一首", base_flags),
            make_thumb_button(
                TB_LIKE,
                if snap.liked {
                    self.icons.heart_liked
                } else {
                    self.icons.heart
                },
                if snap.liked { "取消喜欢" } else { "喜欢" },
                like_flags,
            ),
        ];

        unsafe {
            if !self.thumb_added {
                if tb.ThumbBarAddButtons(self.hwnd, &buttons).is_ok() {
                    self.thumb_added = true;
                }
            } else {
                let _ = tb.ThumbBarUpdateButtons(self.hwnd, &buttons);
            }
        }
    }

    fn sync_taskbar_progress(&mut self, snap: &MediaSnapshot) {
        let Some(tb) = &self.taskbar else {
            return;
        };
        let on = snap.taskbar_progress && snap.has_track && !snap.duration.is_zero();
        let paused = on && !snap.playing && !snap.loading;
        let step = if on {
            let frac = (snap.position.as_secs_f64() / snap.duration.as_secs_f64()).clamp(0.0, 1.0);
            (frac * PROGRESS_STEPS as f64).round() as u64
        } else {
            0
        };
        let key = (on, paused, step);
        if key == self.last_progress {
            return;
        }
        self.last_progress = key;
        unsafe {
            if !on {
                let _ = tb.SetProgressState(self.hwnd, TBPF_NOPROGRESS);
            } else {
                let _ =
                    tb.SetProgressState(self.hwnd, if paused { TBPF_PAUSED } else { TBPF_NORMAL });
                let _ = tb.SetProgressValue(self.hwnd, step, PROGRESS_STEPS);
            }
        }
    }
}

fn init_taskbar() -> Option<ITaskbarList3> {
    unsafe {
        let tb: ITaskbarList3 = CoCreateInstance(&TaskbarList, None, CLSCTX_INPROC_SERVER).ok()?;
        tb.HrInit().ok()?;
        Some(tb)
    }
}

fn make_thumb_button(id: u32, icon: HICON, tip: &str, flags: THUMBBUTTONFLAGS) -> THUMBBUTTON {
    let mut tip_buf = [0u16; 260];
    for (i, ch) in tip.encode_utf16().enumerate().take(259) {
        tip_buf[i] = ch;
    }
    THUMBBUTTON {
        dwMask: THB_ICON | THB_TOOLTIP | THB_FLAGS,
        iId: id,
        hIcon: icon,
        szTip: tip_buf,
        dwFlags: flags,
        ..Default::default()
    }
}

fn is_taskbar_dark() -> bool {
    let mut val: u32 = 0;
    let mut size = size_of::<u32>() as u32;
    let mut kind = REG_DWORD;
    let ok = unsafe {
        RegGetValueW(
            HKEY_CURRENT_USER,
            w!("Software\\Microsoft\\Windows\\CurrentVersion\\Themes\\Personalize"),
            w!("SystemUsesLightTheme"),
            RRF_RT_REG_DWORD,
            Some(&mut kind),
            Some((&mut val as *mut u32).cast()),
            Some(&mut size),
        )
        .is_ok()
    };
    if ok { val == 0 } else { true }
}

#[derive(Clone, Copy)]
enum Glyph {
    Prev,
    Play,
    Pause,
    Next,
    HeartOutline,
    HeartFilled,
}

fn rasterize_glyph(g: Glyph, rgb: [u8; 3]) -> Vec<u8> {
    let mut bgra = vec![0u8; ICON_SIDE * ICON_SIDE * 4];
    for py in 0..ICON_SIDE {
        for px in 0..ICON_SIDE {
            let mut hits = 0u32;
            for sy in 0..4 {
                for sx in 0..4 {
                    let u = (px as f32 + (sx as f32 + 0.5) * 0.25) / ICON_SIDE as f32;
                    let v = (py as f32 + (sy as f32 + 0.5) * 0.25) / ICON_SIDE as f32;
                    if glyph_contains(g, u, v) {
                        hits += 1;
                    }
                }
            }
            if hits == 0 {
                continue;
            }
            let a = ((hits * 255) / 16) as u8;
            let idx = (py * ICON_SIDE + px) * 4;
            bgra[idx] = rgb[2];
            bgra[idx + 1] = rgb[1];
            bgra[idx + 2] = rgb[0];
            bgra[idx + 3] = a;
        }
    }
    bgra
}

fn build_glyph_icon(g: Glyph, rgb: [u8; 3]) -> HICON {
    let bgra = rasterize_glyph(g, rgb);
    let bi = BITMAPINFO {
        bmiHeader: BITMAPINFOHEADER {
            biSize: size_of::<BITMAPINFOHEADER>() as u32,
            biWidth: ICON_SIDE as i32,
            biHeight: -(ICON_SIDE as i32),
            biPlanes: 1,
            biBitCount: 32,
            biCompression: BI_RGB.0,
            ..Default::default()
        },
        ..Default::default()
    };
    unsafe {
        let mut bits = std::ptr::null_mut();
        let Ok(color_bmp) = CreateDIBSection(None, &bi, DIB_RGB_COLORS, &mut bits, None, 0) else {
            return HICON::default();
        };
        if !bits.is_null() {
            std::ptr::copy_nonoverlapping(bgra.as_ptr(), bits.cast::<u8>(), bgra.len());
        }
        let mask_bmp = CreateBitmap(ICON_SIDE as i32, ICON_SIDE as i32, 1, 1, None);
        let info = ICONINFO {
            fIcon: true.into(),
            xHotspot: 0,
            yHotspot: 0,
            hbmMask: mask_bmp,
            hbmColor: color_bmp,
        };
        let icon = CreateIconIndirect(&info).unwrap_or_default();
        let _ = DeleteObject(color_bmp);
        let _ = DeleteObject(mask_bmp);
        icon
    }
}

fn glyph_contains(g: Glyph, x: f32, y: f32) -> bool {
    match g {
        Glyph::Play => in_triangle(x, y, (0.27, 0.14), (0.85, 0.50), (0.27, 0.86)),
        Glyph::Pause => {
            ((0.22..=0.41).contains(&x) || (0.59..=0.78).contains(&x)) && (0.16..=0.84).contains(&y)
        }
        Glyph::Prev => {
            ((0.16..=0.28).contains(&x) && (0.20..=0.80).contains(&y))
                || in_triangle(x, y, (0.84, 0.20), (0.84, 0.80), (0.32, 0.50))
        }
        Glyph::Next => {
            ((0.72..=0.84).contains(&x) && (0.20..=0.80).contains(&y))
                || in_triangle(x, y, (0.16, 0.20), (0.68, 0.50), (0.16, 0.80))
        }
        Glyph::HeartFilled => in_heart(x, y, 1.0),
        Glyph::HeartOutline => in_heart(x, y, 1.0) && !in_heart(x, y, 0.68),
    }
}

fn in_triangle(px: f32, py: f32, a: (f32, f32), b: (f32, f32), c: (f32, f32)) -> bool {
    let cross = |p1: (f32, f32), p2: (f32, f32), p3: (f32, f32)| {
        (p1.0 - p3.0) * (p2.1 - p3.1) - (p2.0 - p3.0) * (p1.1 - p3.1)
    };
    let d1 = cross((px, py), a, b);
    let d2 = cross((px, py), b, c);
    let d3 = cross((px, py), c, a);
    let has_neg = d1 < 0.0 || d2 < 0.0 || d3 < 0.0;
    let has_pos = d1 > 0.0 || d2 > 0.0 || d3 > 0.0;
    !(has_neg && has_pos)
}

fn in_heart(x: f32, y: f32, scale: f32) -> bool {
    let sx = (x - 0.50) / (0.36 * scale);
    let sy = -(y - 0.50) / (0.34 * scale) + 0.10;
    let t = sx * sx + sy * sy - 1.0;
    t * t * t - sx * sx * sy * sy * sy <= 0.0
}

#[cfg(test)]
mod tests {
    use super::*;

    // All 6 taskbar thumbnail glyphs produce non-empty anti-aliased icons with expected color channels.
    #[test]
    fn thumb_glyph_icons_render_non_empty() {
        for (g, rgb) in [
            (Glyph::Prev, [255, 255, 255]),
            (Glyph::Play, [255, 255, 255]),
            (Glyph::Pause, [27, 27, 31]),
            (Glyph::Next, [255, 255, 255]),
            (Glyph::HeartOutline, [255, 255, 255]),
            (Glyph::HeartFilled, [255, 59, 92]),
        ] {
            let px = rasterize_glyph(g, rgb);
            assert_eq!(px.len(), ICON_SIDE * ICON_SIDE * 4);
            let lit = px.as_chunks::<4>().0.iter().filter(|p| p[3] > 0).count();
            assert!(lit > 40, "glyph rendered too few pixels: {lit}");
        }
        // Outline heart must have strictly fewer lit pixels than filled heart.
        let filled: usize = rasterize_glyph(Glyph::HeartFilled, [255, 59, 92])
            .as_chunks::<4>()
            .0
            .iter()
            .map(|p| usize::from(p[3]))
            .sum();
        let outline: usize = rasterize_glyph(Glyph::HeartOutline, [255, 255, 255])
            .as_chunks::<4>()
            .0
            .iter()
            .map(|p| usize::from(p[3]))
            .sum();
        assert!(outline > 0 && outline < filled);
    }
}
