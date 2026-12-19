//! Main-thread application state, unified local/online playback queue,
//! Apple Music staggered lyric physics, persistent download manager,
//! Discord Rich Presence, and background worker dispatch.
use crate::{
    art::{self, CoverPalette, SIDE, THUMB_SIDE},
    canvas::{Rect, contains},
    discord::{DiscordRpc, Presence, now_epoch_ms},
    theme::Palette,
};
use cloudy_core::lyrics::Timeline;
use cloudy_netease::{
    AlbumProfile, ArtistProfile, CloudDrive, CommentsPage, NeteaseClient, Playlist, Podcast,
    Profile, Program, QrStatus, SearchResult, SearchType, Track,
    cache::{download_track_with_assets, fetch_cached_cover, resolve_and_cache_audio},
};
use cloudy_playback::{AnalysisSnapshot, Metadata, Player, Result, State, queue::Mode};
use cloudy_storage::{
    AppDirs,
    download::{DownloadQueue, DownloadStatus},
    local::LocalLibrary,
    session::{PlayHistory, SavedTrack, SessionState},
    settings::{AppSettings, Appearance, AudioQuality, BackdropStyle, MotionLevel},
};
use std::{
    collections::{HashMap, HashSet, hash_map::DefaultHasher},
    hash::{Hash, Hasher},
    io::Read,
    path::{Path, PathBuf},
    sync::mpsc::{self, Receiver, Sender},
    thread,
    time::{Duration, Instant},
};

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Page {
    Discovery,
    Daily,
    PersonalFm,
    Search,
    Podcast,
    PodcastDetail(i64),
    Cloud,
    Downloads,
    Local,
    Recent,
    Playlist(i64),
    Album(i64),
    Artist(i64),
}

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum NpTab {
    Lyrics,
    Flow,
    Analysis,
    Queue,
}

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum SettingsTab {
    Appearance,
    Playback,
    LocalCache,
    About,
}

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Modal {
    None,
    Settings(SettingsTab),
    Effects,
    Login,
    QueueDrawer,
    Comments,
}

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum SearchTab {
    Songs,
    Artists,
    Playlists,
    Albums,
    Podcasts,
}

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum SliderKind {
    Progress,
    Volume,
    EqBand(usize),
    FxBass,
    FxTreble,
    FxVocal,
    FxWidth,
    FxLoudness,
}

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Action {
    // Navigation
    Nav(Page),
    Back,
    SetDeck(usize),
    OpenNowPlaying,
    CloseNowPlaying,
    SetNpTab(NpTab),
    ToggleFullscreen,
    ToggleMiniMode,
    // Modals
    OpenModal(Modal),
    OpenComments,
    CloseModal,
    // Playback
    Previous,
    Play,
    Next,
    Mode,
    Mute,
    Slider(SliderKind),
    // Social & Download
    ToggleLikeCurrent,
    DownloadCurrent,
    LikeComment(i64, bool),
    // Lyrics
    Lyric(usize),
    ToggleTrans,
    ToggleRoman,
    ToggleLyricBlur,
    ToggleDesktopLyrics,
    ToggleDesktopLyricsLock,
    // Queue & Local & Recent
    PlayQueueIndex(usize),
    RemoveQueueIndex(usize),
    ClearQueue,
    PlayLocalIndex(usize),
    PlayAllLocal,
    AddLocalFolder,
    RescanLocal,
    PlayRecentIndex(usize),
    PlayAllRecent,
    ClearRecent,
    // Daily, Playlist, Album, Artist
    PlayDailyIndex(usize),
    PlayAllDaily,
    OpenPlaylist(i64),
    OpenAlbum(i64),
    OpenArtist(i64),
    PlayDetailIndex(usize),
    PlayAllDetail,
    // Search
    FocusSearch,
    SubmitSearch,
    SetSearchTab(SearchTab),
    PlaySearchSong(usize),
    // Personal FM
    SetFmMode(u8),
    FmPlay,
    FmNext,
    FmTrash,
    // Cloud Drive
    RefreshCloud,
    PlayCloudIndex(usize),
    PlayAllCloud,
    DeleteCloudTrack(i64),
    // Podcasts
    OpenPodcast(i64),
    PlayPodcastEpisode(usize),
    PlayAllPodcast,
    // Downloads
    RetryFailedDownloads,
    ClearDoneDownloads,
    RemoveDownload(usize),
    PlayDownload(usize),
    ChooseDownloadDir,
    // Settings
    SetAppearance(Appearance),
    SetMotion(MotionLevel),
    SetBackdrop(BackdropStyle),
    TogglePowerSaver,
    SetAccent(u32),
    ToggleAccentCover,
    SetQuality(AudioQuality),
    ToggleNormalizeLoudness,
    CycleSpeed,
    CycleFade,
    CycleAudioDevice,
    ToggleDiscordRpc,
    ToggleLyricGlow,
    ToggleCloseToTray,
    RemoveLocalFolder(usize),
    ClearCache,
    OpenFiles,
    // Effects
    ToggleEffects,
    ApplyPreset(usize),
    SetRoom(usize),
    SetSpatial(u8),
    // Login
    RefreshQr,
    Logout,
    // Modal hit guards
    ModalBackdrop,
    ModalBody,
}

#[derive(Clone, Copy, Debug)]
pub struct HitZone {
    pub rect: Rect,
    pub action: Action,
}

#[derive(Default)]
pub struct HitMap {
    pub zones: Vec<HitZone>,
}

impl HitMap {
    pub fn clear(&mut self) {
        self.zones.clear();
    }
    pub fn push(&mut self, rect: Rect, action: Action) {
        self.zones.push(HitZone { rect, action });
    }
    pub fn hit(&self, x: f32, y: f32) -> Option<(Action, Rect)> {
        self.zones
            .iter()
            .rev()
            .find(|z| contains(z.rect, x, y))
            .map(|z| (z.action, z.rect))
    }
}

pub enum WorkerMsg {
    LocalTrackMeta {
        gen_id: u64,
        timeline: Timeline,
        meta: Metadata,
        cover_pixels: Vec<u8>,
        palette: CoverPalette,
        quality: String,
    },
    OnlineTrackReady {
        gen_id: u64,
        audio_path: PathBuf,
        quality_label: String,
        gain_db: f64,
        peak: f64,
        timeline: Timeline,
        cover_pixels: Vec<u8>,
        palette: CoverPalette,
    },
    OnlineTrackFailed {
        gen_id: u64,
        error: String,
    },
    DiscoveryLoaded {
        playlists: Vec<Playlist>,
        charts: Vec<Playlist>,
        error: Option<String>,
    },
    DailyLoaded {
        songs: Vec<Track>,
        error: Option<String>,
    },
    SearchLoaded {
        gen_id: u64,
        result: SearchResult,
        error: Option<String>,
    },
    PlaylistLoaded {
        gen_id: u64,
        playlist: Option<Playlist>,
        error: Option<String>,
    },
    AlbumLoaded {
        gen_id: u64,
        album: Option<AlbumProfile>,
        error: Option<String>,
    },
    ArtistLoaded {
        gen_id: u64,
        artist: Option<ArtistProfile>,
        error: Option<String>,
    },
    FmLoaded {
        tracks: Vec<Track>,
        auto_play: bool,
        error: Option<String>,
    },
    CloudLoaded {
        drive: Option<CloudDrive>,
        error: Option<String>,
    },
    CloudDeleted {
        track_id: i64,
        ok: bool,
    },
    PodcastsLoaded {
        rec: Vec<Podcast>,
        hot: Vec<Podcast>,
        error: Option<String>,
    },
    PodcastDetailLoaded {
        gen_id: u64,
        podcast: Option<Podcast>,
        programs: Vec<Program>,
        error: Option<String>,
    },
    CommentsLoaded {
        thread_id: String,
        page: Option<CommentsPage>,
        error: Option<String>,
    },
    DownloadProgress {
        job_id: u64,
        done: u64,
        total: u64,
    },
    DownloadFinished {
        job_id: u64,
        result: std::result::Result<(PathBuf, String), String>,
    },
    AccountLoaded {
        profile: Option<Profile>,
        made: Vec<Playlist>,
        saved: Vec<Playlist>,
        liked: Vec<i64>,
    },
    QrReady {
        key: String,
        side: usize,
        bits: Vec<bool>,
    },
    QrPolled {
        key: String,
        status: QrStatus,
    },
    ThumbLoaded {
        key: u64,
        pixels: Vec<u8>,
    },
    LocalScanned(LocalLibrary),
}

pub fn url_key(s: &str) -> u64 {
    let mut h = DefaultHasher::new();
    s.hash(&mut h);
    h.finish().max(1)
}

fn read_text_file(path: &Path, ext: &str) -> String {
    let mut text = String::new();
    if let Ok(f) = std::fs::File::open(path.with_extension(ext)) {
        let _ = f.take(4 << 20).read_to_string(&mut text);
    }
    text
}

fn read_sidecar_lyrics(path: &Path) -> Timeline {
    let lrc = read_text_file(path, "lrc");
    let yrc = read_text_file(path, "yrc");
    let tr = read_text_file(path, "tlyric.lrc");
    let roman = read_text_file(path, "roman.lrc");
    if !yrc.is_empty() || !tr.is_empty() || !roman.is_empty() {
        let timed = if yrc.is_empty() && lrc.contains(",0)") {
            &lrc
        } else {
            &yrc
        };
        let lines = Timeline::build(&lrc, &tr, timed, &roman);
        if !lines.0.is_empty() {
            return lines;
        }
    }
    Timeline::from_text(&lrc)
}

pub struct Model {
    pub dirs: AppDirs,
    pub settings: AppSettings,
    pub history: PlayHistory,
    pub local_lib: LocalLibrary,
    pub downloads: DownloadQueue,
    pub netease: NeteaseClient,
    pub player: Player,
    pub offline: bool,

    // Unified playback queue
    pub queue_tracks: Vec<SavedTrack>,
    pub queue_index: usize,
    pub queue_mode: Mode,
    pub loading_online: bool,
    load_gen: u64,

