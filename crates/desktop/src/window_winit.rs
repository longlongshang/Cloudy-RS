//! Native Linux (X11 & Wayland) desktop window using `winit` + `softbuffer` +
//! pure-Rust `tiny-skia`/`cosmic-text`, with floating Desktop Lyrics, drag-and-drop,
//! IME search input, media keys, F11 fullscreen, and headless `--capture`.
#[cfg(target_os = "linux")]
use crate::media_linux::LinuxMedia;
use crate::{
    automation::AutomationServer,
    canvas::{Canvas, rect},
    cli::{LaunchOptions, apply_page_arg},
    media::{MediaSnapshot, song_title},
    model::{Action, Modal, Model},
    theme::{Color, WHITE},
    view,
};
use cloudy_playback::Result;
use softbuffer::{Context, Surface};
use std::{
    num::NonZeroU32,
    path::PathBuf,
    process::Command,
    rc::Rc,
    time::{Duration, Instant},
};
use winit::{
    application::ApplicationHandler,
    dpi::{LogicalPosition, LogicalSize},
    event::{ElementState, Ime, MouseButton, MouseScrollDelta, WindowEvent},
    event_loop::{ActiveEventLoop, ControlFlow, EventLoop},
    keyboard::{Key, ModifiersState, NamedKey},
    window::{Fullscreen, Window, WindowId, WindowLevel},
};

pub fn error(msg: &str) {
    eprintln!("Cloudy-RS error: {msg}");
    let _ = Command::new("zenity")
        .args(["--error", "--title=Cloudy-RS", "--text", msg])
        .status();
}

pub fn run() -> Result<()> {
    let opts = LaunchOptions::parse()?;
    let dirs = opts.dirs();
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
        return canvas.capture(&path, opts.size.0, opts.size.1, |c| {
            view::draw(c, &mut model)
        });
    }

    let event_loop = EventLoop::new()?;
    let mut app = LinuxApp {
        model,
        canvas,
        lyrics_canvas: Canvas::new()?,
        initial_size: opts.size,
        main_win: None,
        main_surface: None,
        lyrics_win: None,
        lyrics_surface: None,
        sb_ctx: None,
        cursor: (0.0, 0.0),
        modifiers: ModifiersState::empty(),
        last_tick: Instant::now(),
        last_lyrics_locked: false,
        saved_normal_size: None,
        last_title: String::new(),
        automation: AutomationServer::start(opts.isolated),
        #[cfg(target_os = "linux")]
        media: LinuxMedia::new(),
    };
    event_loop.run_app(&mut app)?;
    Ok(())
}

struct LinuxApp {
    model: Model,
    canvas: Canvas,
    lyrics_canvas: Canvas,
    initial_size: (i32, i32),
    main_win: Option<Rc<Window>>,
    main_surface: Option<Surface<Rc<Window>, Rc<Window>>>,
    lyrics_win: Option<Rc<Window>>,
    lyrics_surface: Option<Surface<Rc<Window>, Rc<Window>>>,
    sb_ctx: Option<Context<Rc<Window>>>,
    cursor: (f32, f32),
    modifiers: ModifiersState,
    last_tick: Instant,
    last_lyrics_locked: bool,
    saved_normal_size: Option<(f64, f64)>,
    last_title: String,
    automation: Option<AutomationServer>,
    #[cfg(target_os = "linux")]
    media: LinuxMedia,
}

impl LinuxApp {
    fn sync_desktop_lyrics(&mut self, event_loop: &ActiveEventLoop) {
        if !self.model.settings.desktop_lyrics {
            self.lyrics_surface = None;
            self.lyrics_win = None;
            return;
        }
        if self.lyrics_win.is_none()
            && let Some(ctx) = &self.sb_ctx
        {
            let attrs = Window::default_attributes()
                .with_title("Cloudy-RS 桌面歌词")
                .with_inner_size(LogicalSize::new(780.0, 104.0))
                .with_decorations(false)
                .with_resizable(false)
                .with_window_level(WindowLevel::AlwaysOnTop)
                .with_position(LogicalPosition::new(220.0, 820.0));
            if let Ok(win) = event_loop.create_window(attrs) {
                let win = Rc::new(win);
                let _ = win.set_cursor_hittest(!self.model.settings.desktop_lyrics_locked);
                self.last_lyrics_locked = self.model.settings.desktop_lyrics_locked;
                if let Ok(surf) = Surface::new(ctx, win.clone()) {
                    self.lyrics_surface = Some(surf);
                    self.lyrics_win = Some(win);
                }
            }
        }
        if let Some(win) = &self.lyrics_win {
            if self.last_lyrics_locked != self.model.settings.desktop_lyrics_locked {
                self.last_lyrics_locked = self.model.settings.desktop_lyrics_locked;
                let _ = win.set_cursor_hittest(!self.last_lyrics_locked);
            }
            win.request_redraw();
        }
    }

