//! Application settings schema and audio effect presets matching Cloudy's defaults.
use crate::{AppDirs, Result, read_json, write_json_atomic};
use cloudy_core::audio::effects::{ORBIT, Room, SPEAKERS, Settings as DspSettings};
use serde::{Deserialize, Serialize};
use std::path::PathBuf;

#[derive(Clone, Copy, Debug, Default, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "lowercase")]
pub enum Appearance {
    Light,
    #[default]
    Dark,
    System,
}

impl Appearance {
    pub fn label(self) -> &'static str {
        match self {
            Self::Light => "浅色",
            Self::Dark => "深色",
            Self::System => "跟随系统",
        }
    }
}

#[derive(Clone, Copy, Debug, Default, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "lowercase")]
pub enum BackdropStyle {
    #[default]
    Silk,
    Smoke,
    Ripple,
    Pixel,
    Static,
}

impl BackdropStyle {
    pub const ALL: [Self; 5] = [
        Self::Silk,
        Self::Smoke,
        Self::Ripple,
        Self::Pixel,
        Self::Static,
    ];

    pub fn label(self) -> &'static str {
        match self {
            Self::Silk => "丝绸",
            Self::Smoke => "烟雾",
            Self::Ripple => "波纹",
            Self::Pixel => "隐现",
            Self::Static => "静态",
        }
    }
}

#[derive(Clone, Copy, Debug, Default, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "lowercase")]
pub enum MotionLevel {
    #[default]
    Full,
    Lite,
    Off,
}

impl MotionLevel {
    pub fn label(self) -> &'static str {
        match self {
            Self::Full => "完整",
            Self::Lite => "精简",
            Self::Off => "关",
        }
    }
}

#[derive(Clone, Copy, Debug, Default, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "lowercase")]
pub enum AudioQuality {
    Standard,
    Higher,
    Exhigh,
    #[default]
    Lossless,
    Hires,
    Jymaster,
}

impl AudioQuality {
    pub const ALL: [Self; 6] = [
        Self::Standard,
        Self::Higher,
        Self::Exhigh,
        Self::Lossless,
        Self::Hires,
        Self::Jymaster,
    ];

    pub fn api_level(self) -> &'static str {
        match self {
            Self::Standard => "standard",
            Self::Higher => "higher",
            Self::Exhigh => "exhigh",
            Self::Lossless => "lossless",
            Self::Hires => "hires",
            Self::Jymaster => "jymaster",
        }
    }

    pub fn label(self) -> &'static str {
        match self {
            Self::Standard => "标准",
            Self::Higher => "较高",
            Self::Exhigh => "极高",
            Self::Lossless => "无损",
            Self::Hires => "Hi-Res",
            Self::Jymaster => "超清母带",
        }
    }
}

#[derive(Clone, Copy, Debug)]
pub struct EffectPresetDef {
    pub id: &'static str,
    pub label: &'static str,
    pub desc: &'static str,
    pub bands: [f64; 10],
    pub bass: f64,
    pub width: f64,
    pub vocal: f64,
    pub loudness: f64,
}

