//! Floating topmost Windows Desktop Lyrics window with word-by-word highlight,
//! drag-to-reposition, and click-through lock mode (`WS_EX_TRANSPARENT`).
use crate::{
    canvas::{Canvas, rect},
    model::Model,
    theme::{Color, WHITE},
};
use cloudy_playback::Result;
use std::cell::RefCell;
use windows::{
    Win32::{
        Foundation::*, Graphics::Gdi::*, System::LibraryLoader::GetModuleHandleW,
        UI::WindowsAndMessaging::*,
    },
    core::w,
};

#[derive(Clone, Default)]
struct LyricsOverlayState {
    text: String,
    translation: String,
    progress: f32,
    accent: u32,
    locked: bool,
}

thread_local! {
    static OVERLAY_STATE: RefCell<LyricsOverlayState> = RefCell::new(LyricsOverlayState::default());
    static OVERLAY_CANVAS: RefCell<Option<Canvas>> = const { RefCell::new(None) };
}

pub struct DesktopLyrics {
    hwnd: Option<HWND>,
    registered: bool,
    last_text: String,
    last_prog_bucket: i32,
    last_locked: bool,
}

impl DesktopLyrics {
    pub fn new() -> Self {
        Self {
            hwnd: None,
            registered: false,
            last_text: String::new(),
            last_prog_bucket: -1,
            last_locked: false,
        }
    }

    pub fn sync(&mut self, m: &Model) {
        if !m.settings.desktop_lyrics {
            self.hide();
            return;
        }
        if self.hwnd.is_none() && self.create().is_err() {
            return;
        }
        let Some(hwnd) = self.hwnd else { return };

        let locked = m.settings.desktop_lyrics_locked;
        if locked != self.last_locked {
            self.last_locked = locked;
            unsafe {
                let mut ex = WINDOW_EX_STYLE(GetWindowLongW(hwnd, GWL_EXSTYLE) as u32);
                if locked {
                    ex |= WS_EX_TRANSPARENT;
                } else {
                    ex &= !WS_EX_TRANSPARENT;
                }
                SetWindowLongW(hwnd, GWL_EXSTYLE, ex.0 as i32);
            }
        }

        let (text, translation, progress) = if let Some(idx) = m.active_lyric()
            && let Some(line) = m.lyrics.0.get(idx)
        {
            let at = m.ns();
            let prog = if line.timed && !line.words.is_empty() {
                let total_chars: usize = line.words.iter().map(|w| w.text.chars().count()).sum();
                let mut done = 0.0f32;
                for w in &line.words {
                    let len = w.text.chars().count() as f32;
                    if at >= w.end {
                        done += len;
                    } else if at > w.start {
                        done += len * ((at - w.start) as f32 / (w.end - w.start).max(1) as f32);
                        break;
                    } else {
                        break;
                    }
                }
                (done / total_chars.max(1) as f32).clamp(0.0, 1.0)
            } else {
                1.0
            };
            (
                line.text.clone(),
                if m.settings.lyric_trans {
                    line.translation.clone()
                } else {
                    String::new()
                },
                prog,
            )
        } else {
            let fallback = m
                .current_track()
                .map(|t| format!("{} - {}", t.title, t.artist))
                .unwrap_or_else(|| "Cloudy-RS 桌面歌词".into());
            (fallback, String::new(), 1.0)
        };

        let bucket = (progress * 100.0).round() as i32;
        if text != self.last_text || bucket != self.last_prog_bucket {
            self.last_text.clone_from(&text);
            self.last_prog_bucket = bucket;
            OVERLAY_STATE.with_borrow_mut(|s| {
                s.text = text;
                s.translation = translation;
                s.progress = progress;
                s.accent = m.palette().accent.rgb;
                s.locked = locked;
            });
            unsafe {
                let _ = InvalidateRect(hwnd, None, false);
            }
        }
    }

