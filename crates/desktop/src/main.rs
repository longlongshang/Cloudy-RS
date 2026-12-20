//! Cross-platform native entry point (Windows Direct2D/Win32 & Linux Wayland/X11).
#![cfg_attr(windows, windows_subsystem = "windows")]

mod art;
mod automation;
mod canvas;
mod cli;
#[cfg(all(windows, not(feature = "soft-renderer")))]
mod desktop_lyrics;
mod discord;
mod media;
#[cfg(target_os = "linux")]
mod media_linux;
#[cfg(all(windows, not(feature = "soft-renderer")))]
mod media_win;
mod model;
mod theme;
mod view;
mod view_modals;
mod view_nowplaying;
mod view_pages;

#[cfg(all(windows, not(feature = "soft-renderer")))]
mod window;

#[cfg(any(not(windows), feature = "soft-renderer"))]
mod window_winit;

fn main() {
    if std::env::args_os().any(|v| v == "--version" || v == "-V") {
        println!("cloudy-desktop {}", env!("CARGO_PKG_VERSION"));
        return;
    }

    #[cfg(all(windows, not(feature = "soft-renderer")))]
    let res = window::run();

    #[cfg(any(not(windows), feature = "soft-renderer"))]
    let res = window_winit::run();

    if let Err(e) = res {
        eprintln!("{e}");
        if !std::env::args_os().any(|v| v == "--capture") {
            #[cfg(all(windows, not(feature = "soft-renderer")))]
            window::error(&e.to_string());
            #[cfg(any(not(windows), feature = "soft-renderer"))]
            window_winit::error(&e.to_string());
        }
        std::process::exit(1);
    }
}