    // Active track visuals & lyrics
    pub lyrics: Timeline,
    pub lyrics_loaded: bool,
    pub cover_pixels: Vec<u8>,
    pub cover_palette: CoverPalette,
    pub cover_key: u64,
    pub quality_badge: String,
    pub analysis: AnalysisSnapshot,
    current_gain: (f64, f64),

    // Apple Music staggered lyric physics
    pub focus: f32,
    pub target: f32,
    pub velocity: f32,
    pub row_focus: Vec<f32>,
    pub row_vel: Vec<f32>,
    pub follow: bool,
    pub settled: bool,
    pub backdrop_phase: f32,

    // Navigation & multi-page UI
    pub page: Page,
    pub prev_page: Page,
    pub deck_index: usize,
    pub now_playing: bool,
    pub np_progress: f32,
    pub np_tab: NpTab,
    pub fullscreen: bool,
    pub mini_mode: bool,
    pub modal: Modal,
    pub scroll_y: f32,
    pub modal_scroll_y: f32,

    // Online data
    pub profile: Option<Profile>,
    pub user_made: Vec<Playlist>,
    pub user_saved: Vec<Playlist>,
    pub liked_ids: HashSet<i64>,
    pub discovery_playlists: Vec<Playlist>,
    pub discovery_charts: Vec<Playlist>,
    pub discovery_loading: bool,
    pub discovery_error: Option<String>,
    pub daily_songs: Vec<Track>,
    pub daily_loading: bool,
    pub search_query: String,
    pub search_focused: bool,
    pub search_tab: SearchTab,
    pub search_result: SearchResult,
    pub search_loading: bool,
    search_gen: u64,
    pub active_playlist: Option<Playlist>,
    pub active_album: Option<AlbumProfile>,
    pub active_artist: Option<ArtistProfile>,
    pub active_podcast: Option<(Podcast, Vec<Program>)>,
    pub detail_loading: bool,
    detail_gen: u64,

    // FM, Cloud, Podcasts, Comments
    pub fm_tracks: Vec<Track>,
    pub fm_mode: &'static str,
    pub fm_loading: bool,
    pub cloud_drive: Option<CloudDrive>,
    pub cloud_loading: bool,
    pub podcasts_rec: Vec<Podcast>,
    pub podcasts_hot: Vec<Podcast>,
    pub podcasts_loading: bool,
    pub comments: Option<CommentsPage>,
    pub comments_loading: bool,
    pub comments_thread: String,

    // Audio devices & Discord RPC
    pub audio_devices: Vec<String>,
    discord: DiscordRpc,

    // QR Login
    pub qr_key: Option<String>,
    pub qr_matrix: Option<(usize, Vec<bool>)>,
    pub qr_status: String,
    qr_last_poll: Instant,

    // Async thumbnail cache
    pub thumbs: HashMap<u64, Vec<u8>>,
    thumb_pending: HashSet<u64>,

    // Interaction state
    pub volume: f32,
    remembered_volume: f32,
    pub drag_progress: Option<f32>,
    pub hover: Option<Action>,
    pub pressed: Option<(Action, Rect)>,
    pub hits: HitMap,
    pub toast: Option<(String, Instant)>,
    pub request_add_folder: bool,
    pub request_open_files: bool,
    pub request_choose_download_dir: bool,
    pub request_toggle_fullscreen: bool,
    pub request_toggle_mini: bool,
    pub request_quit: bool,

    // Background worker channel
    tx: Sender<WorkerMsg>,
    rx: Receiver<WorkerMsg>,
    seek_after_load: Option<Duration>,
    last_track_state: State,
}

impl Model {
    pub fn new(
        dirs: AppDirs,
        mut player: Player,
        initial_files: Vec<PathBuf>,
        motion_override: Option<MotionLevel>,
        offline: bool,
        at: Duration,
    ) -> Self {
        let mut settings = AppSettings::load(&dirs);
        if let Some(m) = motion_override {
            settings.motion = m;
        }
        let history = PlayHistory::load(&dirs);
        let local_lib = LocalLibrary::load(&dirs);
        let downloads = DownloadQueue::load(&dirs);
        let netease = NeteaseClient::new(dirs.clone());
        let session = SessionState::load(&dirs);

        let volume = if offline || settings.muted {
            0.0
        } else {
            settings.volume.clamp(0.0, 1.0)
        };
        player.set_volume(volume);
        let dsp = settings.effects.to_dsp();
        player.set_effects(settings.effects.enabled.then_some(dsp));
        player.set_speed(settings.playback_speed);
        player.set_fade_ms(settings.fade_ms);

        let audio_devices = if offline {
            Vec::new()
        } else {
            Player::list_devices()
        };

        let (tx, rx) = mpsc::channel();
        let mut m = Self {
            dirs,
            settings,
            history,
            local_lib,
            downloads,
            netease,
            player,
            offline,
            queue_tracks: Vec::new(),
            queue_index: 0,
            queue_mode: Mode::Order,
            loading_online: false,
            load_gen: 0,
            lyrics: Timeline::default(),
            lyrics_loaded: false,
            cover_pixels: Vec::new(),
            cover_palette: CoverPalette::default(),
            cover_key: 0,
            quality_badge: String::new(),
            analysis: AnalysisSnapshot::default(),
            current_gain: (0.0, 0.0),
            focus: 0.0,
            target: 0.0,
            velocity: 0.0,
            row_focus: Vec::new(),
            row_vel: Vec::new(),
            follow: true,
            settled: false,
            backdrop_phase: 0.0,
            page: Page::Discovery,
            prev_page: Page::Discovery,
            deck_index: 0,
            now_playing: false,
            np_progress: 0.0,
            np_tab: NpTab::Lyrics,
            fullscreen: false,
            mini_mode: false,
            modal: Modal::None,
            scroll_y: 0.0,
            modal_scroll_y: 0.0,
            profile: None,
            user_made: Vec::new(),
            user_saved: Vec::new(),
            liked_ids: HashSet::new(),
            discovery_playlists: Vec::new(),
            discovery_charts: Vec::new(),
            discovery_loading: false,
            discovery_error: None,
            daily_songs: Vec::new(),
            daily_loading: false,
            search_query: String::new(),
            search_focused: false,
            search_tab: SearchTab::Songs,
            search_result: SearchResult::default(),
            search_loading: false,
            search_gen: 0,
            active_playlist: None,
            active_album: None,
            active_artist: None,
            active_podcast: None,
            detail_loading: false,
            detail_gen: 0,
            fm_tracks: Vec::new(),
            fm_mode: "DEFAULT",
            fm_loading: false,
            cloud_drive: None,
            cloud_loading: false,
            podcasts_rec: Vec::new(),
            podcasts_hot: Vec::new(),
            podcasts_loading: false,
            comments: None,
            comments_loading: false,
            comments_thread: String::new(),
            audio_devices,
            discord: DiscordRpc::new(),
            qr_key: None,
            qr_matrix: None,
            qr_status: "请使用网易云音乐 App 扫码登录".into(),
            qr_last_poll: Instant::now(),
            thumbs: HashMap::new(),
            thumb_pending: HashSet::new(),
            volume,
            remembered_volume: 0.5,
            drag_progress: None,
            hover: None,
            pressed: None,
            hits: HitMap::default(),
            toast: None,
            request_add_folder: false,
            request_open_files: false,
            request_choose_download_dir: false,
            request_toggle_fullscreen: false,
            request_toggle_mini: false,
            request_quit: false,
            tx,
            rx,
            seek_after_load: (!at.is_zero()).then_some(at),
            last_track_state: State::Idle,
        };

        if !initial_files.is_empty() {
            let saved: Vec<SavedTrack> = initial_files
                .into_iter()
                .map(|p| {
                    let title = p
                        .file_stem()
                        .unwrap_or_default()
                        .to_string_lossy()
                        .into_owned();
                    SavedTrack {
                        id: 0,
                        local_path: Some(p),
                        title,
                        ..Default::default()
                    }
                })
                .collect();
            m.now_playing = true;
            m.np_progress = 1.0;
            m.start_queue(saved, 0);
        } else if !offline && !session.tracks.is_empty() {
            m.queue_tracks = session.tracks;
            m.queue_index = session.index.min(m.queue_tracks.len().saturating_sub(1));
            m.queue_mode = match session.mode.as_str() {
                "loop" => Mode::Loop,
                "one" => Mode::One,
                "shuffle" => Mode::Shuffle,
                _ => Mode::Order,
            };
        }

        if !offline {
            m.fetch_discovery();
            if m.netease.has_session() {
                m.fetch_account();
            }
            if !m.settings.local_folders.is_empty() {
                m.rescan_local();
            }
            m.pump_downloads();
        }
        m
    }

    pub fn palette(&self) -> Palette {
        let accent = if self.settings.accent_cover && self.cover_key != 0 {
            self.cover_palette.accent
        } else {
            self.settings.accent_rgb
        };
        Palette::resolve(self.settings.appearance, accent)
    }

    pub fn motion_enabled(&self) -> bool {
        self.settings.motion != MotionLevel::Off && !self.settings.power_saver
    }

    pub fn download_dir(&self) -> PathBuf {
        self.settings
            .download_dir
            .clone()
            .unwrap_or_else(|| self.dirs.default_download_dir())
    }

    pub fn current_track(&self) -> Option<&SavedTrack> {
        self.queue_tracks.get(self.queue_index)
    }

    pub fn is_current_liked(&self) -> bool {
        self.current_track()
            .is_some_and(|t| t.id > 0 && self.liked_ids.contains(&t.id))
    }

    pub fn say(&mut self, msg: impl Into<String>) {
        self.toast = Some((msg.into(), Instant::now()));
    }

    pub fn time(&self) -> Duration {
        if let (Some(t), Some(d)) = (self.drag_progress, self.duration()) {
            d.mul_f32(t)
        } else {
            self.player.position()
        }
    }

    pub fn duration(&self) -> Option<Duration> {
        self.player.duration().or_else(|| {
            self.current_track()
                .filter(|t| t.duration_ms > 0)
                .map(|t| Duration::from_millis(t.duration_ms))
        })
    }

