//! Shared CLI argument parsing and isolated preview setup for Windows and Linux.
use crate::model::{Modal, Model, NpTab, Page, SettingsTab};
use cloudy_playback::Result;
use cloudy_storage::{
    AppDirs,
    settings::{Appearance, MotionLevel},
};
use std::{path::PathBuf, time::Duration};

pub struct LaunchOptions {
    pub files: Vec<PathBuf>,
    pub capture: Option<PathBuf>,
    pub pos: Duration,
    pub size: (i32, i32),
    pub motion_override: Option<MotionLevel>,
    pub page: Option<String>,
    pub theme: Option<Appearance>,
    pub isolated: bool,
}

impl LaunchOptions {
    pub fn parse() -> Result<Self> {
        let mut files = vec![];
        let mut args = std::env::args_os().skip(1);
        let mut capture = None;
        let mut pos = Duration::ZERO;
        let mut size = (1160, 740);
        let mut motion_override = None;
        let mut page = None;
        let mut theme = None;
        let mut isolated = false;

        while let Some(arg) = args.next() {
            if arg == "--capture" {
                capture = Some(PathBuf::from(args.next().ok_or("missing capture path")?));
            } else if arg == "--at" {
                pos = Duration::try_from_secs_f64(
                    args.next()
                        .ok_or("missing seek time")?
                        .to_string_lossy()
                        .parse()?,
                )?;
            } else if arg == "--size" {
                let val = args.next().ok_or("missing capture size")?;
                let text = val.to_string_lossy();
                let (w, h) = text.split_once('x').ok_or("expected WIDTHxHEIGHT")?;
                size = (w.parse()?, h.parse()?);
            } else if arg == "--page" {
                page = Some(
                    args.next()
                        .ok_or("missing page name")?
                        .to_string_lossy()
                        .into_owned(),
                );
            } else if arg == "--theme" {
                let v = args
                    .next()
                    .ok_or("missing theme")?
                    .to_string_lossy()
                    .to_ascii_lowercase();
                theme = Some(match v.as_str() {
                    "light" => Appearance::Light,
                    "dark" => Appearance::Dark,
                    _ => Appearance::System,
                });
            } else if arg == "--isolated" {
                isolated = true;
            } else if arg == "--no-motion" {
                motion_override = Some(MotionLevel::Off);
            } else if arg.to_string_lossy().starts_with("--") {
                return Err(format!("unknown option: {}", arg.to_string_lossy()).into());
            } else {
                files.push(PathBuf::from(arg));
            }
        }
        Ok(Self {
            files,
            capture,
            pos,
            size,
            motion_override,
            page,
            theme,
            isolated,
        })
    }

    pub fn dirs(&self) -> AppDirs {
        if self.isolated || self.capture.is_some() {
            AppDirs::from_root(
                std::env::temp_dir().join(format!("cloudy-rs-iso-{}", std::process::id())),
            )
        } else {
            AppDirs::standard()
        }
    }
}

pub fn apply_page_arg(m: &mut Model, page: &str) {
    match page {
        "nowplaying" => {
            m.now_playing = true;
            m.np_progress = 1.0;
            m.np_tab = NpTab::Lyrics;
        }
        "flow" => {
            m.now_playing = true;
            m.np_progress = 1.0;
            m.np_tab = NpTab::Flow;
        }
        "analysis" => {
            m.now_playing = true;
            m.np_progress = 1.0;
            m.np_tab = NpTab::Analysis;
        }
        "discovery" => {
            m.now_playing = false;
            m.np_progress = 0.0;
            m.page = Page::Discovery;
        }
        "local" => {
            m.now_playing = false;
            m.np_progress = 0.0;
            m.page = Page::Local;
            let dir =
                PathBuf::from(env!("CARGO_MANIFEST_DIR")).join("../../internal/local/testdata");
            m.local_lib.scan(&[dir]);
        }
        "settings" => {
            m.now_playing = false;
            m.np_progress = 0.0;
            m.page = Page::Local;
            m.modal = Modal::Settings(SettingsTab::Appearance);
        }
        "effects" => {
            m.now_playing = false;
            m.np_progress = 0.0;
            m.modal = Modal::Effects;
        }
        "login" => {
            m.now_playing = false;
            m.np_progress = 0.0;
            m.modal = Modal::Login;
            if let Ok(mat) = cloudy_netease::NeteaseClient::qr_matrix("cloudy-rs-demo-preview") {
                m.qr_matrix = Some(mat);
            }
        }
        _ => {}
    }
}
