use super::*;
use crate::model::{SettingsTab, SliderKind};
use cloudy_playback::Player;
use cloudy_storage::{AppDirs, settings::MotionLevel};

struct HiddenWindow(HWND);
impl Drop for HiddenWindow {
    fn drop(&mut self) {
        unsafe {
            let _ = DestroyWindow(self.0);
            RoUninitialize();
        }
    }
}

fn point(win: &Window, hwnd: HWND, action: Action, fraction: f32) -> LPARAM {
    let r = win
        .model
        .hits
        .zones
        .iter()
        .rev()
        .find(|z| z.action == action)
        .unwrap_or_else(|| panic!("Control not reachable: {action:?}"))
        .rect;
    let scale = unsafe { GetDpiForWindow(hwnd) } as f32 / 96.;
    let x = ((r.left + (r.right - r.left) * fraction) * scale).round() as isize;
    let y = ((r.top + r.bottom) * 0.5 * scale).round() as isize;
    LPARAM(x | (y << 16))
}

fn click(win: &mut Window, hwnd: HWND, action: Action) -> Result<()> {
    let pos = point(win, hwnd, action, 0.5);
    for msg in [WM_LBUTTONDOWN, WM_LBUTTONUP] {
        win.handle(hwnd, msg, WPARAM(0), pos)?;
    }
    Ok(())
}

fn hidden_window() -> Result<HiddenWindow> {
    let hwnd = unsafe {
        RoInitialize(RO_INIT_SINGLETHREADED)?;
        CreateWindowExW(
            WS_EX_TOOLWINDOW,
            w!("STATIC"),
            w!("Cloudy input"),
            WS_POPUP,
            0,
            0,
            1160,
            740,
            None,
            None,
            None,
            None,
        )
    };
    assert_ne!(hwnd.0, 0);
    Ok(HiddenWindow(hwnd))
}

// Check the OS binding and cover stream while leaving the real media session disabled.
#[test]
#[ignore = "requires a Windows desktop with SMTC"]
fn system_media_binding() -> Result<()> {
    let window = hidden_window()?;
    let _binding = media_controls::Controls::new(window.0)?;
    let image = vec![255; (crate::art::SIDE * crate::art::SIDE * 4) as usize];
    assert!(media_controls::thumbnail(&image).is_some());
    Ok(())
}

// Exercise Win32 input and the painted controls together, including lost capture and modal scrolling.
#[test]
fn native_input() -> Result<()> {
    let hidden = hidden_window()?;
    let hwnd = hidden.0;
    let root = std::env::temp_dir().join(format!(
        "cloudy-window-{}-{}",
        std::process::id(),
        fastrand::u64(..)
    ));
    let files = vec![
        PathBuf::from(env!("CARGO_MANIFEST_DIR")).join("../../tests/fixtures/player/seek.flac"),
    ];
    let (player, _out) = Player::offline(48000)?;
    let mut win = Window {
        model: Model::new(
            AppDirs::from_root(&root),
            player,
            files,
            Some(MotionLevel::Off),
            true,
            Duration::ZERO,
        ),
        canvas: Canvas::new()?,
        desktop_lyrics: DesktopLyrics::new(),
        tick: Instant::now(),
        saved_placement: None,
        saved_mini_rect: None,
        tray_added: false,
        media: None,
        taskbar: None,
        automation: None,
    };
    win.model.now_playing = true;
    while !win.model.ready() {
        win.model.tick(0.)?;
        std::thread::yield_now();
    }
    let paint = |w: &mut Window| w.handle(hwnd, WM_PAINT, WPARAM(0), LPARAM(0));
    paint(&mut win)?;
    let progress = Action::Slider(SliderKind::Progress);
    let mid = point(&win, hwnd, progress, 0.5);
    let start = point(&win, hwnd, progress, 0.2);
    win.handle(hwnd, WM_LBUTTONDOWN, WPARAM(0), start)?;
    win.handle(hwnd, WM_MOUSEMOVE, WPARAM(0), mid)?;
    assert!(win.model.time().abs_diff(Duration::from_millis(2500)) < Duration::from_millis(40));
    assert_eq!(win.model.player.position(), Duration::ZERO);
    win.handle(hwnd, WM_CAPTURECHANGED, WPARAM(0), LPARAM(0))?;
    win.handle(hwnd, WM_LBUTTONUP, WPARAM(0), mid)?;
    assert_eq!(win.model.time(), Duration::ZERO);
    click(&mut win, hwnd, progress)?;
    assert!(
        win.model
            .player
            .position()
            .abs_diff(Duration::from_millis(2500))
            < Duration::from_millis(40)
    );
    win.handle(hwnd, WM_KEYDOWN, WPARAM(0x20), LPARAM(0))?;
    assert!(!win.model.player.is_paused());
    win.handle(hwnd, WM_KEYDOWN, WPARAM(0x20), LPARAM(1 << 30))?;
    assert!(!win.model.player.is_paused());
    win.handle(hwnd, WM_KEYDOWN, WPARAM(0x20), LPARAM(0))?;
    assert!(win.model.player.is_paused());
    let modal = Modal::Settings(SettingsTab::Playback);
    click(&mut win, hwnd, Action::OpenModal(modal))?;
    assert_eq!(win.model.modal, modal);
    paint(&mut win)?;
    win.handle(
        hwnd,
        WM_MOUSEWHEEL,
        WPARAM((-1200i16 as u16 as usize) << 16),
        LPARAM(0),
    )?;
    paint(&mut win)?;
    let before = win.model.settings.more_words;
    click(&mut win, hwnd, Action::ToggleMoreWords)?;
    assert_ne!(win.model.settings.more_words, before);
    win.handle(hwnd, WM_KEYDOWN, WPARAM(0x1b), LPARAM(0))?;
    assert_eq!(win.model.modal, Modal::None);
    assert!(win.model.now_playing && win.model.player.is_paused());
    Ok(())
}
