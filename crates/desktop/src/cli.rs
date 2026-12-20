//! Shared CLI argument parsing and isolated preview setup for Windows and Linux.
use crate::model::{Modal, Model, NpTab, Page, SettingsTab};
use cloudy_netease::{
    Album, AlbumProfile, Artist, ArtistProfile, CloudDrive, Comment, CommentIp, CommentUser,
    CommentsPage, Podcast, Profile, Track,
};
use cloudy_playback::{Player, Result};
use cloudy_storage::{
    AppDirs,
    download::{DownloadItem, DownloadStatus},
    session::SavedTrack,
    settings::{AppSettings, Appearance, BackdropStyle, MotionLevel},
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
    pub fn open_player(&self, dirs: &AppDirs) -> Result<(Player, bool)> {
        if self.capture.is_some() || self.isolated {
            return Ok((Player::offline(48000)?.0, true));
        }
        let device = AppSettings::load(dirs).audio_device;
        let preferred = (!device.is_empty()).then_some(device.as_str());
        match Player::open_device(preferred) {
            Ok(player) => Ok((player, false)),
            Err(error) => {
                eprintln!("Cloudy-RS: audio device unavailable ({error}), starting offline");
                Ok((Player::offline(48000)?.0, true))
            }
        }
    }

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
        "ripple" => {
            m.now_playing = true;
            m.np_progress = 1.0;
            m.np_tab = NpTab::Lyrics;
            m.settings.backdrop = BackdropStyle::Ripple;
            m.backdrop_phase = 3.2;
        }
        "pixel" => {
            m.now_playing = true;
            m.np_progress = 1.0;
            m.np_tab = NpTab::Lyrics;
            m.settings.backdrop = BackdropStyle::Pixel;
            m.backdrop_phase = 2.4;
        }
        "smoke" => {
            m.now_playing = true;
            m.np_progress = 1.0;
            m.np_tab = NpTab::Lyrics;
            m.settings.backdrop = BackdropStyle::Smoke;
            m.backdrop_phase = 1.8;
        }
        "mini" => {
            m.mini_mode = true;
            m.now_playing = false;
            m.np_progress = 0.0;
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
        "fm" => {
            m.now_playing = false;
            m.np_progress = 0.0;
            m.page = Page::PersonalFm;
            if m.fm_tracks.is_empty() {
                m.fm_tracks = demo_tracks();
            }
        }
        "artist" => {
            m.now_playing = false;
            m.np_progress = 0.0;
            m.page = Page::Artist(1001);
            m.active_artist = Some(ArtistProfile {
                id: 1001,
                name: "Cloudy Demo Artist".into(),
                brief_desc:
                    "独立音乐人与编曲制作人，擅长电子氛围与原声弦乐融合，带来沉浸式高解析听感体验。"
                        .into(),
                music_size: 42,
                album_size: 6,
                songs: demo_tracks(),
                albums: vec![
                    AlbumProfile {
                        id: 201,
                        name: "Midnight Resonance".into(),
                        size: 10,
                        ..Default::default()
                    },
                    AlbumProfile {
                        id: 202,
                        name: "Glass Horizons".into(),
                        size: 8,
                        ..Default::default()
                    },
                    AlbumProfile {
                        id: 203,
                        name: "Acoustic Echoes".into(),
                        size: 12,
                        ..Default::default()
                    },
                ],
                ..Default::default()
            });
        }
        "cloud" => {
            m.now_playing = false;
            m.np_progress = 0.0;
            m.page = Page::Cloud;
            m.cloud_drive = Some(CloudDrive {
                songs: demo_tracks(),
                used_bytes: 3_420_000_000,
                max_bytes: 100_000_000_000,
                ..Default::default()
            });
        }
        "podcast" => {
            m.now_playing = false;
            m.np_progress = 0.0;
            m.page = Page::Podcast;
            m.podcasts_rec = vec![
                Podcast {
                    id: 301,
                    name: "声波实验室".into(),
                    category: "科技".into(),
                    program_count: 68,
                    dj: Profile {
                        nickname: "音频研究所".into(),
                        ..Default::default()
                    },
                    ..Default::default()
                },
                Podcast {
                    id: 302,
                    name: "深夜黑胶电台".into(),
                    category: "音乐故事".into(),
                    program_count: 142,
                    dj: Profile {
                        nickname: "FM 98.6".into(),
                        ..Default::default()
                    },
                    ..Default::default()
                },
                Podcast {
                    id: 303,
                    name: "城市漫游指南".into(),
                    category: "人文".into(),
                    program_count: 54,
                    dj: Profile {
                        nickname: "白噪音社".into(),
                        ..Default::default()
                    },
                    ..Default::default()
                },
            ];
        }
        "downloads" => {
            m.now_playing = false;
            m.np_progress = 0.0;
            m.page = Page::Downloads;
            if m.downloads.items.is_empty() {
                m.downloads.items = vec![
                    DownloadItem {
                        job_id: 1,
                        track: SavedTrack {
                            id: 11,
                            title: "星河漫步 (Hi-Res)".into(),
                            artist: "Cloudy Demo Artist".into(),
                            album: "Midnight Resonance".into(),
                            ..Default::default()
                        },
                        status: DownloadStatus::Running {
                            done: 24_500_000,
                            total: 42_000_000,
                        },
                    },
                    DownloadItem {
                        job_id: 2,
                        track: SavedTrack {
                            id: 12,
                            title: "晴空之下".into(),
                            artist: "Cloudy Demo Artist".into(),
                            album: "Glass Horizons".into(),
                            ..Default::default()
                        },
                        status: DownloadStatus::Done {
                            path: PathBuf::from("demo.flac"),
                            quality: "无损".into(),
                        },
                    },
                    DownloadItem {
                        job_id: 3,
                        track: SavedTrack {
                            id: 13,
                            title: "雨夜电台".into(),
                            artist: "FM 98.6".into(),
                            album: "Late Night".into(),
                            ..Default::default()
                        },
                        status: DownloadStatus::Pending,
                    },
                    DownloadItem {
                        job_id: 4,
                        track: SavedTrack {
                            id: 14,
                            title: "远方回声".into(),
                            artist: "Echo Lab".into(),
                            album: "Singles".into(),
                            ..Default::default()
                        },
                        status: DownloadStatus::Failed {
                            error: "网络连接超时".into(),
                        },
                    },
                ];
            }
        }
        "comments" => {
            m.now_playing = true;
            m.np_progress = 1.0;
            m.modal = Modal::Comments;
            m.comments = Some(CommentsPage {
                total: 1284,
                more: true,
                hot: vec![
                    Comment {
                        id: 901,
                        user: CommentUser {
                            nickname: "深夜听歌人".into(),
                            ..Default::default()
                        },
                        content: "副歌那段弦乐一出来鸡皮疙瘩都起来了，配合纯 Rust 逐字歌词和景深模糊太沉浸了。".into(),
                        time_str: "2026-12-18".into(),
                        liked_count: 542,
                        liked: true,
                        ip_location: CommentIp {
                            location: "上海".into(),
                        },
                        ..Default::default()
                    },
                    Comment {
                        id: 902,
                        user: CommentUser {
                            nickname: "无损声学控".into(),
                            ..Default::default()
                        },
                        content: "开了响度均衡和音乐厅混响之后，空间感直接拉满。".into(),
                        time_str: "2026-12-19".into(),
                        liked_count: 198,
                        liked: false,
                        ip_location: CommentIp {
                            location: "北京".into(),
                        },
                        ..Default::default()
                    },
                ],
                latest: vec![Comment {
                    id: 903,
                    user: CommentUser {
                        nickname: "Linux 桌面用户".into(),
                        ..Default::default()
                    },
                    content: "终于可以在 Wayland 下丝滑跑纯 Rust 版 Cloudy 了！".into(),
                    time_str: "刚刚".into(),
                    liked_count: 23,
                    liked: false,
                    ip_location: CommentIp {
                        location: "广东".into(),
                    },
                    ..Default::default()
                }],
            });
        }
        "local" => {
            m.now_playing = false;
            m.np_progress = 0.0;
            m.page = Page::Local;
        }
        "settings" => {
            m.now_playing = false;
            m.np_progress = 0.0;
            m.page = Page::Local;
            m.modal = Modal::Settings(SettingsTab::Appearance);
        }
        "settings-playback" => {
            m.now_playing = false;
            m.np_progress = 0.0;
            m.page = Page::Local;
            m.modal = Modal::Settings(SettingsTab::Playback);
        }
        "settings-lyrics" => {
            m.modal = Modal::Settings(SettingsTab::Playback);
            m.modal_scroll_y = f32::MAX;
        }
        "settings-about" => {
            m.now_playing = false;
            m.np_progress = 0.0;
            m.page = Page::Local;
            m.modal = Modal::Settings(SettingsTab::About);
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
        "recognize" => {
            m.now_playing = false;
            m.np_progress = 0.0;
            m.page = Page::Search;
            m.modal = Modal::Recognize;
            m.recognize_active = true;
            m.recognize_level = 0.62;
            m.recognize_status = "识别到 2 首候选歌曲".into();
            m.recognize_results = demo_tracks()
                .into_iter()
                .take(2)
                .enumerate()
                .map(|(i, track)| cloudy_netease::RecognizedSong {
                    track,
                    start: Some(Duration::from_secs(42 + i as u64 * 12)),
                })
                .collect();
        }
        _ => {}
    }
}

fn demo_tracks() -> Vec<Track> {
    vec![
        Track {
            id: 101,
            name: "星河漫步".into(),
            artists: vec![Artist {
                id: 1001,
                name: "Cloudy Demo Artist".into(),
            }],
            album: Album {
                id: 201,
                name: "Midnight Resonance".into(),
                ..Default::default()
            },
            duration_ms: 242_000,
            ..Default::default()
        },
        Track {
            id: 102,
            name: "玻璃海潮".into(),
            artists: vec![Artist {
                id: 1001,
                name: "Cloudy Demo Artist".into(),
            }],
            album: Album {
                id: 202,
                name: "Glass Horizons".into(),
                ..Default::default()
            },
            duration_ms: 215_000,
            ..Default::default()
        },
        Track {
            id: 103,
            name: "午夜回声".into(),
            artists: vec![Artist {
                id: 1001,
                name: "Cloudy Demo Artist".into(),
            }],
            album: Album {
                id: 203,
                name: "Acoustic Echoes".into(),
                ..Default::default()
            },
            duration_ms: 198_000,
            ..Default::default()
        },
    ]
}
