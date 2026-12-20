//! Main Win32 application window, system tray icon, global media hotkeys,
//! drag-and-drop file loading, folder/file pickers, and isolated offscreen captures.
use crate::{
    automation::AutomationServer,
    canvas::Canvas,
    cli::{LaunchOptions, apply_page_arg},
    desktop_lyrics::DesktopLyrics,
    media::MediaSnapshot,
    media_win::WindowsTaskbar,
    model::{Action, Modal, Model},
    view,
};
use cloudy_playback::Result;
use std::{
    cell::RefCell,
    ffi::OsString,
    os::windows::ffi::OsStringExt,
    path::PathBuf,
    time::{Duration, Instant},
};
use windows::{
    Win32::{
        Foundation::*,
        Graphics::Gdi::*,
        System::{
            Com::*,
            DataExchange::{CloseClipboard, GetClipboardData, OpenClipboard},
            LibraryLoader::GetModuleHandleW,
            Memory::{GlobalLock, GlobalUnlock},
            WinRT::{RO_INIT_SINGLETHREADED, RoInitialize, RoUninitialize},
        },
        UI::{
            Controls::Dialogs::*, HiDpi::*, Input::KeyboardAndMouse::*, Shell::*,
            WindowsAndMessaging::*,
        },
    },
    core::{HSTRING, PWSTR, w},
};

const WM_TRAY: u32 = WM_APP + 1;
#[cfg(test)]
#[path = "window_input_tests.rs"]
mod input_tests;
#[path = "media_controls.rs"]
mod media_controls;
const TRAY_ID: u32 = 1;
const CMD_SHOW: usize = 1001;
const CMD_PLAY: usize = 1002;
const CMD_PREV: usize = 1003;
const CMD_NEXT: usize = 1004;
const CMD_DESKTOP_LYRICS: usize = 1005;
const CMD_LOCK_LYRICS: usize = 1006;
const CMD_MINI: usize = 1008;
const CMD_QUIT: usize = 1007;

const HK_PLAY: i32 = 1;
const HK_NEXT: i32 = 2;
const HK_PREV: i32 = 3;

struct Window {
    model: Model,
    canvas: Canvas,
    desktop_lyrics: DesktopLyrics,
    tick: Instant,
    saved_placement: Option<(WINDOW_STYLE, RECT)>,
    saved_mini_rect: Option<RECT>,
    tray_added: bool,
    media: Option<media_controls::Controls>,
    taskbar: Option<WindowsTaskbar>,
    automation: Option<AutomationServer>,
}

thread_local! {
    static WINDOW: RefCell<Option<Window>> = const { RefCell::new(None) };
    static ERROR: RefCell<Option<String>> = const { RefCell::new(None) };
}

pub fn error(msg: &str) {
    unsafe {
        MessageBoxW(None, &HSTRING::from(msg), w!("Cloudy-RS"), MB_ICONERROR);
    }
}

fn pick_files() -> Vec<PathBuf> {
    let mut buffer = vec![0u16; 65536];
    let mut request = OPENFILENAMEW {
        lStructSize: size_of::<OPENFILENAMEW>() as u32,
        lpstrFilter: w!(
            "音频文件\0*.wav;*.aif;*.aiff;*.mp3;*.flac;*.m4a;*.ogg;*.aac\0所有文件\0*.*\0\0"
        ),
        lpstrFile: PWSTR(buffer.as_mut_ptr()),
        nMaxFile: buffer.len() as u32,
        Flags: OFN_FILEMUSTEXIST
            | OFN_PATHMUSTEXIST
            | OFN_NOCHANGEDIR
            | OFN_EXPLORER
            | OFN_ALLOWMULTISELECT,
        ..Default::default()
    };
    if !unsafe { GetOpenFileNameW(&mut request) }.as_bool() {
        return Vec::new();
    }
    let parts: Vec<OsString> = buffer
        .split(|&c| c == 0)
        .take_while(|s| !s.is_empty())
        .map(OsString::from_wide)
        .collect();
    if parts.len() <= 1 {
        return parts.into_iter().map(PathBuf::from).collect();
    }
    let dir = PathBuf::from(&parts[0]);
    parts[1..].iter().map(|name| dir.join(name)).collect()
}