    pub fn ns(&self) -> i64 {
        self.time().as_nanos().min(i64::MAX as u128) as i64
    }

    pub fn active_lyric(&self) -> Option<usize> {
        self.lyrics.index(self.ns())
    }

    pub fn ready(&self) -> bool {
        !self.loading_online && self.lyrics_loaded && self.player.state() != State::Loading
    }

    pub fn start_queue(&mut self, tracks: Vec<SavedTrack>, index: usize) {
        if tracks.is_empty() {
            return;
        }
        self.queue_tracks = tracks;
        self.queue_index = index.min(self.queue_tracks.len() - 1);
        self.load_current_track();
    }

    pub fn add_local_files(&mut self, paths: Vec<PathBuf>) {
        let audio: Vec<SavedTrack> = paths
            .into_iter()
            .filter(|p| cloudy_storage::local::is_audio_file(p))
            .map(|p| {
                let title = p
                    .file_stem()
                    .unwrap_or_default()
                    .to_string_lossy()
                    .into_owned();
                SavedTrack {
                    id: 0,
                    local_path: Some(p),
                    title,
                    ..Default::default()
                }
            })
            .collect();
        if audio.is_empty() {
            self.say("未发现支持的音频文件");
            return;
        }
        let count = audio.len();
        self.start_queue(audio, 0);
        self.say(format!("已载入 {count} 首本地音频"));
    }

    pub fn add_local_folder(&mut self, folder: PathBuf) {
        if !self.settings.local_folders.contains(&folder) {
            self.settings.local_folders.push(folder);
            let _ = self.settings.save(&self.dirs);
        }
        self.rescan_local();
    }

    pub fn set_download_dir(&mut self, folder: PathBuf) {
        self.settings.download_dir = Some(folder);
        let _ = self.settings.save(&self.dirs);
        self.say("下载目录已更新");
    }

    pub fn rescan_local(&mut self) {
        let folders = self.settings.local_folders.clone();
        let dirs = self.dirs.clone();
        let mut existing = self.local_lib.clone();
        let tx = self.tx.clone();
        thread::spawn(move || {
            existing.scan(&folders);
            let _ = existing.save(&dirs);
            let _ = tx.send(WorkerMsg::LocalScanned(existing));
        });
    }

    fn switch_audio_device(&mut self, device: Option<&str>) {
        if self.offline {
            return;
        }
        let was_paused = self.player.is_paused();
        let pos = self.player.position();
        let cur_path = self.player.queue().current().cloned();
        if let Ok(mut next_player) = Player::open_device(device) {
            next_player.set_volume(self.volume);
            let dsp = self.settings.effects.to_dsp();
            next_player.set_effects(self.settings.effects.enabled.then_some(dsp));
            next_player.set_speed(self.settings.playback_speed);
            next_player.set_fade_ms(self.settings.fade_ms);
            next_player.set_replay_gain(
                self.current_gain.0,
                self.current_gain.1,
                self.settings.normalize_loudness,
            );
            if let Some(p) = cur_path {
                next_player.play(vec![p], 0);
                if !pos.is_zero() {
                    next_player.seek(pos);
                }
                if was_paused {
                    next_player.pause(true);
                }
            }
            self.player = next_player;
        }
    }

    fn load_current_track(&mut self) {
        let Some(track) = self.queue_tracks.get(self.queue_index).cloned() else {
            return;
        };
        self.load_gen += 1;
        let gen_id = self.load_gen;
        self.lyrics = Timeline::default();
        self.lyrics_loaded = false;
        self.cover_pixels.clear();
        self.cover_palette = CoverPalette::default();
        self.cover_key = 0;
        self.quality_badge = track.quality_label.clone();
        self.current_gain = (0.0, 0.0);
        self.follow = true;
        self.settled = false;
        self.drag_progress = None;
        self.focus = 0.0;
        self.target = 0.0;
        self.velocity = 0.0;
        self.row_focus.clear();
        self.row_vel.clear();

        if !self.offline {
            self.history.record(track.clone());
            let _ = self.history.save(&self.dirs);
            self.save_session();
        }

        if let Some(path) = track.local_path.clone() {
            self.loading_online = false;
            self.player.set_replay_gain(0.0, 0.0, false);
            self.player.play(vec![path.clone()], 0);
            if self.offline {
                self.player.pause(true);
            }
            if let Some(pos) = self.seek_after_load.take() {
                self.player.seek(pos);
            }
            let tx = self.tx.clone();
            thread::spawn(move || {
                let meta = Metadata::read(&path).unwrap_or_default();
                let quality = meta.quality_label(&path).to_owned();
                let cover_pixels = art::decode(&meta.cover).unwrap_or_default();
                let palette = art::extract_palette(&cover_pixels);
                let mut timeline = read_sidecar_lyrics(&path);
                if timeline.0.is_empty() {
                    timeline = Timeline::from_text(&meta.lyrics);
                }
                let _ = tx.send(WorkerMsg::LocalTrackMeta {
                    gen_id,
                    timeline,
                    meta,
                    cover_pixels,
                    palette,
                    quality,
                });
            });
        } else if track.id > 0 {
            self.loading_online = true;
            self.player.stop();
            let client = self.netease.clone();
            let level = self.settings.quality.api_level().to_owned();
            let cover_url = track.cover_url.clone();
            let tx = self.tx.clone();
            thread::spawn(
                move || match resolve_and_cache_audio(&client, track.id, &level) {
                    Ok((audio_path, info)) => {
                        let quality_label = info.quality_label().to_owned();
                        let timeline = match client.lyrics(track.id) {
                            Ok(ly) => {
                                let built =
                                    Timeline::build(&ly.lrc, &ly.translation, &ly.yrc, &ly.roman);
                                if built.0.is_empty() {
                                    Timeline::from_text(&ly.lrc)
                                } else {
                                    built
                                }
                            }
                            Err(_) => Timeline::default(),
                        };
                        let cover_pixels = fetch_cached_cover(&client, &cover_url, SIDE)
                            .ok()
                            .and_then(|b| art::decode(&b).ok())
                            .unwrap_or_default();
                        let palette = art::extract_palette(&cover_pixels);
                        let _ = tx.send(WorkerMsg::OnlineTrackReady {
                            gen_id,
                            audio_path,
                            quality_label,
                            gain_db: info.gain,
                            peak: info.peak,
                            timeline,
                            cover_pixels,
                            palette,
                        });
                    }
                    Err(e) => {
                        let _ = tx.send(WorkerMsg::OnlineTrackFailed {
                            gen_id,
                            error: e.to_string(),
                        });
                    }
                },
            );
        }
    }

    pub fn step_track(&mut self, back: bool) {
        if self.queue_tracks.is_empty() {
            return;
        }
        let len = self.queue_tracks.len();
        self.queue_index = match self.queue_mode {
            Mode::Shuffle if len > 1 => {
                let mut next = fastrand::usize(..len);
                if next == self.queue_index {
                    next = (next + 1) % len;
                }
                next
            }
            _ if back => {
                if self.queue_index == 0 {
                    len - 1
                } else {
                    self.queue_index - 1
                }
            }
            _ => (self.queue_index + 1) % len,
        };
        self.load_current_track();
    }

    fn save_session(&self) {
        let mode = match self.queue_mode {
            Mode::Order => "order",
            Mode::Loop => "loop",
            Mode::One => "one",
            Mode::Shuffle => "shuffle",
        };
        let state = SessionState {
            tracks: self.queue_tracks.clone(),
            index: self.queue_index,
            mode: mode.into(),
            position_ms: self.player.position().as_millis() as u64,
            volume: self.volume,
        };
        let _ = state.save(&self.dirs);
    }

    pub fn pump_downloads(&mut self) {
        if self.offline || self.downloads.has_running() {
            return;
        }
        let Some(job) = self.downloads.next_pending().cloned() else {
            return;
        };
        let job_id = job.job_id;
        self.downloads
            .set_status(job_id, DownloadStatus::Running { done: 0, total: 0 });
        let _ = self.downloads.save(&self.dirs);

        let client = self.netease.clone();
        let level = self.settings.quality.api_level().to_owned();
        let dest = self.download_dir();
        let tx = self.tx.clone();
        thread::spawn(move || {
            let mut last_emit = Instant::now();
            let res =
                download_track_with_assets(&client, &job.track, &level, &dest, |done, total| {
                    if last_emit.elapsed() >= Duration::from_millis(120) {
                        last_emit = Instant::now();
                        let _ = tx.send(WorkerMsg::DownloadProgress {
                            job_id,
                            done,
                            total,
                        });
                    }
                });
            let mapped = res
                .map(|(p, info)| (p, info.quality_label().to_owned()))
                .map_err(|e| e.to_string());
            let _ = tx.send(WorkerMsg::DownloadFinished {
                job_id,
                result: mapped,
            });
        });
    }

    pub fn request_thumb(&mut self, url: &str) -> Option<(u64, &[u8])> {
        if url.is_empty() {
            return None;
        }
        let key = url_key(url);
        if self.thumbs.contains_key(&key) {
            return self.thumbs.get(&key).map(|v| (key, v.as_slice()));
        }
        if !self.offline && self.thumb_pending.insert(key) {
            let client = self.netease.clone();
            let raw = url.to_owned();
            let tx = self.tx.clone();
            thread::spawn(move || {
                if let Ok(bytes) = fetch_cached_cover(&client, &raw, THUMB_SIDE)
                    && let Ok(pixels) = art::decode_sized(&bytes, THUMB_SIDE)
                {
                    let _ = tx.send(WorkerMsg::ThumbLoaded { key, pixels });
                }
            });
        }
        None
    }