    fn process_pending_requests(&mut self, event_loop: &ActiveEventLoop) {
        if self.model.request_add_folder {
            self.model.request_add_folder = false;
            if let Some(dir) = pick_folder_linux() {
                self.model.add_local_folder(dir);
            }
        }
        if self.model.request_choose_download_dir {
            self.model.request_choose_download_dir = false;
            if let Some(dir) = pick_folder_linux() {
                self.model.set_download_dir(dir);
            }
        }
        if self.model.request_open_files {
            self.model.request_open_files = false;
            let picked = pick_files_linux();
            if !picked.is_empty() {
                self.model.add_local_files(picked);
            }
        }
        if self.model.request_upload_cloud {
            self.model.request_upload_cloud = false;
            let picked = pick_files_linux();
            if !picked.is_empty() {
                self.model.upload_cloud_files(picked);
            }
        }
        if self.model.request_toggle_fullscreen {
            self.model.request_toggle_fullscreen = false;
            if let Some(win) = &self.main_win {
                self.model.fullscreen = !self.model.fullscreen;
                win.set_fullscreen(
                    self.model
                        .fullscreen
                        .then_some(Fullscreen::Borderless(None)),
                );
            }
        }
        if self.model.request_toggle_mini {
            self.model.request_toggle_mini = false;
            if let Some(win) = &self.main_win {
                if self.model.mini_mode {
                    if self.model.fullscreen {
                        self.model.fullscreen = false;
                        win.set_fullscreen(None);
                    }
                    let sf = win.scale_factor().max(1.0);
                    let cur = win.inner_size();
                    self.saved_normal_size =
                        Some((f64::from(cur.width) / sf, f64::from(cur.height) / sf));
                    win.set_min_inner_size(Some(LogicalSize::new(320.0, 100.0)));
                    win.set_window_level(WindowLevel::AlwaysOnTop);
                    let _ = win.request_inner_size(LogicalSize::new(360.0, 112.0));
                } else {
                    let (rw, rh) = self.saved_normal_size.take().unwrap_or((
                        f64::from(self.initial_size.0),
                        f64::from(self.initial_size.1),
                    ));
                    win.set_window_level(WindowLevel::Normal);
                    win.set_min_inner_size(Some(LogicalSize::new(860.0, 560.0)));
                    let _ = win.request_inner_size(LogicalSize::new(rw.max(860.0), rh.max(560.0)));
                }
                win.request_redraw();
            }
        }
        if self.model.request_raise {
            self.model.request_raise = false;
            if let Some(win) = &self.main_win {
                win.set_minimized(false);
                win.focus_window();
            }
        }
        if self.model.request_quit {
            self.model.request_quit = false;
            event_loop.exit();
        }
        let snap = MediaSnapshot::from_model(&self.model);
        let title = if snap.has_track {
            song_title(&snap.title, &snap.artist)
        } else {
            "Cloudy-RS".to_owned()
        };
        if title != self.last_title {
            self.last_title.clone_from(&title);
            if let Some(win) = &self.main_win {
                win.set_title(&title);
            }
        }
        #[cfg(target_os = "linux")]
        self.media.sync(&snap, &self.model.cover_pixels);
        self.sync_desktop_lyrics(event_loop);
    }

    fn redraw_main(&mut self) {
        let (Some(win), Some(surface)) = (self.main_win.as_ref(), self.main_surface.as_mut())
        else {
            return;
        };
        let size = win.inner_size();
        let (Some(w), Some(h)) = (NonZeroU32::new(size.width), NonZeroU32::new(size.height)) else {
            return;
        };
        let scale = win.scale_factor() as f32;
        if surface.resize(w, h).is_err() {
            return;
        }
        let m = &mut self.model;
        if self
            .canvas
            .paint_frame(w.get(), h.get(), scale, |c| view::draw(c, m))
            .is_err()
        {
            return;
        }
        if let Ok(mut buf) = surface.buffer_mut() {
            self.canvas.copy_to_xrgb(&mut buf);
            let _ = buf.present();
        }
    }