fn pick_folder(hwnd: HWND) -> Option<PathBuf> {
    unsafe {
        let bi = BROWSEINFOW {
            hwndOwner: hwnd,
            lpszTitle: w!("选择本地音乐文件夹"),
            ulFlags: BIF_RETURNONLYFSDIRS | BIF_NEWDIALOGSTYLE,
            ..Default::default()
        };
        let pidl = SHBrowseForFolderW(&bi);
        if pidl.is_null() {
            return None;
        }
        let mut buf = [0u16; MAX_PATH as usize];
        let ok = SHGetPathFromIDListW(pidl, &mut buf).as_bool();
        CoTaskMemFree(Some(pidl.cast()));
        if !ok {
            return None;
        }
        let n = buf.iter().position(|&c| c == 0).unwrap_or(buf.len());
        Some(OsString::from_wide(&buf[..n]).into())
    }
}

fn read_clipboard_text(hwnd: HWND) -> Option<String> {
    unsafe {
        if OpenClipboard(hwnd).is_err() {
            return None;
        }
        let out = (|| -> Option<String> {
            let handle = GetClipboardData(13 /* CF_UNICODETEXT */).ok()?;
            let ptr = GlobalLock(HGLOBAL(handle.0 as *mut _)) as *const u16;
            if ptr.is_null() {
                return None;
            }
            let mut len = 0usize;
            while len < 4096 && *ptr.add(len) != 0 {
                len += 1;
            }
            let slice = std::slice::from_raw_parts(ptr, len);
            let text = String::from_utf16_lossy(slice);
            let _ = GlobalUnlock(HGLOBAL(handle.0 as *mut _));
            Some(text)
        })();
        let _ = CloseClipboard();
        out
    }
}

fn read_drop_files(hdrop: HDROP) -> Vec<PathBuf> {
    unsafe {
        let count = DragQueryFileW(hdrop, u32::MAX, None);
        let mut out = Vec::with_capacity(count as usize);
        for i in 0..count {
            let len = DragQueryFileW(hdrop, i, None);
            if len == 0 {
                continue;
            }
            let mut buf = vec![0u16; len as usize + 1];
            DragQueryFileW(hdrop, i, Some(&mut buf));
            out.push(OsString::from_wide(&buf[..len as usize]).into());
        }
        DragFinish(hdrop);
        out
    }
}

pub fn run() -> Result<()> {
    unsafe {
        let _ = SetProcessDpiAwarenessContext(DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2);
        RoInitialize(RO_INIT_SINGLETHREADED)?;
    }
    let result = start();
    WINDOW.with_borrow_mut(|w| {
        w.take();
    });
    unsafe {
        RoUninitialize();
    }
    result
}