    pub fn fetch_discovery(&mut self) {
        if self.discovery_loading {
            return;
        }
        self.discovery_loading = true;
        self.discovery_error = None;
        let client = self.netease.clone();
        let tx = self.tx.clone();
        thread::spawn(move || {
            let playlists = client.featured_playlists(12);
            let charts = client.charts();
            match (playlists, charts) {
                (Ok(p), Ok(c)) => {
                    let _ = tx.send(WorkerMsg::DiscoveryLoaded {
                        playlists: p,
                        charts: c.into_iter().take(6).collect(),
                        error: None,
                    });
                }
                (Ok(p), Err(_)) => {
                    let _ = tx.send(WorkerMsg::DiscoveryLoaded {
                        playlists: p,
                        charts: vec![],
                        error: None,
                    });
                }
                (Err(e), _) => {
                    let _ = tx.send(WorkerMsg::DiscoveryLoaded {
                        playlists: vec![],
                        charts: vec![],
                        error: Some(e.to_string()),
                    });
                }
            }
        });
    }

    pub fn fetch_daily(&mut self) {
        if self.daily_loading {
            return;
        }
        self.daily_loading = true;
        let client = self.netease.clone();
        let tx = self.tx.clone();
        thread::spawn(move || match client.daily_songs() {
            Ok(songs) => {
                let _ = tx.send(WorkerMsg::DailyLoaded { songs, error: None });
            }
            Err(e) => {
                let _ = tx.send(WorkerMsg::DailyLoaded {
                    songs: vec![],
                    error: Some(e.to_string()),
                });
            }
        });
    }

    pub fn fetch_fm(&mut self, auto_play: bool) {
        if self.fm_loading {
            return;
        }
        self.fm_loading = true;
        let client = self.netease.clone();
        let mode = self.fm_mode;
        let tx = self.tx.clone();
        thread::spawn(move || match client.personal_fm(mode) {
            Ok(tracks) => {
                let _ = tx.send(WorkerMsg::FmLoaded {
                    tracks,
                    auto_play,
                    error: None,
                });
            }
            Err(e) => {
                let _ = tx.send(WorkerMsg::FmLoaded {
                    tracks: vec![],
                    auto_play: false,
                    error: Some(e.to_string()),
                });
            }
        });
    }

    pub fn fetch_cloud(&mut self) {
        if self.cloud_loading {
            return;
        }
        self.cloud_loading = true;
        let client = self.netease.clone();
        let tx = self.tx.clone();
        thread::spawn(move || match client.cloud_songs() {
            Ok(drive) => {
                let _ = tx.send(WorkerMsg::CloudLoaded {
                    drive: Some(drive),
                    error: None,
                });
            }
            Err(e) => {
                let _ = tx.send(WorkerMsg::CloudLoaded {
                    drive: None,
                    error: Some(e.to_string()),
                });
            }
        });
    }

    pub fn fetch_podcasts(&mut self) {
        if self.podcasts_loading {
            return;
        }
        self.podcasts_loading = true;
        let client = self.netease.clone();
        let tx = self.tx.clone();
        thread::spawn(move || {
            let rec = client.recommended_podcasts().unwrap_or_default();
            match client.hot_podcasts(12, 0) {
                Ok(hot) => {
                    let _ = tx.send(WorkerMsg::PodcastsLoaded {
                        rec,
                        hot,
                        error: None,
                    });
                }
                Err(e) => {
                    let _ = tx.send(WorkerMsg::PodcastsLoaded {
                        rec,
                        hot: vec![],
                        error: Some(e.to_string()),
                    });
                }
            }
        });
    }

    pub fn open_podcast(&mut self, id: i64) {
        self.prev_page = self.page;
        self.page = Page::PodcastDetail(id);
        self.scroll_y = 0.0;
        self.active_podcast = None;
        self.detail_loading = true;
        self.detail_gen += 1;
        let gen_id = self.detail_gen;
        let client = self.netease.clone();
        let tx = self.tx.clone();
        thread::spawn(move || match client.podcast_detail(id) {
            Ok(pod) => {
                let programs = client.podcast_programs(id, 50, 0).unwrap_or_default();
                let _ = tx.send(WorkerMsg::PodcastDetailLoaded {
                    gen_id,
                    podcast: Some(pod),
                    programs,
                    error: None,
                });
            }
            Err(e) => {
                let _ = tx.send(WorkerMsg::PodcastDetailLoaded {
                    gen_id,
                    podcast: None,
                    programs: vec![],
                    error: Some(e.to_string()),
                });
            }
        });
    }

    pub fn open_comments(&mut self) {
        let Some(thread_id) = self.current_track().and_then(SavedTrack::thread_id) else {
            self.say("仅支持查看在线曲目的评论");
            return;
        };
        self.modal = Modal::Comments;
        if self.comments_thread == thread_id && self.comments.is_some() {
            return;
        }
        self.comments_thread.clone_from(&thread_id);
        self.comments = None;
        self.comments_loading = true;
        if self.offline {
            self.comments_loading = false;
            return;
        }
        let client = self.netease.clone();
        let tx = self.tx.clone();
        thread::spawn(move || match client.thread_comments(&thread_id, 0, 30) {
            Ok(page) => {
                let _ = tx.send(WorkerMsg::CommentsLoaded {
                    thread_id,
                    page: Some(page),
                    error: None,
                });
            }
            Err(e) => {
                let _ = tx.send(WorkerMsg::CommentsLoaded {
                    thread_id,
                    page: None,
                    error: Some(e.to_string()),
                });
            }
        });
    }

    pub fn fetch_account(&mut self) {
        let client = self.netease.clone();
        let tx = self.tx.clone();
        thread::spawn(move || {
            let profile = client.account().ok().flatten();
            let (made, saved, liked) = if let Some(ref p) = profile {
                let (m, s) = client.user_playlists(p.user_id).unwrap_or_default();
                let l = client.liked_ids(p.user_id).unwrap_or_default();
                (m, s, l)
            } else {
                (vec![], vec![], vec![])
            };
            let _ = tx.send(WorkerMsg::AccountLoaded {
                profile,
                made,
                saved,
                liked,
            });
        });
    }

    pub fn submit_search(&mut self) {
        let q = self.search_query.trim().to_owned();
        if q.is_empty() {
            return;
        }
        self.search_gen += 1;
        let gen_id = self.search_gen;
        self.search_loading = true;
        let kind = match self.search_tab {
            SearchTab::Songs => SearchType::Songs,
            SearchTab::Artists => SearchType::Artists,
            SearchTab::Playlists => SearchType::Playlists,
            SearchTab::Albums => SearchType::Albums,
            SearchTab::Podcasts => SearchType::Podcasts,
        };
        let client = self.netease.clone();
        let tx = self.tx.clone();
        thread::spawn(move || match client.search_page(&q, kind, 30, 0) {
            Ok(result) => {
                let _ = tx.send(WorkerMsg::SearchLoaded {
                    gen_id,
                    result,
                    error: None,
                });
            }
            Err(e) => {
                let _ = tx.send(WorkerMsg::SearchLoaded {
                    gen_id,
                    result: SearchResult::default(),
                    error: Some(e.to_string()),
                });
            }
        });
    }

    pub fn open_playlist(&mut self, id: i64) {
        self.prev_page = self.page;
        self.page = Page::Playlist(id);
        self.scroll_y = 0.0;
        self.active_playlist = None;
        self.detail_loading = true;
        self.detail_gen += 1;
        let gen_id = self.detail_gen;
        let client = self.netease.clone();
        let tx = self.tx.clone();
        thread::spawn(move || match client.playlist_detail(id) {
            Ok(pl) => {
                let _ = tx.send(WorkerMsg::PlaylistLoaded {
                    gen_id,
                    playlist: Some(pl),
                    error: None,
                });
            }
            Err(e) => {
                let _ = tx.send(WorkerMsg::PlaylistLoaded {
                    gen_id,
                    playlist: None,
                    error: Some(e.to_string()),
                });
            }
        });
    }

    pub fn open_album(&mut self, id: i64) {
        self.prev_page = self.page;
        self.page = Page::Album(id);
        self.scroll_y = 0.0;
        self.active_album = None;
        self.detail_loading = true;
        self.detail_gen += 1;
        let gen_id = self.detail_gen;
        let client = self.netease.clone();
        let tx = self.tx.clone();
        thread::spawn(move || match client.album_detail(id) {
            Ok(al) => {
                let _ = tx.send(WorkerMsg::AlbumLoaded {
                    gen_id,
                    album: Some(al),
                    error: None,
                });
            }
            Err(e) => {
                let _ = tx.send(WorkerMsg::AlbumLoaded {
                    gen_id,
                    album: None,
                    error: Some(e.to_string()),
                });
            }
        });
    }

    pub fn open_artist(&mut self, id: i64) {
        if id <= 0 {
            return;
        }
        self.prev_page = self.page;
        self.page = Page::Artist(id);
        self.now_playing = false;
        self.modal = Modal::None;
        self.scroll_y = 0.0;
        self.active_artist = None;
        self.detail_loading = true;
        self.detail_gen += 1;
        let gen_id = self.detail_gen;
        let client = self.netease.clone();
        let tx = self.tx.clone();
        thread::spawn(move || match client.artist_detail(id) {
            Ok(ar) => {
                let _ = tx.send(WorkerMsg::ArtistLoaded {
                    gen_id,
                    artist: Some(ar),
                    error: None,
                });
            }
            Err(e) => {
                let _ = tx.send(WorkerMsg::ArtistLoaded {
                    gen_id,
                    artist: None,
                    error: Some(e.to_string()),
                });
            }
        });
    }

    pub fn start_qr_login(&mut self) {
        self.qr_key = None;
        self.qr_matrix = None;
        self.qr_status = "正在获取登录二维码…".into();
        let client = self.netease.clone();
        let tx = self.tx.clone();
        thread::spawn(move || {
            if let Ok(key) = client.qr_key()
                && let Ok((side, bits)) = NeteaseClient::qr_matrix(&key)
            {
                let _ = tx.send(WorkerMsg::QrReady { key, side, bits });
            }
        });
    }

    fn poll_qr(&mut self) {
        if self.modal != Modal::Login || self.profile.is_some() {
            return;
        }
        let Some(key) = self.qr_key.clone() else {
            return;
        };
        if self.qr_last_poll.elapsed() < Duration::from_secs(2) {
            return;
        }
        self.qr_last_poll = Instant::now();
        let client = self.netease.clone();
        let tx = self.tx.clone();
        thread::spawn(move || {
            if let Ok(status) = client.qr_check(&key) {
                let _ = tx.send(WorkerMsg::QrPolled { key, status });
            }
        });
    }