pub const EFFECT_PRESETS: &[EffectPresetDef] = &[
    EffectPresetDef {
        id: "flat",
        label: "原声",
        desc: "不做处理，保留录音原貌",
        bands: [0.0; 10],
        bass: 0.0,
        width: 0.0,
        vocal: 0.0,
        loudness: 0.0,
    },
    EffectPresetDef {
        id: "pop",
        label: "流行",
        desc: "人声靠前，节奏明快",
        bands: [-1.0, 0.0, 1.5, 3.0, 3.5, 2.5, 1.0, 0.0, 1.0, 1.5],
        bass: 0.15,
        width: 0.1,
        vocal: 0.2,
        loudness: 0.0,
    },
    EffectPresetDef {
        id: "rock",
        label: "摇滚",
        desc: "鼓点有力，吉他明亮",
        bands: [4.0, 3.0, 2.0, 0.0, -1.5, -1.0, 1.0, 2.5, 3.5, 4.0],
        bass: 0.2,
        width: 0.15,
        vocal: 0.0,
        loudness: 0.0,
    },
    EffectPresetDef {
        id: "jazz",
        label: "爵士",
        desc: "温暖松弛，像在小酒馆",
        bands: [3.0, 2.0, 1.0, 2.0, -1.0, -1.0, 0.0, 1.0, 2.0, 3.0],
        bass: 0.0,
        width: 0.2,
        vocal: 0.0,
        loudness: 0.0,
    },
    EffectPresetDef {
        id: "classical",
        label: "古典",
        desc: "层次开阔，弦乐通透",
        bands: [4.0, 3.0, 2.0, 1.0, -1.0, -1.0, 0.0, 2.0, 3.0, 4.0],
        bass: 0.0,
        width: 0.3,
        vocal: 0.0,
        loudness: 0.0,
    },
    EffectPresetDef {
        id: "electronic",
        label: "电子",
        desc: "低频饱满，高频闪亮",
        bands: [4.0, 3.5, 1.0, 0.0, -2.0, 1.5, 1.0, 1.0, 3.0, 4.0],
        bass: 0.35,
        width: 0.25,
        vocal: 0.0,
        loudness: 0.0,
    },
    EffectPresetDef {
        id: "vocal",
        label: "人声",
        desc: "突出歌声，听清每个字",
        bands: [-2.0, -2.0, -1.0, 1.0, 3.0, 4.0, 3.5, 1.5, 0.0, -1.0],
        bass: 0.0,
        width: 0.0,
        vocal: 0.6,
        loudness: 0.0,
    },
    EffectPresetDef {
        id: "bass",
        label: "重低音",
        desc: "低频下潜，鼓点更震撼",
        bands: [6.0, 5.0, 4.0, 2.0, 0.0, 0.0, 0.0, 0.0, 0.0, 0.0],
        bass: 0.5,
        width: 0.0,
        vocal: 0.0,
        loudness: 0.0,
    },
    EffectPresetDef {
        id: "night",
        label: "夜间",
        desc: "高音柔和，音量平稳不吵人",
        bands: [0.0, 0.0, 0.0, 0.0, 0.0, 0.0, -1.0, -2.0, -3.5, -5.0],
        bass: 0.0,
        width: 0.0,
        vocal: 0.0,
        loudness: 0.6,
    },
];

#[derive(Clone, Copy, Debug)]
pub struct RoomDef {
    pub id: &'static str,
    pub label: &'static str,
    pub size: f64,
    pub damp: f64,
    pub wet: f64,
}

pub const ROOM_DEFS: &[RoomDef] = &[
    RoomDef {
        id: "",
        label: "无",
        size: 0.0,
        damp: 0.0,
        wet: 0.0,
    },
    RoomDef {
        id: "bathroom",
        label: "浴室",
        size: 0.42,
        damp: 0.08,
        wet: 0.32,
    },
    RoomDef {
        id: "church",
        label: "教堂",
        size: 0.95,
        damp: 0.25,
        wet: 0.38,
    },
    RoomDef {
        id: "concert",
        label: "演唱会",
        size: 0.86,
        damp: 0.35,
        wet: 0.34,
    },
    RoomDef {
        id: "hall",
        label: "大厅",
        size: 0.78,
        damp: 0.45,
        wet: 0.28,
    },
    RoomDef {
        id: "room",
        label: "房间",
        size: 0.50,
        damp: 0.55,
        wet: 0.20,
    },
];

#[derive(Clone, Debug, PartialEq, Serialize, Deserialize)]
#[serde(default)]
pub struct AudioEffectsConfig {
    pub enabled: bool,
    pub preset: String,
    pub bands: [f64; 10],
    pub bass: f64,
    pub treble: f64,
    pub width: f64,
    pub depth: f64,
    pub vocal: f64,
    pub loudness: f64,
    pub room: String,
    pub spatial: String, // "", "8d", "360"
    pub orbit: f64,
}

impl Default for AudioEffectsConfig {
    fn default() -> Self {
        Self {
            enabled: false,
            preset: "flat".into(),
            bands: [0.0; 10],
            bass: 0.0,
            treble: 0.0,
            width: 0.0,
            depth: 0.0,
            vocal: 0.0,
            loudness: 0.0,
            room: String::new(),
            spatial: String::new(),
            orbit: 0.35,
        }
    }
}

impl AudioEffectsConfig {
    pub fn apply_preset(&mut self, id: &str) {
        if let Some(p) = EFFECT_PRESETS.iter().find(|p| p.id == id) {
            self.enabled = id != "flat";
            self.preset = p.id.to_owned();
            self.bands = p.bands;
            self.bass = p.bass;
            self.treble = 0.0;
            self.width = p.width;
            self.depth = 0.0;
            self.vocal = p.vocal;
            self.loudness = p.loudness;
        }
    }