fn start() -> Result<()> {
    let opts = LaunchOptions::parse()?;
    let dirs = opts.dirs();
    let size = opts.size;
    let (player, offline) = opts.open_player(&dirs)?;

    let mut model = Model::new(
        dirs,
        player,
        opts.files,
        opts.motion_override,
        offline,
        opts.pos,
    );
    if let Some(theme) = opts.theme {
        model.settings.appearance = theme;
    }
    if let Some(p) = opts.page.as_deref() {
        apply_page_arg(&mut model, p);
    }

    let mut canvas = Canvas::new()?;
    if let Some(path) = opts.capture {
        if model.current_track().is_some() {
            for _ in 0..400 {
                model.tick(0.0)?;
                if model.ready() {
                    break;
                }
                std::thread::sleep(Duration::from_millis(2));
            }
        } else {
            model.tick(0.0)?;
        }
        return canvas.capture(&path, size.0, size.1, |c| view::draw(c, &mut model));
    }

    WINDOW.with_borrow_mut(|w| {
        *w = Some(Window {
            model,
            canvas,
            desktop_lyrics: DesktopLyrics::new(),
            tick: Instant::now(),
            saved_placement: None,
            saved_mini_rect: None,
            tray_added: false,
            media: None,
            taskbar: None,
            automation: AutomationServer::start(opts.isolated),
        });
    });

    unsafe {
        let instance = HINSTANCE(GetModuleHandleW(None)?.0);
        let class = w!("CloudyRS.Native.Player");
        let desc = WNDCLASSW {
            hInstance: instance,
            lpszClassName: class,
            lpfnWndProc: Some(procedure),
            hCursor: LoadCursorW(None, IDC_ARROW)?,
            hIcon: application_icon(),
            style: CS_HREDRAW | CS_VREDRAW,
            ..Default::default()
        };
        if RegisterClassW(&desc) == 0 {
            return Err(windows::core::Error::from_win32().into());
        }
        let style = WS_OVERLAPPEDWINDOW;
        let mut r = RECT {
            right: size.0,
            bottom: size.1,
            ..Default::default()
        };
        AdjustWindowRectEx(&mut r, style, false, WINDOW_EX_STYLE(0))?;
        let hwnd = CreateWindowExW(
            WINDOW_EX_STYLE(0),
            class,
            w!("Cloudy-RS"),
            style,
            CW_USEDEFAULT,
            CW_USEDEFAULT,
            r.right - r.left,
            r.bottom - r.top,
            None,
            None,
            instance,
            None,
        );
        if hwnd.0 == 0 {
            return Err(windows::core::Error::from_win32().into());
        }

        // Enable drag-and-drop, tray icon, and global media keys
        DragAcceptFiles(hwnd, true);
        if !opts.isolated {
            let media = media_controls::Controls::new(hwnd).ok();
            // Registering the same keys twice would skip two tracks on one press.
            if media.is_none() {
                let _ = RegisterHotKey(
                    hwnd,
                    HK_PLAY,
                    HOT_KEY_MODIFIERS(0),
                    VK_MEDIA_PLAY_PAUSE.0 as u32,
                );
                let _ = RegisterHotKey(
                    hwnd,
                    HK_NEXT,
                    HOT_KEY_MODIFIERS(0),
                    VK_MEDIA_NEXT_TRACK.0 as u32,
                );
                let _ = RegisterHotKey(
                    hwnd,
                    HK_PREV,
                    HOT_KEY_MODIFIERS(0),
                    VK_MEDIA_PREV_TRACK.0 as u32,
                );
            }

            WINDOW.with_borrow_mut(|slot| {
                if let Some(win) = slot.as_mut() {
                    win.media = media;
                    win.taskbar = Some(WindowsTaskbar::new(hwnd));
                    win.tray_added = add_tray_icon(hwnd);
                }
            });
        }

        if SetTimer(hwnd, 1, 16, None) == 0 {
            return Err(windows::core::Error::from_win32().into());
        }
        let _ = ShowWindow(hwnd, SW_SHOW);
        let mut msg = MSG::default();
        loop {
            let result = GetMessageW(&mut msg, None, 0, 0).0;
            if result < 0 {
                return Err(windows::core::Error::from_win32().into());
            }
            if result == 0 {
                break;
            }
            let _ = TranslateMessage(&msg);
            DispatchMessageW(&msg);
        }
    }
    ERROR
        .with_borrow_mut(|e| e.take())
        .map_or(Ok(()), |e| Err(e.into()))
}

fn application_icon() -> HICON {
    unsafe {
        // Resource ID 1 is the app icon linked by build.rs.
        GetModuleHandleW(None)
            .and_then(|module| LoadIconW(HINSTANCE(module.0), windows::core::PCWSTR(1usize as _)))
            .or_else(|_| LoadIconW(None, IDI_APPLICATION))
            .unwrap_or_default()
    }
}

fn add_tray_icon(hwnd: HWND) -> bool {
    unsafe {
        let mut tip = [0u16; 128];
        for (i, ch) in "Cloudy-RS".encode_utf16().enumerate().take(127) {
            tip[i] = ch;
        }
        let nid = NOTIFYICONDATAW {
            cbSize: size_of::<NOTIFYICONDATAW>() as u32,
            hWnd: hwnd,
            uID: TRAY_ID,
            uFlags: NIF_MESSAGE | NIF_ICON | NIF_TIP,
            uCallbackMessage: WM_TRAY,
            hIcon: application_icon(),
            szTip: tip,
            ..Default::default()
        };
        Shell_NotifyIconW(NIM_ADD, &nid).as_bool()
    }
}

fn remove_tray_icon(hwnd: HWND) {
    unsafe {
        let nid = NOTIFYICONDATAW {
            cbSize: size_of::<NOTIFYICONDATAW>() as u32,
            hWnd: hwnd,
            uID: TRAY_ID,
            ..Default::default()
        };
        let _ = Shell_NotifyIconW(NIM_DELETE, &nid);
    }
}