    fn sync_discord(&mut self) {
        if self.offline {
            return;
        }
        let presence = if self.player.state() == State::Playing
            && let Some(tr) = self.current_track()
        {
            let now = now_epoch_ms();
            let elapsed = self.time().as_millis() as u64;
            let total = self.duration().map_or(0, |d| d.as_millis() as u64);
            let start = now.saturating_sub(elapsed);
            let end = (total > elapsed).then_some(start + total);
            Some(Presence {
                title: tr.title.clone(),
                artist: tr.artist.clone(),
                album: tr.album.clone(),
                cover_url: tr.cover_url.clone(),
                start_epoch_ms: Some(start),
                end_epoch_ms: end,
            })
        } else {
            None
        };
        self.discord.update(self.settings.discord_rpc, presence);
    }

    pub fn tick(&mut self, dt: f32) -> Result<bool> {
        let before = self.player.state();
        self.player.update();
        if let Some(e) = self.player.error() {
            self.say(format!("播放错误：{e}"));
        }
        let now_state = self.player.state();
        let mut changed = before != now_state || now_state == State::Playing;

        // Auto-advance queue & scrobble when track finishes
        if now_state == State::Ended && self.last_track_state != State::Ended && !self.offline {
            if let Some(tr) = self.current_track()
                && tr.id > 0
            {
                let client = self.netease.clone();
                let id = tr.id;
                let secs = self.duration().map_or(180, |d| d.as_secs());
                thread::spawn(move || {
                    let _ = client.scrobble(id, 0, secs);
                });
            }
            match self.queue_mode {
                Mode::One => self.load_current_track(),
                Mode::Order => {
                    if self.queue_index + 1 < self.queue_tracks.len() {
                        self.queue_index += 1;
                        self.load_current_track();
                    }
                }
                Mode::Loop | Mode::Shuffle => self.step_track(false),
            }
            changed = true;
        }
        self.last_track_state = now_state;

        // Enable real-time FFT only when Now Playing is visible & playing
        let need_fft =
            self.now_playing && now_state == State::Playing && !self.settings.power_saver;
        self.player.set_analyzing(need_fft);
        if need_fft {
            self.analysis = self.player.analysis();
        }

        // Drain worker messages
        while let Ok(msg) = self.rx.try_recv() {
            changed = true;
            match msg {
                WorkerMsg::LocalTrackMeta {
                    gen_id,
                    timeline,
                    meta,
                    cover_pixels,
                    palette,
                    quality,
                } if gen_id == self.load_gen => {
                    if let Some(tr) = self.queue_tracks.get_mut(self.queue_index) {
                        if !meta.title.is_empty() {
                            tr.title = meta.title;
                        }
                        if !meta.artist.is_empty() {
                            tr.artist = meta.artist;
                        }
                        if !meta.album.is_empty() {
                            tr.album = meta.album;
                        }
                        if meta.duration_ms > 0 {
                            tr.duration_ms = meta.duration_ms;
                        }
                        tr.quality_label = quality.clone();
                    }
                    self.quality_badge = quality;
                    self.lyrics = timeline;
                    self.lyrics_loaded = true;
                    self.cover_pixels = cover_pixels;
                    self.cover_palette = palette;
                    self.cover_key = if self.cover_pixels.is_empty() {
                        0
                    } else {
                        self.load_gen.saturating_mul(2654435761) | 1
                    };
                    self.reset_lyric_springs();
                }
                WorkerMsg::OnlineTrackReady {
                    gen_id,
                    audio_path,
                    quality_label,
                    gain_db,
                    peak,
                    timeline,
                    cover_pixels,
                    palette,
                } if gen_id == self.load_gen => {
                    self.loading_online = false;
                    self.quality_badge = quality_label.clone();
                    self.current_gain = (gain_db, peak);
                    if let Some(tr) = self.queue_tracks.get_mut(self.queue_index) {
                        tr.quality_label = quality_label;
                    }
                    self.lyrics = timeline;
                    self.lyrics_loaded = true;
                    self.cover_pixels = cover_pixels;
                    self.cover_palette = palette;
                    self.cover_key = if self.cover_pixels.is_empty() {
                        0
                    } else {
                        self.load_gen.saturating_mul(2654435761) | 1
                    };
                    self.reset_lyric_springs();
                    self.player
                        .set_replay_gain(gain_db, peak, self.settings.normalize_loudness);
                    self.player.play(vec![audio_path], 0);
                }
                WorkerMsg::OnlineTrackFailed { gen_id, error } if gen_id == self.load_gen => {
                    self.loading_online = false;
                    self.lyrics_loaded = true;
                    self.say(format!("无法播放：{error}"));
                }
                WorkerMsg::DiscoveryLoaded {
                    playlists,
                    charts,
                    error,
                } => {
                    self.discovery_loading = false;
                    self.discovery_playlists = playlists;
                    self.discovery_charts = charts;
                    self.discovery_error = error;
                }
                WorkerMsg::DailyLoaded { songs, error } => {
                    self.daily_loading = false;
                    self.daily_songs = songs;
                    if let Some(e) = error {
                        self.say(format!("获取每日推荐失败：{e}"));
                    }
                }
                WorkerMsg::SearchLoaded {
                    gen_id,
                    result,
                    error,
                } if gen_id == self.search_gen => {
                    self.search_loading = false;
                    self.search_result = result;
                    if let Some(e) = error {
                        self.say(format!("搜索失败：{e}"));
                    }
                }
                WorkerMsg::PlaylistLoaded {
                    gen_id,
                    playlist,
                    error,
                } if gen_id == self.detail_gen => {
                    self.detail_loading = false;
                    self.active_playlist = playlist;
                    if let Some(e) = error {
                        self.say(format!("加载歌单失败：{e}"));
                    }
                }
                WorkerMsg::AlbumLoaded {
                    gen_id,
                    album,
                    error,
                } if gen_id == self.detail_gen => {
                    self.detail_loading = false;
                    self.active_album = album;
                    if let Some(e) = error {
                        self.say(format!("加载专辑失败：{e}"));
                    }
                }
                WorkerMsg::ArtistLoaded {
                    gen_id,
                    artist,
                    error,
                } if gen_id == self.detail_gen => {
                    self.detail_loading = false;
                    self.active_artist = artist;
                    if let Some(e) = error {
                        self.say(format!("加载歌手失败：{e}"));
                    }
                }
                WorkerMsg::FmLoaded {
                    tracks,
                    auto_play,
                    error,
                } => {
                    self.fm_loading = false;
                    if let Some(e) = error {
                        self.say(format!("获取私人 FM 失败：{e}"));
                    } else if !tracks.is_empty() {
                        self.fm_tracks = tracks;
                        if auto_play {
                            let q = self.settings.quality.label();
                            let saved: Vec<_> =
                                self.fm_tracks.iter().map(|t| t.to_saved(q)).collect();
                            self.start_queue(saved, 0);
                        }
                    }
                }
                WorkerMsg::CloudLoaded { drive, error } => {
                    self.cloud_loading = false;
                    self.cloud_drive = drive;
                    if let Some(e) = error {
                        self.say(format!("加载云盘失败：{e}"));
                    }
                }
                WorkerMsg::CloudDeleted { track_id, ok } => {
                    if ok {
                        if let Some(d) = &mut self.cloud_drive {
                            d.songs.retain(|t| t.id != track_id);
                        }
                        self.say("已从云盘删除");
                    } else {
                        self.say("云盘删除失败");
                    }
                }
                WorkerMsg::PodcastsLoaded { rec, hot, error } => {
                    self.podcasts_loading = false;
                    self.podcasts_rec = rec;
                    self.podcasts_hot = hot;
                    if let Some(e) = error {
                        self.say(format!("加载播客失败：{e}"));
                    }
                }
                WorkerMsg::PodcastDetailLoaded {
                    gen_id,
                    podcast,
                    programs,
                    error,
                } if gen_id == self.detail_gen => {
                    self.detail_loading = false;
                    self.active_podcast = podcast.map(|p| (p, programs));
                    if let Some(e) = error {
                        self.say(format!("加载播客详情失败：{e}"));
                    }
                }
                WorkerMsg::CommentsLoaded {
                    thread_id,
                    page,
                    error,
                } if thread_id == self.comments_thread => {
                    self.comments_loading = false;
                    self.comments = page;
                    if let Some(e) = error {
                        self.say(format!("加载评论失败：{e}"));
                    }
                }
                WorkerMsg::DownloadProgress {
                    job_id,
                    done,
                    total,
                } => {
                    self.downloads
                        .set_status(job_id, DownloadStatus::Running { done, total });
                }
                WorkerMsg::DownloadFinished { job_id, result } => {
                    match result {
                        Ok((path, quality)) => {
                            self.downloads
                                .set_status(job_id, DownloadStatus::Done { path, quality });
                            self.say("下载完成");
                        }
                        Err(error) => {
                            self.downloads
                                .set_status(job_id, DownloadStatus::Failed { error });
                        }
                    }
                    let _ = self.downloads.save(&self.dirs);
                    self.pump_downloads();
                }
                WorkerMsg::AccountLoaded {
                    profile,
                    made,
                    saved,
                    liked,
                } => {
                    self.profile = profile;
                    self.user_made = made;
                    self.user_saved = saved;
                    self.liked_ids = liked.into_iter().collect();
                }
                WorkerMsg::QrReady { key, side, bits } => {
                    self.qr_key = Some(key);
                    self.qr_matrix = Some((side, bits));
                    self.qr_status = "请使用网易云音乐 App 扫码登录".into();
                    self.qr_last_poll = Instant::now();
                }
                WorkerMsg::QrPolled { key, status } if self.qr_key.as_deref() == Some(&key) => {
                    match status {
                        QrStatus::Waiting => {}
                        QrStatus::Scanned { nickname, .. } => {
                            self.qr_status = format!("已扫码（{nickname}），请在手机上确认");
                        }
                        QrStatus::Expired => {
                            self.qr_status = "二维码已过期，请点击刷新".into();
                            self.qr_key = None;
                        }
                        QrStatus::Confirmed => {
                            self.qr_status = "登录成功".into();
                            self.qr_key = None;
                            self.modal = Modal::None;
                            self.say("登录成功");
                            self.fetch_account();
                            self.fetch_daily();
                        }
                        QrStatus::Error(code, msg) => {
                            self.qr_status = format!("登录提示（{code}）：{msg}");
                        }
                    }
                }
                WorkerMsg::ThumbLoaded { key, pixels } => {
                    self.thumb_pending.remove(&key);
                    if self.thumbs.len() >= 128 {
                        self.thumbs.clear();
                    }
                    self.thumbs.insert(key, pixels);
                }
                WorkerMsg::LocalScanned(lib) => {
                    let count = lib.tracks.len();
                    self.local_lib = lib;
                    if self.page == Page::Local {
                        self.say(format!("本地音乐已刷新，共 {count} 首"));
                    }
                }
                _ => {}
            }
        }

        self.poll_qr();
        self.sync_discord();

        if let Some((_, at)) = self.toast
            && at.elapsed() > Duration::from_millis(3200)
        {
            self.toast = None;
            changed = true;
        }

        let np_target = if self.now_playing { 1.0 } else { 0.0 };
        if !self.motion_enabled() {
            if (self.np_progress - np_target).abs() > 0.001 {
                self.np_progress = np_target;
                changed = true;
            }
        } else if (self.np_progress - np_target).abs() > 0.002 {
            let speed = if np_target > self.np_progress {
                9.5
            } else {
                11.0
            };
            self.np_progress +=
                (np_target - self.np_progress) * (dt.clamp(0.0, 0.05) * speed).min(1.0);
            if (self.np_progress - np_target).abs() <= 0.004 {
                self.np_progress = np_target;
            }
            changed = true;
        }

        if self.np_progress > 0.01
            && self.motion_enabled()
            && self.settings.backdrop != BackdropStyle::Static
            && now_state == State::Playing
        {
            self.backdrop_phase = (self.backdrop_phase + dt.clamp(0.0, 0.05)) % 1000.0;
            changed = true;
        }

        // Apple Music staggered spring physics for lyrics
        if self.follow {
            self.target = self.active_lyric().unwrap_or(0) as f32;
        }
        let n_rows = self.lyrics.0.len();
        if self.row_focus.len() != n_rows {
            self.reset_lyric_springs();
        }
        let snap = !self.motion_enabled()
            || !self.settled
            || self.drag_progress.is_some()
            || (self.target - self.focus).abs() > 9.0;
        if snap {
            self.focus = self.target;
            self.velocity = 0.0;
            self.row_focus.fill(self.target);
            self.row_vel.fill(0.0);
            self.settled = self.lyrics_loaded;
        } else {
            let t = dt.clamp(0.0, 0.05);
            if (self.target - self.focus).abs() > 0.001 || self.velocity.abs() > 0.005 {
                let delta = self.focus - self.target;
                let omega = 11.5;
                let spring = self.velocity + omega * delta;
                let decay = (-omega * t).exp();
                self.focus = self.target + (delta + spring * t) * decay;
                self.velocity = (self.velocity - omega * spring * t) * decay;
                changed = true;
            }
            let active_idx = self.target.round() as isize;
            for i in 0..n_rows {
                let dist = (i as isize - active_idx).unsigned_abs().min(8) as f32;
                let omega = (12.2 - dist * 0.72).max(6.2);
                let delta = self.row_focus[i] - self.target;
                if delta.abs() > 0.001 || self.row_vel[i].abs() > 0.005 {
                    let spring = self.row_vel[i] + omega * delta;
                    let decay = (-omega * t).exp();
                    self.row_focus[i] = self.target + (delta + spring * t) * decay;
                    self.row_vel[i] = (self.row_vel[i] - omega * spring * t) * decay;
                    changed = true;
                }
            }
        }
        Ok(changed)
    }