    pub fn to_dsp(&self) -> DspSettings {
        if !self.enabled {
            return DspSettings::default();
        }
        let room_def = ROOM_DEFS
            .iter()
            .find(|r| r.id == self.room)
            .copied()
            .unwrap_or(ROOM_DEFS[0]);
        let spatial = match self.spatial.as_str() {
            "8d" => ORBIT,
            "360" => SPEAKERS,
            _ => 0,
        };
        DspSettings {
            bands: self.bands,
            bass: self.bass.clamp(-1.0, 1.0),
            treble: self.treble.clamp(-1.0, 1.0),
            width: self.width.clamp(0.0, 1.0),
            depth: self.depth.clamp(0.0, 1.0),
            vocal: self.vocal.clamp(0.0, 1.0),
            loudness: self.loudness.clamp(0.0, 1.0),
            orbit: self.orbit.clamp(0.0, 1.0),
            room: Room {
                size: room_def.size,
                damp: room_def.damp,
                wet: room_def.wet,
            },
            spatial,
        }
    }
}

pub const ACCENT_SWATCHES: &[(&str, u32)] = &[
    ("绯红", 0xfa586a),
    ("珊瑚", 0xff6b4a),
    ("琥珀", 0xf0a030),
    ("青翠", 0x34c759),
    ("海蓝", 0x0a84ff),
    ("靛紫", 0x7c5cff),
    ("玫粉", 0xff4f9a),
];

#[derive(Clone, Debug, PartialEq, Serialize, Deserialize)]
#[serde(default)]
pub struct AppSettings {
    pub appearance: Appearance,
    pub accent_rgb: u32,
    pub accent_cover: bool,
    pub motion: MotionLevel,
    pub backdrop: BackdropStyle,
    pub power_saver: bool,
    pub quality: AudioQuality,
    pub normalize_loudness: bool,
    pub playback_speed: f32,
    pub fade_ms: u32,
    pub audio_device: String,
    pub download_dir: Option<PathBuf>,
    pub discord_rpc: bool,
    pub lyric_blur: bool,
    pub lyric_blur_level: f32,
    pub lyric_trans: bool,
    pub lyric_roman: bool,
    pub lyric_scale: f32,
    pub lyric_glow: bool,
    pub more_words: bool,
    pub effects: AudioEffectsConfig,
    pub local_folders: Vec<PathBuf>,
    pub volume: f32,
    pub muted: bool,
    pub desktop_lyrics: bool,
    pub desktop_lyrics_locked: bool,
    pub close_to_tray: bool,
    pub taskbar_progress: bool,
    pub automix: bool,
}

impl Default for AppSettings {
    fn default() -> Self {
        Self {
            appearance: Appearance::Dark,
            accent_rgb: 0xfa586a,
            accent_cover: false,
            motion: MotionLevel::Full,
            backdrop: BackdropStyle::Silk,
            power_saver: false,
            quality: AudioQuality::Lossless,
            normalize_loudness: true,
            playback_speed: 1.0,
            fade_ms: 400,
            audio_device: String::new(),
            download_dir: None,
            discord_rpc: false,
            lyric_blur: true,
            lyric_blur_level: 0.5,
            lyric_trans: true,
            lyric_roman: false,
            lyric_scale: 1.0,
            lyric_glow: true,
            more_words: true,
            effects: AudioEffectsConfig::default(),
            local_folders: Vec::new(),
            volume: 0.5,
            muted: false,
            desktop_lyrics: false,
            desktop_lyrics_locked: false,
            close_to_tray: false,
            taskbar_progress: true,
            automix: false,
        }
    }
}

impl AppSettings {
    pub fn load(dirs: &AppDirs) -> Self {
        read_json(&dirs.settings_path())
            .ok()
            .flatten()
            .unwrap_or_default()
    }

    pub fn save(&self, dirs: &AppDirs) -> Result<()> {
        write_json_atomic(&dirs.settings_path(), self)
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    // Effect presets translate to DSP settings and round-trip through JSON persistence.
    #[test]
    fn settings_and_presets_roundtrip() -> Result<()> {
        let root = std::env::temp_dir().join(format!("cloudy-rs-set-{}", std::process::id()));
        let dirs = AppDirs::from_root(&root);
        let mut s = AppSettings {
            appearance: Appearance::Light,
            ..Default::default()
        };
        s.effects.apply_preset("rock");
        s.effects.room = "concert".into();
        s.effects.spatial = "8d".into();
        let dsp = s.effects.to_dsp();
        assert_eq!(dsp.bands[0], 4.0);
        assert_eq!(dsp.spatial, ORBIT);
        assert!(dsp.room.wet > 0.3);

        s.save(&dirs)?;
        let loaded = AppSettings::load(&dirs);
        assert_eq!(loaded, s);
        let _ = std::fs::remove_dir_all(&root);
        Ok(())
    }
}