fn show_tray_menu(hwnd: HWND, desktop_on: bool, desktop_locked: bool, mini_on: bool) {
    unsafe {
        let Ok(menu) = CreatePopupMenu() else { return };
        let _ = AppendMenuW(menu, MF_STRING, CMD_SHOW, w!("显示主窗口"));
        let _ = AppendMenuW(menu, MF_SEPARATOR, 0, None);
        let _ = AppendMenuW(menu, MF_STRING, CMD_PLAY, w!("播放 / 暂停"));
        let _ = AppendMenuW(menu, MF_STRING, CMD_PREV, w!("上一首"));
        let _ = AppendMenuW(menu, MF_STRING, CMD_NEXT, w!("下一首"));
        let _ = AppendMenuW(menu, MF_SEPARATOR, 0, None);
        let _ = AppendMenuW(
            menu,
            MF_STRING | if mini_on { MF_CHECKED } else { MF_UNCHECKED },
            CMD_MINI,
            w!("迷你播放器"),
        );
        let _ = AppendMenuW(
            menu,
            MF_STRING | if desktop_on { MF_CHECKED } else { MF_UNCHECKED },
            CMD_DESKTOP_LYRICS,
            w!("桌面歌词"),
        );
        let _ = AppendMenuW(
            menu,
            MF_STRING
                | if desktop_locked {
                    MF_CHECKED
                } else {
                    MF_UNCHECKED
                },
            CMD_LOCK_LYRICS,
            w!("锁定桌面歌词"),
        );
        let _ = AppendMenuW(menu, MF_SEPARATOR, 0, None);
        let _ = AppendMenuW(menu, MF_STRING, CMD_QUIT, w!("退出 Cloudy-RS"));

        let mut pt = POINT::default();
        let _ = GetCursorPos(&mut pt);
        let _ = SetForegroundWindow(hwnd);
        let _ = TrackPopupMenu(menu, TPM_RIGHTBUTTON, pt.x, pt.y, 0, hwnd, None);
        let _ = DestroyMenu(menu);
    }
}

unsafe extern "system" fn procedure(hwnd: HWND, msg: u32, w: WPARAM, l: LPARAM) -> LRESULT {
    if msg == WM_DESTROY {
        WINDOW.with_borrow_mut(|slot| {
            if let Some(win) = slot.as_mut() {
                if win.tray_added {
                    remove_tray_icon(hwnd);
                }
                win.desktop_lyrics.hide();
                win.media.take();
            }
        });
        unsafe {
            let _ = UnregisterHotKey(hwnd, HK_PLAY);
            let _ = UnregisterHotKey(hwnd, HK_NEXT);
            let _ = UnregisterHotKey(hwnd, HK_PREV);
            PostQuitMessage(0);
        }
        return LRESULT(0);
    }
    if msg == WM_GETMINMAXINFO && l.0 != 0 {
        let is_mini = WINDOW.with(|cell| {
            cell.try_borrow()
                .ok()
                .and_then(|slot| slot.as_ref().map(|w| w.model.mini_mode))
                .unwrap_or(false)
        });
        unsafe {
            (*(l.0 as *mut MINMAXINFO)).ptMinTrackSize = if is_mini {
                POINT { x: 320, y: 100 }
            } else {
                POINT { x: 860, y: 560 }
            };
        }
        return LRESULT(0);
    }
    let handled = WINDOW.with(|cell| {
        let Ok(mut slot) = cell.try_borrow_mut() else {
            return false;
        };
        let Some(window) = slot.as_mut() else {
            return false;
        };
        match window.handle(hwnd, msg, w, l) {
            Ok(b) => b,
            Err(e) => {
                ERROR.with_borrow_mut(|err| *err = Some(e.to_string()));
                unsafe {
                    let _ = PostMessageW(hwnd, WM_CLOSE, WPARAM(0), LPARAM(0));
                }
                true
            }
        }
    });
    if handled {
        LRESULT(0)
    } else {
        unsafe { DefWindowProcW(hwnd, msg, w, l) }
    }
}