    fn redraw_lyrics(&mut self) {
        let (Some(win), Some(surface)) = (self.lyrics_win.as_ref(), self.lyrics_surface.as_mut())
        else {
            return;
        };
        let size = win.inner_size();
        let (Some(w), Some(h)) = (NonZeroU32::new(size.width), NonZeroU32::new(size.height)) else {
            return;
        };
        let scale = win.scale_factor() as f32;
        if surface.resize(w, h).is_err() {
            return;
        }
        let (text, translation, progress) = current_lyric_overlay(&self.model);
        let accent = self.model.palette().accent.rgb;
        if self
            .lyrics_canvas
            .paint_frame(w.get(), h.get(), scale, |c| {
                c.clear(Color::hex(0x141418));
                let lw = c.width;
                let lh = c.height;
                c.pane_outline(
                    rect(1.0, 1.0, lw - 2.0, lh - 2.0),
                    14.0,
                    Color::rgba(WHITE, 0.14),
                    1.0,
                );
                let mut font_sz = 28.0;
                let mut run = c.layout_weight(&text, font_sz, 800, 65536.0)?;
                if run.width > lw - 40.0 {
                    font_sz = (font_sz * (lw - 40.0) / run.width).max(16.0);
                    run = c.layout_weight(&text, font_sz, 800, 65536.0)?;
                }
                let tx = (lw - run.width) * 0.5;
                let ty = if translation.is_empty() {
                    lh * 0.5
                } else {
                    lh * 0.38
                };
                c.text(&run, tx, ty, 0.36);
                let filled = run.width * progress.clamp(0.0, 1.0);
                c.clip(rect(
                    tx - 2.0,
                    ty - run.height * 0.6,
                    filled + 4.0,
                    run.height * 1.2,
                ));
                c.text_colored(&run, tx, ty, accent, 0.98);
                c.pop();
                if !translation.is_empty() {
                    let tr = c.layout_weight(&translation, 15.0, 600, 65536.0)?;
                    c.text(&tr, (lw - tr.width) * 0.5, lh * 0.74, 0.76);
                }
                Ok(())
            })
            .is_err()
        {
            return;
        }
        if let Ok(mut buf) = surface.buffer_mut() {
            self.lyrics_canvas.copy_to_xrgb(&mut buf);
            let _ = buf.present();
        }
    }
}

impl ApplicationHandler for LinuxApp {
    fn resumed(&mut self, event_loop: &ActiveEventLoop) {
        if self.main_win.is_some() {
            return;
        }
        let attrs = Window::default_attributes()
            .with_title("Cloudy-RS")
            .with_inner_size(LogicalSize::new(
                f64::from(self.initial_size.0),
                f64::from(self.initial_size.1),
            ))
            .with_min_inner_size(LogicalSize::new(860.0, 560.0));
        match event_loop.create_window(attrs) {
            Ok(win) => {
                win.set_ime_allowed(true);
                let win = Rc::new(win);
                match Context::new(win.clone()) {
                    Ok(ctx) => {
                        if let Ok(surf) = Surface::new(&ctx, win.clone()) {
                            self.main_surface = Some(surf);
                        }
                        self.sb_ctx = Some(ctx);
                    }
                    Err(e) => eprintln!("Cloudy-RS: softbuffer init failed: {e}"),
                }
                win.request_redraw();
                self.main_win = Some(win);
                self.sync_desktop_lyrics(event_loop);
            }
            Err(e) => {
                eprintln!("Cloudy-RS: failed to create window: {e}");
                event_loop.exit();
            }
        }
    }

    fn about_to_wait(&mut self, event_loop: &ActiveEventLoop) {
        let now = Instant::now();
        let dt = now.duration_since(self.last_tick).as_secs_f32();
        if dt >= 0.015 {
            self.last_tick = now;
            #[allow(unused_mut)]
            let mut media_acted = false;
            #[cfg(target_os = "linux")]
            for cmd in self.media.poll_commands() {
                self.model.apply_media_command(cmd);
                media_acted = true;
            }
            if let Some(auto) = &self.automation {
                media_acted |= auto.poll(&mut self.model);
            }
            if let Ok(changed) = self.model.tick(dt) {
                self.process_pending_requests(event_loop);
                if changed || media_acted {
                    if let Some(win) = &self.main_win {
                        win.request_redraw();
                    }
                    if let Some(win) = &self.lyrics_win {
                        win.request_redraw();
                    }
                }
            }
        }
        event_loop.set_control_flow(ControlFlow::WaitUntil(
            Instant::now() + Duration::from_millis(16),
        ));
    }

