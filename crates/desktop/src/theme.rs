//! Design tokens matching `docs/ui.md` and `internal/app/ui_kit.go`.
use cloudy_storage::settings::Appearance;

pub const CORNER_SM: f32 = 8.0;
pub const CORNER_MD: f32 = 14.0;
pub const CORNER_LG: f32 = 20.0;
pub const CORNER_XL: f32 = 26.0;

pub const DANGER: u32 = 0xe5484d;
pub const WHITE: u32 = 0xffffff;

#[derive(Clone, Copy, Debug)]
pub struct Color {
    pub rgb: u32,
    pub alpha: f32,
}

impl Color {
    pub const fn rgba(rgb: u32, alpha: f32) -> Self {
        Self { rgb, alpha }
    }
    pub const fn hex(rgb: u32) -> Self {
        Self { rgb, alpha: 1.0 }
    }
    pub fn with_alpha(self, alpha: f32) -> Self {
        Self {
            rgb: self.rgb,
            alpha: (self.alpha * alpha).clamp(0.0, 1.0),
        }
    }
}

#[derive(Clone, Copy, Debug)]
pub struct Palette {
    pub dark: bool,
    pub bg: Color,
    pub sidebar: Color,
    pub card: Color,
    pub surface: Color,
    pub text: Color,
    pub muted: Color,
    pub faint: Color,
    pub hairline: Color,
    pub hover: Color,
    pub accent: Color,
    pub bar_bg: Color,
    pub modal_bg: Color,
}

impl Palette {
    pub fn resolve(appearance: Appearance, accent_rgb: u32) -> Self {
        let dark = match appearance {
            Appearance::Dark => true,
            Appearance::Light => false,
            Appearance::System => system_prefers_dark(),
        };
        let accent = Color::hex(if accent_rgb == 0 {
            0xfa586a
        } else {
            accent_rgb
        });
        if dark {
            Self {
                dark: true,
                bg: Color::hex(0x141416),
                sidebar: Color::hex(0x1c1c1f),
                card: Color::rgba(0xffffff, 0.045),
                surface: Color::hex(0x232327),
                text: Color::hex(0xf5f5f7),
                muted: Color::rgba(0xebebf5, 0.56),
                faint: Color::rgba(0xebebf5, 0.30),
                hairline: Color::rgba(0xffffff, 0.07),
                hover: Color::rgba(0xffffff, 0.06),
                accent,
                bar_bg: Color::rgba(0x1f1f24, 0.96),
                modal_bg: Color::hex(0x1e1e23),
            }
        } else {
            Self {
                dark: false,
                bg: Color::hex(0xffffff),
                sidebar: Color::hex(0xf4f4f6),
                card: Color::rgba(0x000000, 0.032),
                surface: Color::hex(0xefeff2),
                text: Color::hex(0x1d1d1f),
                muted: Color::rgba(0x3c3c43, 0.62),
                faint: Color::rgba(0x3c3c43, 0.32),
                hairline: Color::rgba(0x000000, 0.07),
                hover: Color::rgba(0x000000, 0.045),
                accent,
                bar_bg: Color::rgba(0xf9f9fb, 0.96),
                modal_bg: Color::hex(0xfafafc),
            }
        }
    }
}

/// Detect Windows dark mode preference via HKCU Personalize\AppsUseLightTheme.
#[cfg(windows)]
pub fn system_prefers_dark() -> bool {
    use windows::{Win32::System::Registry::*, core::w};
    unsafe {
        let mut key = HKEY::default();
        let subkey = w!("Software\\Microsoft\\Windows\\CurrentVersion\\Themes\\Personalize");
        if RegOpenKeyExW(HKEY_CURRENT_USER, subkey, 0, KEY_READ, &mut key).is_err() {
            return true;
        }
        let mut val: u32 = 0;
        let mut size = size_of::<u32>() as u32;
        let ok = RegQueryValueExW(
            key,
            w!("AppsUseLightTheme"),
            None,
            None,
            Some((&mut val as *mut u32).cast()),
            Some(&mut size),
        )
        .is_ok();
        let _ = RegCloseKey(key);
        if ok { val == 0 } else { true }
    }
}

/// Detect Linux/Unix dark mode preference via GTK_THEME, GNOME gsettings, or KDE kdeglobals.
#[cfg(not(windows))]
pub fn system_prefers_dark() -> bool {
    if let Ok(theme) = std::env::var("GTK_THEME") {
        let lower = theme.to_ascii_lowercase();
        if lower.contains("dark") {
            return true;
        }
        if lower.contains("light") {
            return false;
        }
    }
    if let Ok(out) = std::process::Command::new("gsettings")
        .args(["get", "org.gnome.desktop.interface", "color-scheme"])
        .output()
        && out.status.success()
    {
        let s = String::from_utf8_lossy(&out.stdout).to_ascii_lowercase();
        if s.contains("prefer-dark") {
            return true;
        }
        if s.contains("prefer-light") || s.contains("default") {
            return false;
        }
    }
    if let Ok(home) = std::env::var("HOME")
        && let Ok(text) =
            std::fs::read_to_string(std::path::Path::new(&home).join(".config/kdeglobals"))
    {
        for line in text.lines() {
            if let Some(rest) = line.strip_prefix("ColorScheme=") {
                let lower = rest.to_ascii_lowercase();
                if lower.contains("dark") {
                    return true;
                }
                if lower.contains("light") {
                    return false;
                }
            }
        }
    }
    true
}