impl Window {
    fn toggle_fullscreen(&mut self, hwnd: HWND) {
        unsafe {
            if let Some((style, rect)) = self.saved_placement.take() {
                self.model.fullscreen = false;
                SetWindowLongW(hwnd, GWL_STYLE, style.0 as i32);
                let _ = SetWindowPos(
                    hwnd,
                    None,
                    rect.left,
                    rect.top,
                    rect.right - rect.left,
                    rect.bottom - rect.top,
                    SWP_FRAMECHANGED | SWP_NOZORDER,
                );
            } else {
                let style = WINDOW_STYLE(GetWindowLongW(hwnd, GWL_STYLE) as u32);
                let mut rect = RECT::default();
                let _ = GetWindowRect(hwnd, &mut rect);
                self.saved_placement = Some((style, rect));
                self.model.fullscreen = true;
                let mon = MonitorFromWindow(hwnd, MONITOR_DEFAULTTONEAREST);
                let mut mi = MONITORINFO {
                    cbSize: size_of::<MONITORINFO>() as u32,
                    ..Default::default()
                };
                if GetMonitorInfoW(mon, &mut mi).as_bool() {
                    SetWindowLongW(hwnd, GWL_STYLE, (style & !WS_OVERLAPPEDWINDOW).0 as i32);
                    let r = mi.rcMonitor;
                    let _ = SetWindowPos(
                        hwnd,
                        HWND_TOP,
                        r.left,
                        r.top,
                        r.right - r.left,
                        r.bottom - r.top,
                        SWP_FRAMECHANGED | SWP_NOOWNERZORDER,
                    );
                }
            }
        }
    }

    fn sync_mini_window(&mut self, hwnd: HWND) {
        unsafe {
            if self.model.mini_mode {
                if self.model.fullscreen {
                    self.toggle_fullscreen(hwnd);
                }
                let mut cur = RECT::default();
                if GetWindowRect(hwnd, &mut cur).is_ok() {
                    self.saved_mini_rect = Some(cur);
                }
                let dpi = GetDpiForWindow(hwnd).max(96) as f32 / 96.0;
                let mut r = RECT {
                    left: 0,
                    top: 0,
                    right: (360.0 * dpi).round() as i32,
                    bottom: (112.0 * dpi).round() as i32,
                };
                let style = WINDOW_STYLE(GetWindowLongW(hwnd, GWL_STYLE) as u32);
                let _ = AdjustWindowRectEx(&mut r, style, false, WINDOW_EX_STYLE(0));
                let _ = SetWindowPos(
                    hwnd,
                    HWND_TOPMOST,
                    cur.left,
                    cur.top,
                    r.right - r.left,
                    r.bottom - r.top,
                    SWP_NOMOVE | SWP_SHOWWINDOW,
                );
            } else {
                let rect = self.saved_mini_rect.take().unwrap_or(RECT {
                    left: 120,
                    top: 120,
                    right: 1280,
                    bottom: 860,
                });
                let _ = SetWindowPos(
                    hwnd,
                    HWND_NOTOPMOST,
                    rect.left,
                    rect.top,
                    (rect.right - rect.left).max(860),
                    (rect.bottom - rect.top).max(560),
                    SWP_SHOWWINDOW,
                );
            }
        }
    }

    fn process_pending_requests(&mut self, hwnd: HWND) {
        if self.model.request_add_folder {
            self.model.request_add_folder = false;
            if let Some(dir) = pick_folder(hwnd) {
                self.model.add_local_folder(dir);
            }
        }
        if self.model.request_choose_download_dir {
            self.model.request_choose_download_dir = false;
            if let Some(dir) = pick_folder(hwnd) {
                self.model.set_download_dir(dir);
            }
        }
        if self.model.request_open_files {
            self.model.request_open_files = false;
            let picked = pick_files();
            if !picked.is_empty() {
                self.model.add_local_files(picked);
            }
        }
        if self.model.request_upload_cloud {
            self.model.request_upload_cloud = false;
            let picked = pick_files();
            if !picked.is_empty() {
                self.model.upload_cloud_files(picked);
            }
        }
        if self.model.request_toggle_fullscreen {
            self.model.request_toggle_fullscreen = false;
            self.toggle_fullscreen(hwnd);
        }
        if self.model.request_toggle_mini {
            self.model.request_toggle_mini = false;
            self.sync_mini_window(hwnd);
        }
        if self.model.request_raise {
            self.model.request_raise = false;
            unsafe {
                let _ = ShowWindow(hwnd, SW_RESTORE);
                let _ = SetForegroundWindow(hwnd);
            }
        }
        if self.model.request_quit {
            self.model.request_quit = false;
            unsafe {
                let _ = DestroyWindow(hwnd);
            }
        }
    }