    fn window_event(
        &mut self,
        event_loop: &ActiveEventLoop,
        window_id: WindowId,
        event: WindowEvent,
    ) {
        if self
            .lyrics_win
            .as_ref()
            .is_some_and(|w| w.id() == window_id)
        {
            match event {
                WindowEvent::RedrawRequested => self.redraw_lyrics(),
                WindowEvent::MouseInput {
                    state: ElementState::Pressed,
                    button: MouseButton::Left,
                    ..
                } => {
                    if !self.model.settings.desktop_lyrics_locked
                        && let Some(win) = &self.lyrics_win
                    {
                        let _ = win.drag_window();
                    }
                }
                WindowEvent::CloseRequested => {
                    self.model.settings.desktop_lyrics = false;
                    self.sync_desktop_lyrics(event_loop);
                }
                _ => {}
            }
            return;
        }

        let scale = self
            .main_win
            .as_ref()
            .map_or(1.0, |w| w.scale_factor() as f32);

        match event {
            WindowEvent::CloseRequested => event_loop.exit(),
            WindowEvent::RedrawRequested => self.redraw_main(),
            WindowEvent::ModifiersChanged(m) => self.modifiers = m.state(),
            WindowEvent::DroppedFile(path) => {
                if path.is_dir() {
                    self.model.add_local_folder(path);
                } else {
                    self.model.add_local_files(vec![path]);
                }
                if let Some(win) = &self.main_win {
                    win.request_redraw();
                }
            }
            WindowEvent::CursorMoved { position, .. } => {
                let x = position.x as f32 / scale;
                let y = position.y as f32 / scale;
                self.cursor = (x, y);
                let hit = self.model.hits.hit(x, y);
                self.model.hover = hit.map(|(a, _)| a);
                if let Some((Action::Slider(kind), r)) = self.model.pressed {
                    self.model.drag_slider(kind, r, x, y);
                }
                if let Some(win) = &self.main_win {
                    win.request_redraw();
                }
            }
            WindowEvent::CursorLeft { .. } => {
                self.model.hover = None;
                if let Some(win) = &self.main_win {
                    win.request_redraw();
                }
            }
            WindowEvent::MouseInput {
                state,
                button: MouseButton::Left,
                ..
            } => {
                let (x, y) = self.cursor;
                let hit = self.model.hits.hit(x, y);
                self.model.hover = hit.map(|(a, _)| a);
                match state {
                    ElementState::Pressed => {
                        self.model.pressed = hit;
                        if let Some((Action::Slider(kind), r)) = hit {
                            self.model.drag_slider(kind, r, x, y);
                        }
                    }
                    ElementState::Released => {
                        if let Some((a, _)) = self.model.pressed.take()
                            && (matches!(a, Action::Slider(_)) || Some(a) == self.model.hover)
                        {
                            self.model.activate(a);
                        }
                        self.process_pending_requests(event_loop);
                    }
                }
                if let Some(win) = &self.main_win {
                    win.request_redraw();
                }
            }
            WindowEvent::MouseWheel { delta, .. } => {
                let rows = match delta {
                    MouseScrollDelta::LineDelta(_, y) => -y,
                    MouseScrollDelta::PixelDelta(pos) => -(pos.y as f32) / (36.0 * scale),
                };
                self.model.scroll(rows);
                if let Some(win) = &self.main_win {
                    win.request_redraw();
                }
            }
            WindowEvent::Ime(Ime::Commit(text)) => {
                if self.model.search_focused {
                    self.model.search_query.push_str(&text);
                    if let Some(win) = &self.main_win {
                        win.request_redraw();
                    }
                }
            }
            WindowEvent::KeyboardInput { event, .. } => {
                if event.state != ElementState::Pressed {
                    return;
                }
                if self.model.search_focused {
                    match &event.logical_key {
                        Key::Named(NamedKey::Escape) => self.model.search_focused = false,
                        Key::Named(NamedKey::Enter) => self.model.submit_search(),
                        Key::Named(NamedKey::Backspace) => {
                            self.model.search_query.pop();
                        }
                        Key::Character(s)
                            if self.modifiers.control_key() && s.eq_ignore_ascii_case("v") =>
                        {
                            if let Some(txt) = read_clipboard_linux() {
                                self.model
                                    .search_query
                                    .push_str(txt.trim_matches(['\r', '\n']));
                            }
                        }
                        _ => {
                            if !self.modifiers.control_key()
                                && !self.modifiers.alt_key()
                                && let Some(txt) = &event.text
                            {
                                for ch in txt.chars() {
                                    if !ch.is_control() {
                                        self.model.search_query.push(ch);
                                    }
                                }
                            }
                        }
                    }
                } else {
                    match &event.logical_key {
                        Key::Named(NamedKey::Space) if !event.repeat => {
                            self.model.activate(Action::Play);
                        }
                        Key::Named(NamedKey::MediaPlayPause) => {
                            self.model.activate(Action::Play);
                        }
                        Key::Named(NamedKey::ArrowLeft | NamedKey::MediaTrackPrevious) => {
                            self.model.activate(Action::Previous);
                        }
                        Key::Named(NamedKey::ArrowRight | NamedKey::MediaTrackNext) => {
                            self.model.activate(Action::Next);
                        }
                        Key::Named(NamedKey::ArrowUp) => {
                            self.model.set_volume(self.model.volume + 0.05);
                        }
                        Key::Named(NamedKey::ArrowDown) => {
                            self.model.set_volume(self.model.volume - 0.05);
                        }
                        Key::Character(c) if c.eq_ignore_ascii_case("m") => {
                            self.model.activate(Action::Mute);
                        }
                        Key::Named(NamedKey::F11) => {
                            self.model.request_toggle_fullscreen = true;
                            self.process_pending_requests(event_loop);
                        }
                        Key::Named(NamedKey::Home) => {
                            self.model.follow = true;
                        }
                        Key::Named(NamedKey::Escape) => {
                            if self.model.modal != Modal::None {
                                self.model.modal = Modal::None;
                            } else if self.model.fullscreen {
                                self.model.request_toggle_fullscreen = true;
                                self.process_pending_requests(event_loop);
                            } else if self.model.now_playing {
                                if !self.model.follow {
                                    self.model.follow = true;
                                } else {
                                    self.model.now_playing = false;
                                }
                            }
                        }
                        _ => return,
                    }
                }
                if let Some(win) = &self.main_win {
                    win.request_redraw();
                }
            }
            _ => {}
        }
    }
}