    fn reset_lyric_springs(&mut self) {
        let n = self.lyrics.0.len();
        self.row_focus = vec![self.target; n];
        self.row_vel = vec![0.0; n];
    }

    pub fn scroll(&mut self, delta_lines: f32) {
        if matches!(
            self.modal,
            Modal::Comments | Modal::QueueDrawer | Modal::Settings(_)
        ) {
            self.modal_scroll_y = (self.modal_scroll_y + delta_lines * 52.0).max(0.0);
            return;
        }
        if self.modal != Modal::None {
            return;
        }
        if self.now_playing && self.np_tab == NpTab::Lyrics {
            self.follow = false;
            self.target = (self.target + delta_lines)
                .clamp(0.0, self.lyrics.0.len().saturating_sub(1) as f32);
        } else {
            self.scroll_y = (self.scroll_y + delta_lines * 56.0).max(0.0);
        }
    }

    pub fn set_volume(&mut self, level: f32) {
        self.volume = level.clamp(0.0, 1.0);
        self.settings.muted = self.volume <= 0.001;
        if self.volume > 0.001 {
            self.remembered_volume = self.volume;
            self.settings.volume = self.volume;
        }
        self.player.set_volume(self.volume);
        let _ = self.settings.save(&self.dirs);
    }

    fn apply_effects_now(&mut self) {
        let dsp = self.settings.effects.to_dsp();
        self.player
            .set_effects(self.settings.effects.enabled.then_some(dsp));
        let _ = self.settings.save(&self.dirs);
    }

    pub fn drag_slider(&mut self, kind: SliderKind, r: Rect, x: f32, y: f32) {
        let frac_x = ((x - r.left) / (r.right - r.left).max(1.0)).clamp(0.0, 1.0);
        let frac_y = 1.0 - ((y - r.top) / (r.bottom - r.top).max(1.0)).clamp(0.0, 1.0);
        match kind {
            SliderKind::Progress => self.drag_progress = Some(frac_x),
            SliderKind::Volume => self.set_volume(frac_x),
            SliderKind::EqBand(idx) if idx < 10 => {
                self.settings.effects.enabled = true;
                self.settings.effects.preset = "custom".into();
                self.settings.effects.bands[idx] =
                    f64::from(((frac_y * 24.0) - 12.0).clamp(-12.0, 12.0));
                self.apply_effects_now();
            }
            SliderKind::FxBass => {
                self.settings.effects.enabled = true;
                self.settings.effects.preset = "custom".into();
                self.settings.effects.bass = (frac_x * 2.0 - 1.0) as f64;
                self.apply_effects_now();
            }
            SliderKind::FxTreble => {
                self.settings.effects.enabled = true;
                self.settings.effects.preset = "custom".into();
                self.settings.effects.treble = (frac_x * 2.0 - 1.0) as f64;
                self.apply_effects_now();
            }
            SliderKind::FxVocal => {
                self.settings.effects.enabled = true;
                self.settings.effects.preset = "custom".into();
                self.settings.effects.vocal = frac_x as f64;
                self.apply_effects_now();
            }
            SliderKind::FxWidth => {
                self.settings.effects.enabled = true;
                self.settings.effects.preset = "custom".into();
                self.settings.effects.width = frac_x as f64;
                self.apply_effects_now();
            }
            SliderKind::FxLoudness => {
                self.settings.effects.enabled = true;
                self.settings.effects.preset = "custom".into();
                self.settings.effects.loudness = frac_x as f64;
                self.apply_effects_now();
            }
            _ => {}
        }
    }