    fn handle(&mut self, hwnd: HWND, msg: u32, w: WPARAM, l: LPARAM) -> Result<bool> {
        let dpi = unsafe { GetDpiForWindow(hwnd) }.max(1) as f32;
        if let Some(tb) = self.taskbar.as_mut()
            && msg != 0
            && msg == tb.taskbar_created_msg()
        {
            tb.on_taskbar_created();
            let snap = MediaSnapshot::from_model(&self.model);
            tb.sync(&snap);
            return Ok(true);
        }
        match msg {
            WM_CLOSE => {
                if self.model.settings.close_to_tray && self.tray_added {
                    unsafe {
                        let _ = ShowWindow(hwnd, SW_HIDE);
                    }
                    return Ok(true);
                }
                return Ok(false);
            }
            WM_TRAY => {
                let event = (l.0 & 0xffff) as u32;
                if event == WM_LBUTTONDBLCLK || event == WM_LBUTTONUP {
                    unsafe {
                        let _ = ShowWindow(hwnd, SW_SHOW);
                        let _ = SetForegroundWindow(hwnd);
                    }
                } else if event == WM_RBUTTONUP {
                    show_tray_menu(
                        hwnd,
                        self.model.settings.desktop_lyrics,
                        self.model.settings.desktop_lyrics_locked,
                        self.model.mini_mode,
                    );
                }
                return Ok(true);
            }
            WM_COMMAND => {
                if self
                    .taskbar
                    .as_ref()
                    .is_some_and(|tb| tb.handle_wm_command(w.0))
                {
                    return Ok(true);
                }
                let cmd = w.0 & 0xffff;
                match cmd {
                    CMD_SHOW => unsafe {
                        let _ = ShowWindow(hwnd, SW_SHOW);
                        let _ = SetForegroundWindow(hwnd);
                    },
                    CMD_PLAY => self.model.activate(Action::Play),
                    CMD_PREV => self.model.activate(Action::Previous),
                    CMD_NEXT => self.model.activate(Action::Next),
                    CMD_MINI => {
                        self.model.activate(Action::ToggleMiniMode);
                        self.process_pending_requests(hwnd);
                    }
                    CMD_DESKTOP_LYRICS => self.model.activate(Action::ToggleDesktopLyrics),
                    CMD_LOCK_LYRICS => self.model.activate(Action::ToggleDesktopLyricsLock),
                    CMD_QUIT => unsafe {
                        let _ = DestroyWindow(hwnd);
                    },
                    _ => return Ok(false),
                }
            }
            WM_HOTKEY => match w.0 as i32 {
                HK_PLAY => self.model.activate(Action::Play),
                HK_NEXT => self.model.activate(Action::Next),
                HK_PREV => self.model.activate(Action::Previous),
                _ => return Ok(false),
            },
            WM_DROPFILES => {
                let paths = read_drop_files(HDROP(w.0 as isize));
                if !paths.is_empty() {
                    let mut dirs = Vec::new();
                    let mut files = Vec::new();
                    for p in paths {
                        if p.is_dir() {
                            dirs.push(p);
                        } else {
                            files.push(p);
                        }
                    }
                    for d in dirs {
                        self.model.add_local_folder(d);
                    }
                    if !files.is_empty() {
                        self.model.add_local_files(files);
                    }
                }
            }
            WM_TIMER => {
                let now = Instant::now();
                let dt = now.duration_since(self.tick).as_secs_f32();
                self.tick = now;
                let mut changed = self.model.tick(dt)?;
                if let Some(media) = &mut self.media {
                    changed |= media.sync(&mut self.model);
                }
                if let Some(tb) = &mut self.taskbar {
                    for cmd in tb.poll_commands() {
                        self.model.apply_media_command(cmd);
                        changed = true;
                    }
                    let snap = MediaSnapshot::from_model(&self.model);
                    tb.sync(&snap);
                }
                if let Some(auto) = &self.automation {
                    changed |= auto.poll(&mut self.model);
                }
                self.desktop_lyrics.sync(&self.model);
                self.process_pending_requests(hwnd);
                if !changed {
                    return Ok(true);
                }
            }
            WM_PAINT => {
                let mut ps = PAINTSTRUCT::default();
                let mut r = RECT::default();
                unsafe {
                    GetClientRect(hwnd, &mut r)?;
                }
                let dc = unsafe { BeginPaint(hwnd, &mut ps) };
                let paint = if r.right > 0 && r.bottom > 0 {
                    let m = &mut self.model;
                    self.canvas.paint(dc, r, dpi, |c| view::draw(c, m))
                } else {
                    Ok(())
                };
                unsafe {
                    let _ = EndPaint(hwnd, &ps);
                }
                paint?;
                return Ok(true);
            }
            WM_DPICHANGED if l.0 != 0 => unsafe {
                let r = *(l.0 as *const RECT);
                SetWindowPos(
                    hwnd,
                    None,
                    r.left,
                    r.top,
                    r.right - r.left,
                    r.bottom - r.top,
                    SWP_NOZORDER | SWP_NOACTIVATE,
                )?;
            },
            WM_CHAR => {
                if self.model.search_focused {
                    let ch = w.0 as u32;
                    if ch == 8 {
                        self.model.search_query.pop();
                    } else if ch == 13 {
                        self.model.submit_search();
                    } else if ch == 22 {
                        // Ctrl+V paste
                        if let Some(txt) = read_clipboard_text(hwnd) {
                            self.model
                                .search_query
                                .push_str(txt.trim_matches(['\r', '\n']));
                        }
                    } else if let Some(c) = char::from_u32(ch)
                        && !c.is_control()
                    {
                        self.model.search_query.push(c);
                    }
                } else {
                    return Ok(false);
                }
            }
            WM_KEYDOWN => {
                if self.model.search_focused {
                    match w.0 {
                        0x1b => self.model.search_focused = false,
                        0x0d => self.model.submit_search(),
                        _ => return Ok(false),
                    }
                } else {
                    match w.0 {
                        0x20 if l.0 & (1 << 30) == 0 => self.model.activate(Action::Play),
                        0x25 => self.model.activate(Action::Previous),
                        0x27 => self.model.activate(Action::Next),
                        0x26 => self.model.set_volume(self.model.volume + 0.05),
                        0x28 => self.model.set_volume(self.model.volume - 0.05),
                        0x4d => self.model.activate(Action::Mute),
                        0x7a => self.toggle_fullscreen(hwnd), // F11
                        0x1b => {
                            if self.model.modal != Modal::None {
                                self.model.modal = Modal::None;
                            } else if self.model.fullscreen {
                                self.toggle_fullscreen(hwnd);
                            } else if self.model.now_playing {
                                if !self.model.follow {
                                    self.model.follow = true;
                                } else {
                                    self.model.now_playing = false;
                                }
                            }
                        }
                        0x24 => self.model.follow = true, // Home
                        _ => return Ok(false),
                    }
                }
            }
            WM_MOUSEWHEEL => {
                let delta = -((w.0 >> 16) as i16 as f32) / 120.0;
                self.model.scroll(delta);
            }
            WM_LBUTTONDOWN | WM_MOUSEMOVE | WM_LBUTTONUP => {
                let x = l.0 as i16 as f32 * 96.0 / dpi;
                let y = (l.0 >> 16) as i16 as f32 * 96.0 / dpi;
                let hit = self.model.hits.hit(x, y);
                self.model.hover = hit.map(|(a, _)| a);
                if msg == WM_LBUTTONDOWN {
                    self.model.pressed = hit;
                    if let Some((Action::Slider(kind), r)) = hit {
                        self.model.drag_slider(kind, r, x, y);
                    }
                    unsafe {
                        SetCapture(hwnd);
                    }
                }
                if msg == WM_MOUSEMOVE {
                    let mut event = TRACKMOUSEEVENT {
                        cbSize: size_of::<TRACKMOUSEEVENT>() as u32,
                        dwFlags: TME_LEAVE,
                        hwndTrack: hwnd,
                        dwHoverTime: 0,
                    };
                    unsafe {
                        let _ = TrackMouseEvent(&mut event);
                    }
                    if let Some((Action::Slider(kind), r)) = self.model.pressed {
                        self.model.drag_slider(kind, r, x, y);
                    }
                }
                if msg == WM_LBUTTONUP {
                    if let Some((a, _)) = self.model.pressed.take()
                        && (matches!(a, Action::Slider(_)) || Some(a) == self.model.hover)
                    {
                        self.model.activate(a);
                    }
                    unsafe {
                        let _ = ReleaseCapture();
                    }
                }
                self.process_pending_requests(hwnd);
            }
            0x02a3 => self.model.hover = None, // WM_MOUSELEAVE
            WM_CAPTURECHANGED => {
                self.model.pressed = None;
                self.model.drag_progress = None;
            }
            _ => return Ok(false),
        }
        unsafe {
            let _ = InvalidateRect(hwnd, None, false);
        }
        Ok(true)
    }
}