    fn create(&mut self) -> Result<()> {
        unsafe {
            let instance = HINSTANCE(GetModuleHandleW(None)?.0);
            let class = w!("CloudyRS.DesktopLyrics");
            if !self.registered {
                let desc = WNDCLASSW {
                    hInstance: instance,
                    lpszClassName: class,
                    lpfnWndProc: Some(overlay_proc),
                    hCursor: LoadCursorW(None, IDC_SIZEALL)?,
                    ..Default::default()
                };
                let _ = RegisterClassW(&desc);
                self.registered = true;
            }
            let screen_w = GetSystemMetrics(SM_CXSCREEN);
            let screen_h = GetSystemMetrics(SM_CYSCREEN);
            let w = 780;
            let h = 104;
            let x = (screen_w - w) / 2;
            let y = screen_h - h - 76;
            let hwnd = CreateWindowExW(
                WS_EX_TOPMOST | WS_EX_TOOLWINDOW | WS_EX_LAYERED,
                class,
                w!("Cloudy-RS 桌面歌词"),
                WS_POPUP,
                x,
                y,
                w,
                h,
                None,
                None,
                instance,
                None,
            );
            if hwnd.0 == 0 {
                return Err(windows::core::Error::from_win32().into());
            }
            let _ = SetLayeredWindowAttributes(hwnd, COLORREF(0), 232, LWA_ALPHA);
            let _ = ShowWindow(hwnd, SW_SHOWNOACTIVATE);
            self.hwnd = Some(hwnd);
        }
        Ok(())
    }

    pub fn hide(&mut self) {
        if let Some(hwnd) = self.hwnd.take() {
            unsafe {
                let _ = DestroyWindow(hwnd);
            }
        }
    }
}

impl Drop for DesktopLyrics {
    fn drop(&mut self) {
        self.hide();
    }
}

unsafe extern "system" fn overlay_proc(hwnd: HWND, msg: u32, w: WPARAM, l: LPARAM) -> LRESULT {
    match msg {
        WM_NCHITTEST => {
            let locked = OVERLAY_STATE.with_borrow(|s| s.locked);
            if locked {
                LRESULT(HTTRANSPARENT as isize)
            } else {
                LRESULT(HTCAPTION as isize)
            }
        }
        WM_PAINT => {
            let mut ps = PAINTSTRUCT::default();
            let mut r = RECT::default();
            unsafe {
                let _ = GetClientRect(hwnd, &mut r);
                let dc = BeginPaint(hwnd, &mut ps);
                let state = OVERLAY_STATE.with_borrow(|s| s.clone());
                OVERLAY_CANVAS.with_borrow_mut(|slot| {
                    if slot.is_none() {
                        *slot = Canvas::new().ok();
                    }
                    if let Some(c) = slot.as_mut() {
                        let _ = c.paint(dc, r, 96.0, |c| {
                            c.clear(Color::rgba(0x141418, 0.92));
                            let w = c.width;
                            let h = c.height;
                            c.pane_outline(
                                rect(1.0, 1.0, w - 2.0, h - 2.0),
                                14.0,
                                Color::rgba(WHITE, 0.14),
                                1.0,
                            );
                            let mut size = 28.0;
                            let mut run = c.layout_weight(&state.text, size, 800, 65536.0)?;
                            if run.width > w - 40.0 {
                                size = (size * (w - 40.0) / run.width).max(16.0);
                                run = c.layout_weight(&state.text, size, 800, 65536.0)?;
                            }
                            let tx = (w - run.width) * 0.5;
                            let ty = if state.translation.is_empty() {
                                h * 0.5
                            } else {
                                h * 0.38
                            };
                            c.text(&run, tx, ty, 0.36);
                            let filled = run.width * state.progress.clamp(0.0, 1.0);
                            c.clip(rect(
                                tx - 2.0,
                                ty - run.height * 0.6,
                                filled + 4.0,
                                run.height * 1.2,
                            ));
                            c.text_colored(&run, tx, ty, state.accent, 0.98);
                            c.pop();
                            if !state.translation.is_empty() {
                                let tr = c.layout_weight(&state.translation, 15.0, 600, 65536.0)?;
                                c.text(&tr, (w - tr.width) * 0.5, h * 0.74, 0.76);
                            }
                            Ok(())
                        });
                    }
                });
                let _ = EndPaint(hwnd, &ps);
            }
            LRESULT(0)
        }
        _ => unsafe { DefWindowProcW(hwnd, msg, w, l) },
    }
}