    pub fn activate(&mut self, action: Action) {
        if action != Action::FocusSearch {
            self.search_focused = false;
        }
        match action {
            Action::Nav(page) => {
                if self.page != page {
                    self.prev_page = self.page;
                    self.page = page;
                    self.scroll_y = 0.0;
                }
                self.now_playing = false;
                self.modal = Modal::None;
                if !self.offline {
                    match page {
                        Page::Discovery if self.discovery_playlists.is_empty() => {
                            self.fetch_discovery();
                        }
                        Page::Daily if self.daily_songs.is_empty() => self.fetch_daily(),
                        Page::PersonalFm if self.fm_tracks.is_empty() => self.fetch_fm(false),
                        Page::Cloud if self.cloud_drive.is_none() => self.fetch_cloud(),
                        Page::Podcast
                            if self.podcasts_rec.is_empty() && self.podcasts_hot.is_empty() =>
                        {
                            self.fetch_podcasts();
                        }
                        Page::Search => self.search_focused = true,
                        _ => {}
                    }
                }
            }
            Action::Back => {
                self.page = self.prev_page;
                self.scroll_y = 0.0;
            }
            Action::SetDeck(idx) => {
                self.deck_index = idx.min(3);
            }
            Action::OpenNowPlaying => {
                if self.current_track().is_some() {
                    self.now_playing = true;
                    self.modal = Modal::None;
                } else {
                    self.say("请先选择一首歌曲");
                }
            }
            Action::CloseNowPlaying => {
                self.now_playing = false;
                if self.fullscreen {
                    self.request_toggle_fullscreen = true;
                }
            }
            Action::SetNpTab(tab) => {
                self.np_tab = tab;
                self.scroll_y = 0.0;
            }
            Action::ToggleFullscreen => self.request_toggle_fullscreen = true,
            Action::ToggleMiniMode => {
                self.mini_mode = !self.mini_mode;
                self.request_toggle_mini = true;
            }
            Action::OpenModal(modal) => {
                if self.modal == modal {
                    self.modal = Modal::None;
                } else {
                    self.modal = modal;
                    self.modal_scroll_y = 0.0;
                    if modal == Modal::Login && self.profile.is_none() && !self.offline {
                        self.start_qr_login();
                    }
                }
            }
            Action::OpenComments => {
                self.modal_scroll_y = 0.0;
                self.open_comments();
            }
            Action::CloseModal | Action::ModalBackdrop => self.modal = Modal::None,
            Action::ModalBody => {}
            Action::Previous => self.step_track(true),
            Action::Next => self.step_track(false),
            Action::Play => {
                if self.current_track().is_none() && !self.local_lib.tracks.is_empty() {
                    let tracks: Vec<_> =
                        self.local_lib.tracks.iter().map(|t| t.to_saved()).collect();
                    self.start_queue(tracks, 0);
                } else if self.player.state() == State::Idle && self.current_track().is_some() {
                    self.load_current_track();
                } else {
                    self.player
                        .pause(!self.player.is_paused() && self.player.state() != State::Ended);
                }
            }
            Action::Mode => {
                self.queue_mode = match self.queue_mode {
                    Mode::Order => Mode::Loop,
                    Mode::Loop => Mode::One,
                    Mode::One => Mode::Shuffle,
                    Mode::Shuffle => Mode::Order,
                };
                self.player.set_mode(self.queue_mode);
                let label = match self.queue_mode {
                    Mode::Order => "顺序播放",
                    Mode::Loop => "列表循环",
                    Mode::One => "单曲循环",
                    Mode::Shuffle => "随机播放",
                };
                self.say(label);
            }
            Action::Mute => self.set_volume(if self.volume > 0.001 {
                0.0
            } else {
                self.remembered_volume
            }),
            Action::Slider(SliderKind::Progress) => {
                let pos = self.time();
                if self.drag_progress.take().is_some() {
                    self.player.seek(pos);
                    self.follow = true;
                }
            }
            Action::Slider(_) => {}
            Action::ToggleLikeCurrent => {
                let Some(tr) = self.current_track().cloned() else {
                    return;
                };
                if tr.id <= 0 {
                    self.say("仅支持收藏在线歌曲");
                    return;
                }
                let next_like = !self.liked_ids.contains(&tr.id);
                if next_like {
                    self.liked_ids.insert(tr.id);
                    self.say("已添加到我喜欢的音乐");
                } else {
                    self.liked_ids.remove(&tr.id);
                    self.say("已取消喜欢");
                }
                if !self.offline {
                    let client = self.netease.clone();
                    thread::spawn(move || {
                        let _ = client.like_song(tr.id, next_like);
                    });
                }
            }
            Action::DownloadCurrent => {
                let Some(tr) = self.current_track().cloned() else {
                    return;
                };
                if tr.id <= 0 {
                    self.say("该曲目已在本地");
                    return;
                }
                if self.downloads.enqueue(tr).is_some() {
                    let _ = self.downloads.save(&self.dirs);
                    self.pump_downloads();
                    self.say("已加入下载队列");
                } else {
                    self.say("该曲目已在下载列表中");
                }
            }
            Action::LikeComment(cid, like) => {
                if let Some(page) = &mut self.comments {
                    for c in page.hot.iter_mut().chain(page.latest.iter_mut()) {
                        if c.id == cid {
                            c.liked = like;
                            if like {
                                c.liked_count += 1;
                            } else {
                                c.liked_count = c.liked_count.saturating_sub(1);
                            }
                        }
                    }
                }
                if !self.offline && !self.comments_thread.is_empty() {
                    let client = self.netease.clone();
                    let thread_id = self.comments_thread.clone();
                    thread::spawn(move || {
                        let _ = client.like_comment(&thread_id, cid, like);
                    });
                }
            }
            Action::Lyric(row) => {
                if !self.lyrics.plain()
                    && let Some(line) = self.lyrics.0.get(row)
                {
                    self.player
                        .seek(Duration::from_nanos(line.start.max(0) as u64));
                    self.follow = true;
                }
            }
            Action::ToggleTrans => {
                self.settings.lyric_trans = !self.settings.lyric_trans;
                let _ = self.settings.save(&self.dirs);
            }
            Action::ToggleRoman => {
                self.settings.lyric_roman = !self.settings.lyric_roman;
                let _ = self.settings.save(&self.dirs);
            }
            Action::ToggleLyricBlur => {
                self.settings.lyric_blur = !self.settings.lyric_blur;
                let _ = self.settings.save(&self.dirs);
            }
            Action::ToggleDesktopLyrics => {
                self.settings.desktop_lyrics = !self.settings.desktop_lyrics;
                let _ = self.settings.save(&self.dirs);
                self.say(if self.settings.desktop_lyrics {
                    "已开启桌面歌词"
                } else {
                    "已关闭桌面歌词"
                });
            }
            Action::ToggleDesktopLyricsLock => {
                self.settings.desktop_lyrics_locked = !self.settings.desktop_lyrics_locked;
                let _ = self.settings.save(&self.dirs);
                self.say(if self.settings.desktop_lyrics_locked {
                    "桌面歌词已锁定（鼠标穿透）"
                } else {
                    "桌面歌词已解锁"
                });
            }
            Action::PlayQueueIndex(idx) => {
                if idx < self.queue_tracks.len() {
                    self.queue_index = idx;
                    self.load_current_track();
                }
            }
            Action::RemoveQueueIndex(idx) => {
                if idx < self.queue_tracks.len() {
                    self.queue_tracks.remove(idx);
                    if self.queue_tracks.is_empty() {
                        self.player.stop();
                        self.queue_index = 0;
                    } else if idx < self.queue_index {
                        self.queue_index -= 1;
                    } else if idx == self.queue_index {
                        self.queue_index = self.queue_index.min(self.queue_tracks.len() - 1);
                        self.load_current_track();
                    }
                }
            }
            Action::ClearQueue => {
                self.queue_tracks.clear();
                self.queue_index = 0;
                self.player.stop();
                self.say("已清空播放队列");
            }
            Action::PlayLocalIndex(idx) => {
                let tracks: Vec<_> = self.local_lib.tracks.iter().map(|t| t.to_saved()).collect();
                self.start_queue(tracks, idx);
            }
            Action::PlayAllLocal => {
                let tracks: Vec<_> = self.local_lib.tracks.iter().map(|t| t.to_saved()).collect();
                self.start_queue(tracks, 0);
            }
            Action::AddLocalFolder => self.request_add_folder = true,
            Action::RescanLocal => {
                self.rescan_local();
                self.say("正在扫描本地音乐…");
            }
            Action::PlayRecentIndex(idx) => {
                let tracks: Vec<_> = self
                    .history
                    .entries
                    .iter()
                    .map(|e| e.track.clone())
                    .collect();
                self.start_queue(tracks, idx);
            }
            Action::PlayAllRecent => {
                let tracks: Vec<_> = self
                    .history
                    .entries
                    .iter()
                    .map(|e| e.track.clone())
                    .collect();
                self.start_queue(tracks, 0);
            }
            Action::ClearRecent => {
                self.history.entries.clear();
                let _ = self.history.save(&self.dirs);
                self.say("已清空最近播放");
            }
            Action::PlayDailyIndex(idx) => {
                let q = self.settings.quality.label();
                let tracks: Vec<_> = self.daily_songs.iter().map(|t| t.to_saved(q)).collect();
                self.start_queue(tracks, idx);
            }
            Action::PlayAllDaily => self.activate(Action::PlayDailyIndex(0)),
            Action::OpenPlaylist(id) => self.open_playlist(id),
            Action::OpenAlbum(id) => self.open_album(id),
            Action::OpenArtist(id) => self.open_artist(id),
            Action::PlayDetailIndex(idx) => {
                let q = self.settings.quality.label();
                let tracks = match self.page {
                    Page::Playlist(_) => self
                        .active_playlist
                        .as_ref()
                        .map(|p| p.tracks.iter().map(|t| t.to_saved(q)).collect())
                        .unwrap_or_default(),
                    Page::Album(_) => self
                        .active_album
                        .as_ref()
                        .map(|a| a.songs.iter().map(|t| t.to_saved(q)).collect())
                        .unwrap_or_default(),
                    Page::Artist(_) => self
                        .active_artist
                        .as_ref()
                        .map(|a| a.songs.iter().map(|t| t.to_saved(q)).collect())
                        .unwrap_or_default(),
                    _ => Vec::new(),
                };
                self.start_queue(tracks, idx);
            }
            Action::PlayAllDetail => self.activate(Action::PlayDetailIndex(0)),
            Action::FocusSearch => self.search_focused = true,
            Action::SubmitSearch => self.submit_search(),
            Action::SetSearchTab(tab) => {
                self.search_tab = tab;
                self.scroll_y = 0.0;
                if !self.search_query.trim().is_empty() {
                    self.submit_search();
                }
            }
            Action::PlaySearchSong(idx) => {
                let q = self.settings.quality.label();
                let tracks: Vec<_> = self
                    .search_result
                    .songs
                    .iter()
                    .map(|t| t.to_saved(q))
                    .collect();
                self.start_queue(tracks, idx);
            }
            Action::SetFmMode(m) => {
                self.fm_mode = match m {
                    1 => "FAMILIAR",
                    2 => "EXPLORE",
                    _ => "DEFAULT",
                };
                self.fetch_fm(true);
            }
            Action::FmPlay => {
                if self.fm_tracks.is_empty() {
                    self.fetch_fm(true);
                } else {
                    let q = self.settings.quality.label();
                    let tracks: Vec<_> = self.fm_tracks.iter().map(|t| t.to_saved(q)).collect();
                    self.start_queue(tracks, 0);
                }
            }
            Action::FmNext => {
                if !self.fm_tracks.is_empty() {
                    self.fm_tracks.remove(0);
                }
                if self.fm_tracks.is_empty() {
                    self.fetch_fm(true);
                } else {
                    self.activate(Action::FmPlay);
                }
            }
            Action::FmTrash => {
                if let Some(tr) = self.fm_tracks.first().cloned() {
                    if !self.offline {
                        let client = self.netease.clone();
                        thread::spawn(move || {
                            let _ = client.fm_trash(tr.id);
                        });
                    }
                    self.say("已移出私人 FM 推荐");
                    self.activate(Action::FmNext);
                }
            }
            Action::RefreshCloud => self.fetch_cloud(),
            Action::PlayCloudIndex(idx) => {
                if let Some(d) = &self.cloud_drive {
                    let q = self.settings.quality.label();
                    let tracks: Vec<_> = d.songs.iter().map(|t| t.to_saved(q)).collect();
                    self.start_queue(tracks, idx);
                }
            }
            Action::PlayAllCloud => self.activate(Action::PlayCloudIndex(0)),
            Action::DeleteCloudTrack(track_id) => {
                if let Some(d) = &self.cloud_drive {
                    let fid = d.file_ids.get(&track_id).copied().unwrap_or(track_id);
                    let client = self.netease.clone();
                    let tx = self.tx.clone();
                    thread::spawn(move || {
                        let ok = client.cloud_delete(&[fid]).is_ok();
                        let _ = tx.send(WorkerMsg::CloudDeleted { track_id, ok });
                    });
                }
            }
            Action::OpenPodcast(id) => self.open_podcast(id),
            Action::PlayPodcastEpisode(idx) => {
                if let Some((pod, progs)) = &self.active_podcast {
                    let tracks: Vec<_> = progs
                        .iter()
                        .map(|p| p.to_track(pod).to_saved("播客"))
                        .collect();
                    self.start_queue(tracks, idx);
                }
            }
            Action::PlayAllPodcast => self.activate(Action::PlayPodcastEpisode(0)),
            Action::RetryFailedDownloads => {
                let n = self.downloads.retry_failed();
                let _ = self.downloads.save(&self.dirs);
                self.pump_downloads();
                self.say(format!("已重试 {n} 个失败任务"));
            }
            Action::ClearDoneDownloads => {
                self.downloads.clear_done();
                let _ = self.downloads.save(&self.dirs);
                self.say("已清除已完成下载记录");
            }
            Action::RemoveDownload(idx) => {
                self.downloads.remove(idx);
                let _ = self.downloads.save(&self.dirs);
            }
            Action::PlayDownload(idx) => {
                if let Some(item) = self.downloads.items.get(idx)
                    && let DownloadStatus::Done { path, quality } = &item.status
                {
                    let mut tr = item.track.clone();
                    tr.local_path = Some(path.clone());
                    tr.quality_label.clone_from(quality);
                    self.start_queue(vec![tr], 0);
                }
            }
            Action::ChooseDownloadDir => self.request_choose_download_dir = true,
            Action::SetAppearance(app) => {
                self.settings.appearance = app;
                let _ = self.settings.save(&self.dirs);
            }
            Action::SetMotion(m) => {
                self.settings.motion = m;
                let _ = self.settings.save(&self.dirs);
            }
            Action::SetBackdrop(style) => {
                self.settings.backdrop = style;
                let _ = self.settings.save(&self.dirs);
                self.say(format!("播放页背景：{}", style.label()));
            }
            Action::TogglePowerSaver => {
                self.settings.power_saver = !self.settings.power_saver;
                let _ = self.settings.save(&self.dirs);
                self.say(if self.settings.power_saver {
                    "已开启省电模式（关闭模糊与动态背景）"
                } else {
                    "已关闭省电模式"
                });
            }
            Action::SetAccent(rgb) => {
                self.settings.accent_rgb = rgb;
                self.settings.accent_cover = false;
                let _ = self.settings.save(&self.dirs);
            }
            Action::ToggleAccentCover => {
                self.settings.accent_cover = !self.settings.accent_cover;
                let _ = self.settings.save(&self.dirs);
            }
            Action::SetQuality(q) => {
                self.settings.quality = q;
                let _ = self.settings.save(&self.dirs);
                self.say(format!("在线音质已设为 {}", q.label()));
            }
            Action::ToggleNormalizeLoudness => {
                self.settings.normalize_loudness = !self.settings.normalize_loudness;
                self.player.set_replay_gain(
                    self.current_gain.0,
                    self.current_gain.1,
                    self.settings.normalize_loudness,
                );
                let _ = self.settings.save(&self.dirs);
            }
            Action::CycleSpeed => {
                let speeds = [0.75f32, 1.0, 1.25, 1.5, 2.0];
                let idx = speeds
                    .iter()
                    .position(|&s| (s - self.settings.playback_speed).abs() < 0.05)
                    .unwrap_or(1);
                let next = speeds[(idx + 1) % speeds.len()];
                self.settings.playback_speed = next;
                self.player.set_speed(next);
                let _ = self.settings.save(&self.dirs);
                self.say(format!("播放倍速：{next:.2}×"));
            }
            Action::CycleFade => {
                let fades = [0u32, 400, 1200, 2500];
                let idx = fades
                    .iter()
                    .position(|&f| f == self.settings.fade_ms)
                    .unwrap_or(1);
                let next = fades[(idx + 1) % fades.len()];
                self.settings.fade_ms = next;
                self.player.set_fade_ms(next);
                let _ = self.settings.save(&self.dirs);
            }
            Action::CycleAudioDevice => {
                self.audio_devices = Player::list_devices();
                let next = if self.audio_devices.is_empty() {
                    String::new()
                } else if self.settings.audio_device.is_empty() {
                    self.audio_devices[0].clone()
                } else if let Some(i) = self
                    .audio_devices
                    .iter()
                    .position(|d| d == &self.settings.audio_device)
                {
                    if i + 1 < self.audio_devices.len() {
                        self.audio_devices[i + 1].clone()
                    } else {
                        String::new()
                    }
                } else {
                    String::new()
                };
                self.settings.audio_device.clone_from(&next);
                let _ = self.settings.save(&self.dirs);
                self.switch_audio_device((!next.is_empty()).then_some(next.as_str()));
                let lbl = if next.is_empty() {
                    "系统默认"
                } else {
                    next.as_str()
                };
                self.say(format!("输出设备：{lbl}"));
            }
            Action::ToggleDiscordRpc => {
                self.settings.discord_rpc = !self.settings.discord_rpc;
                let _ = self.settings.save(&self.dirs);
                self.sync_discord();
            }
            Action::ToggleLyricGlow => {
                self.settings.lyric_glow = !self.settings.lyric_glow;
                let _ = self.settings.save(&self.dirs);
            }
            Action::ToggleCloseToTray => {
                self.settings.close_to_tray = !self.settings.close_to_tray;
                let _ = self.settings.save(&self.dirs);
            }
            Action::RemoveLocalFolder(idx) => {
                if idx < self.settings.local_folders.len() {
                    self.settings.local_folders.remove(idx);
                    let _ = self.settings.save(&self.dirs);
                    self.rescan_local();
                }
            }
            Action::ClearCache => {
                let _ = self.dirs.clear_cache();
                self.thumbs.clear();
                self.say("已清理音频与封面缓存");
            }
            Action::OpenFiles => self.request_open_files = true,
            Action::ToggleEffects => {
                self.settings.effects.enabled = !self.settings.effects.enabled;
                self.apply_effects_now();
            }
            Action::ApplyPreset(idx) => {
                if let Some(p) = cloudy_storage::settings::EFFECT_PRESETS.get(idx) {
                    self.settings.effects.apply_preset(p.id);
                    self.apply_effects_now();
                    self.say(format!("音效：{}", p.label));
                }
            }
            Action::SetRoom(idx) => {
                if let Some(r) = cloudy_storage::settings::ROOM_DEFS.get(idx) {
                    self.settings.effects.room = r.id.to_owned();
                    if !r.id.is_empty() {
                        self.settings.effects.enabled = true;
                    }
                    self.apply_effects_now();
                }
            }
            Action::SetSpatial(mode) => {
                self.settings.effects.spatial = match mode {
                    1 => "8d".into(),
                    2 => "360".into(),
                    _ => String::new(),
                };
                if mode != 0 {
                    self.settings.effects.enabled = true;
                }
                self.apply_effects_now();
            }
            Action::RefreshQr => self.start_qr_login(),
            Action::Logout => {
                self.netease.logout();
                self.profile = None;
                self.user_made.clear();
                self.user_saved.clear();
                self.liked_ids.clear();
                self.cloud_drive = None;
                self.modal = Modal::None;
                self.say("已退出登录");
            }
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::path::Path;

    // A drag previews position without seeking until release, including while paused, and lyric click seeks.
    #[test]
    fn seek_on_release_and_lyric_click() -> Result<()> {
        let root = std::env::temp_dir().join(format!("cloudy-rs-model-{}", std::process::id()));
        let dirs = AppDirs::from_root(&root);
        let (player, _out) = Player::offline(48000)?;
        let path =
            Path::new(env!("CARGO_MANIFEST_DIR")).join("../../internal/player/testdata/seek.flac");
        let mut m = Model::new(
            dirs,
            player,
            vec![path],
            Some(MotionLevel::Off),
            true,
            Duration::ZERO,
        );
        loop {
            m.tick(0.0)?;
            if m.ready() {
                break;
            }
            std::thread::yield_now();
        }
        let bar = crate::canvas::rect(100.0, 500.0, 200.0, 12.0);
        m.drag_slider(SliderKind::Progress, bar, 200.0, 506.0);
        assert_eq!(m.time(), Duration::from_millis(2500));
        assert_eq!(m.player.position(), Duration::ZERO);
        m.activate(Action::Slider(SliderKind::Progress));
        assert_eq!(m.player.position(), Duration::from_millis(2500));
        assert!(m.player.is_paused());

        m.lyrics = Timeline::from_text("[00:01]一\n[00:03]二");
        m.scroll(1.0);
        m.tick(0.0)?;
        assert!(!m.follow);
        m.activate(Action::Lyric(1));
        assert!(m.follow);
        assert_eq!(m.player.position(), Duration::from_secs(3));

        // Mini mode, backdrop, playback speed, fade, and loudness normalization toggle state cleanly.
        assert!(!m.mini_mode);
        m.activate(Action::ToggleMiniMode);
        assert!(m.mini_mode && m.request_toggle_mini);
        m.activate(Action::SetBackdrop(BackdropStyle::Ripple));
        assert_eq!(m.settings.backdrop, BackdropStyle::Ripple);
        m.activate(Action::CycleSpeed);
        assert!((m.settings.playback_speed - 1.25).abs() < 0.01);
        m.activate(Action::TogglePowerSaver);
        assert!(m.settings.power_saver && !m.motion_enabled());

        let _ = std::fs::remove_dir_all(&root);
        Ok(())
    }
}