fn current_lyric_overlay(m: &Model) -> (String, String, f32) {
    if let Some(idx) = m.active_lyric()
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
        return (
            line.text.clone(),
            if m.settings.lyric_trans {
                line.translation.clone()
            } else {
                String::new()
            },
            prog,
        );
    }
    let fallback = m
        .current_track()
        .map(|t| format!("{} - {}", t.title, t.artist))
        .unwrap_or_else(|| "Cloudy-RS 桌面歌词".into());
    (fallback, String::new(), 1.0)
}

fn pick_folder_linux() -> Option<PathBuf> {
    if let Ok(out) = Command::new("zenity")
        .args([
            "--file-selection",
            "--directory",
            "--title=选择本地音乐文件夹",
        ])
        .output()
        && out.status.success()
    {
        let s = String::from_utf8_lossy(&out.stdout).trim().to_owned();
        if !s.is_empty() {
            return Some(PathBuf::from(s));
        }
    }
    if let Ok(out) = Command::new("kdialog")
        .args([
            "--getexistingdirectory",
            ".",
            "--title",
            "选择本地音乐文件夹",
        ])
        .output()
        && out.status.success()
    {
        let s = String::from_utf8_lossy(&out.stdout).trim().to_owned();
        if !s.is_empty() {
            return Some(PathBuf::from(s));
        }
    }
    None
}

fn pick_files_linux() -> Vec<PathBuf> {
    if let Ok(out) = Command::new("zenity")
        .args([
            "--file-selection",
            "--multiple",
            "--separator=\n",
            "--title=打开音频文件",
            "--file-filter=音频文件 | *.mp3 *.flac *.m4a *.wav *.aif *.aiff *.ogg *.aac",
        ])
        .output()
        && out.status.success()
    {
        return String::from_utf8_lossy(&out.stdout)
            .lines()
            .map(str::trim)
            .filter(|s| !s.is_empty())
            .map(PathBuf::from)
            .collect();
    }
    if let Ok(out) = Command::new("kdialog")
        .args([
            "--getopenfilename",
            ".",
            "*.mp3 *.flac *.m4a *.wav *.aif *.aiff *.ogg *.aac|音频文件",
        ])
        .output()
        && out.status.success()
    {
        let s = String::from_utf8_lossy(&out.stdout).trim().to_owned();
        if !s.is_empty() {
            return vec![PathBuf::from(s)];
        }
    }
    Vec::new()
}

fn read_clipboard_linux() -> Option<String> {
    for (cmd, args) in [
        ("wl-paste", &["--no-newline"][..]),
        ("xclip", &["-o", "-selection", "clipboard"][..]),
        ("xsel", &["--clipboard", "--output"][..]),
    ] {
        if let Ok(out) = Command::new(cmd).args(args).output()
            && out.status.success()
        {
            return Some(String::from_utf8_lossy(&out.stdout).into_owned());
        }
    }
    None
}
