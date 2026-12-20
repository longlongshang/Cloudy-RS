//! Main-thread application state, unified local/online playback queue,
//! Apple Music staggered lyric physics, persistent download manager,
//! Discord Rich Presence, and background worker dispatch.
mod session;
use crate::{
    art::{self, CoverPalette, SIDE, THUMB_SIDE},
    canvas::{Rect, contains},
    discord::{DiscordRpc, Presence, now_epoch_ms},
    theme::Palette,
};
use cloudy_core::lyrics::Timeline;
use cloudy_netease::{
    AlbumProfile, ArtistProfile, CloudDrive, CommentsPage, NeteaseClient, Playlist, Podcast,
    Profile, Program, QrStatus, RecognizedSong, SearchResult, SearchType, Track,
    cache::{
        download_track_with_assets, fetch_cached_cover, resolve_and_cache_audio, stream_audio,
    },
};
use cloudy_playback::{
    AnalysisSnapshot, CaptureSource, LiveCapture, Metadata, Player, Result, State,
    queue::{Mode, Queue},
    speech,
};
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
    Recognize,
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
    ToggleMoreWords,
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
    UploadCloudFiles,
    PlayCloudIndex(usize),
    PlayAllCloud,
    DeleteCloudTrack(i64),
    // Song Recognition & Local Captions
    StartRecognize,
    StopRecognize,
    SetRecognizeMic(bool),
    PlayRecognized(usize),
    ToggleCaptions,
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
    ToggleAutoMix,
    CycleSpeed,
    CycleFade,
    CycleAudioDevice,
    ToggleDiscordRpc,
    ToggleLyricGlow,
    ToggleCloseToTray,
    ToggleTaskbarProgress,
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
    /// The drawing clip also bounds input. Previously a scrolled-off switch
    /// could accept clicks in the modal header or outside the window.
    pub fn clip_since(&mut self, first: usize, clip: Rect) {
        let mut keep = first;
        for i in first..self.zones.len() {
            let mut zone = self.zones[i];
            let r = &mut zone.rect;
            r.left = r.left.max(clip.left);
            r.top = r.top.max(clip.top);
            r.right = r.right.min(clip.right);
            r.bottom = r.bottom.min(clip.bottom);
            if r.left < r.right && r.top < r.bottom {
                self.zones[keep] = zone;
                keep += 1;
            }
        }
        self.zones.truncate(keep);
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
        stream: Option<cloudy_playback::stream::Stream>,
        quality_label: String,
        gain_db: f64,
        peak: f64,
    },
    OnlineLyrics {
        gen_id: u64,
        timeline: Timeline,
    },
    MoreWords {
        request: std::sync::Weak<()>,
        timeline: Timeline,
    },
    OnlineArtwork {
        gen_id: u64,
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
        generation: u64,
        key: String,
        side: usize,
        bits: Vec<bool>,
    },
    QrFailed {
        generation: u64,
    },
    QrPolled {
        generation: u64,
        key: String,
        status: QrStatus,
    },
    ThumbLoaded {
        key: u64,
        pixels: Vec<u8>,
    },
    LocalScanned(LocalLibrary),
    AutoMixPlanned {
        gen_id: u64,
        next_path: PathBuf,
        plan: cloudy_playback::TransitionPlan,
    },
    CloudUploadProgress {
        status: String,
    },
    CloudUploadDone {
        uploaded: usize,
        failed: usize,
        last_error: Option<String>,
    },
    RecognizeProgress {
        gen_id: u64,
        secs: f32,
        level: f32,
    },
    RecognizeDone {
        gen_id: u64,
        results: Vec<RecognizedSong>,
        error: Option<String>,
    },
    CaptionSegment {
        gen_id: u64,
        segment: speech::CaptionSegment,
    },
    CaptionStatus {
        gen_id: u64,
        done: bool,
        error: Option<String>,
    },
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
        if lines.0.iter().any(|l| l.timed) {
            return lines;
        }
        let enhanced = Timeline::from_text(&lrc);
        if enhanced.0.iter().any(|l| l.timed) {
            return enhanced.with_reference(&lines).unwrap_or(lines);
        }
        if !lines.0.is_empty() {
            return with_timed_sidecar(path, lines);
        }
    }
    with_timed_sidecar(path, Timeline::from_text(&lrc))
}

fn with_timed_sidecar(path: &Path, base: Timeline) -> Timeline {
    if base.0.iter().any(|l| l.timed) {
        return base;
    }
    let ttml = read_text_file(path, "ttml");
    if !ttml.is_empty()
        && let Some(t) = Timeline::from_ttml(&ttml).with_reference(&base)
    {
        return t;
    }
    let mut raw = vec![];
    if let Ok(file) = std::fs::File::open(path.with_extension("krc"))
        && file.take((4 << 20) + 1).read_to_end(&mut raw).is_ok()
        && let Some(t) = Timeline::from_krc_bytes(&raw).with_reference(&base)
    {
        return t;
    }
    base
}

pub struct Model {
    pub dirs: AppDirs,
    pub settings: AppSettings,
    pub history: PlayHistory,
    pub local_lib: LocalLibrary,
    pub downloads: DownloadQueue,
    active_download: Option<(u64, std::sync::Arc<()>)>,
    pub netease: NeteaseClient,
    pub player: Player,
    pub offline: bool,

    // Unified playback queue
    pub queue: Queue<SavedTrack>,
    session_writer: session::Writer,
    pause_on_load: bool,
    pub loading_online: bool,
    pub(crate) load_gen: u64,
    automix_planned_gen: u64,
    pub automix_badge: Option<String>,
    audio_request: Option<std::sync::Arc<()>>,
    words_request: Option<std::sync::Arc<()>>,
    original_lyrics: Option<Timeline>,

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
    pub cloud_upload_status: Option<String>,
    pub podcasts_rec: Vec<Podcast>,
    pub podcasts_hot: Vec<Podcast>,
    pub podcasts_loading: bool,
    pub comments: Option<CommentsPage>,
    pub comments_loading: bool,
    pub comments_thread: String,

    // Song recognition (听歌识曲) & local ASR captions
    pub recognize_mic: bool,
    pub recognize_active: bool,
    pub recognize_secs: f32,
    pub recognize_level: f32,
    pub recognize_status: String,
    pub recognize_results: Vec<RecognizedSong>,
    recognize_gen: u64,
    recognize_cancel: Option<std::sync::Arc<std::sync::atomic::AtomicBool>>,
    pub captions_active: bool,
    captions_segments: Vec<speech::CaptionSegment>,
    captions_cancel: Option<std::sync::Arc<std::sync::atomic::AtomicBool>>,

    // Audio devices & Discord RPC
    pub audio_devices: Vec<String>,
    discord: DiscordRpc,

    // QR Login
    pub qr_key: Option<String>,
    pub qr_matrix: Option<(usize, Vec<bool>)>,
    pub qr_status: String,
    qr_last_poll: Instant,
    login_client: Option<NeteaseClient>,
    qr_generation: u64,
    polling: bool,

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
    pub request_upload_cloud: bool,
    pub request_choose_download_dir: bool,
    pub request_toggle_fullscreen: bool,
    pub request_toggle_mini: bool,
    pub request_raise: bool,
    pub request_quit: bool,

    // Background worker channel
    tx: Sender<WorkerMsg>,
    rx: Receiver<WorkerMsg>,
    account_tx: Sender<WorkerMsg>,
    account_rx: Receiver<WorkerMsg>,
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
        let (account_tx, account_rx) = mpsc::channel();
        let mut m = Self {
            dirs,
            settings,
            history,
            local_lib,
            downloads,
            active_download: None,
            netease,
            player,
            offline,
            queue: Queue::new(vec![]),
            session_writer: session::Writer::default(),
            pause_on_load: false,
            loading_online: false,
            load_gen: 0,
            automix_planned_gen: 0,
            automix_badge: None,
            audio_request: None,
            words_request: None,
            original_lyrics: None,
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
            cloud_upload_status: None,
            podcasts_rec: Vec::new(),
            podcasts_hot: Vec::new(),
            podcasts_loading: false,
            comments: None,
            comments_loading: false,
            comments_thread: String::new(),
            recognize_mic: false,
            recognize_active: false,
            recognize_secs: 0.0,
            recognize_level: 0.0,
            recognize_status: "点击「开始识曲」聆听系统音频或麦克风".into(),
            recognize_results: Vec::new(),
            recognize_gen: 0,
            recognize_cancel: None,
            captions_active: false,
            captions_segments: Vec::new(),
            captions_cancel: None,
            audio_devices,
            discord: DiscordRpc::new(),
            qr_key: None,
            qr_matrix: None,
            qr_status: "请使用网易云音乐 App 扫码登录".into(),
            qr_last_poll: Instant::now(),
            login_client: None,
            qr_generation: 0,
            polling: false,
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
            request_upload_cloud: false,
            request_choose_download_dir: false,
            request_toggle_fullscreen: false,
            request_toggle_mini: false,
            request_raise: false,
            request_quit: false,
            tx,
            rx,
            account_tx,
            account_rx,
            seek_after_load: None,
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
            m.queue = Queue::new(saved);
            m.load_at(at, offline);
        } else if !offline && !session.tracks.is_empty() {
            m.restore_queue(session);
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
        self.queue.current()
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
            self.position()
        }
    }

    pub fn position(&self) -> Duration {
        self.seek_after_load
            .unwrap_or_else(|| self.player.position())
    }

    pub fn seek_to(&mut self, pos: Duration) {
        if self.current_track().is_none() {
            return;
        }
        let pos = self.duration().map_or(pos, |d| d.min(pos));
        if self.loading_online {
            self.seek_after_load = Some(pos);
        } else {
            self.player.seek(pos);
        }
        self.follow = true;
    }

    pub fn wants_playback(&self) -> bool {
        if self.loading_online {
            !self.pause_on_load
        } else {
            !self.player.is_paused()
                && !matches!(
                    self.player.state(),
                    State::Ended | State::Idle | State::Failed
                )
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
        let mode = self.queue.mode();
        let row = index.min(tracks.len() - 1);
        self.queue = Queue::new(tracks);
        self.queue.jump(row);
        self.queue.set_mode(mode);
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
            if let Some(stream) = self.player.current_stream() {
                next_player.play_stream(stream, pos, was_paused);
            } else if let Some(p) = cur_path {
                next_player.play_at(vec![p], 0, pos, was_paused);
            }
            self.player = next_player;
        }
    }

    fn load_current_track(&mut self) {
        self.load_at(Duration::ZERO, false);
    }

    fn load_at(&mut self, offset: Duration, paused: bool) {
        let Some(track) = self.queue.current().cloned() else {
            return;
        };
        self.seek_after_load = Some(offset);
        self.pause_on_load = paused || self.offline;
        self.load_gen += 1;
        let gen_id = self.load_gen;
        self.automix_planned_gen = 0;
        self.automix_badge = None;
        self.stop_captions();
        self.audio_request = None;
        self.words_request = None;
        self.original_lyrics = None;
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

        if !self.offline && !paused {
            self.history.record(track.clone());
            let _ = self.history.save(&self.dirs);
            self.save_session();
        }

        if let Some(path) = track.local_path.clone() {
            self.loading_online = false;
            self.player.set_replay_gain(0.0, 0.0, false);
            self.player
                .play_at(vec![path.clone()], 0, offset, self.pause_on_load);
            self.seek_after_load = None;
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
        } else if track.id > 0 && !self.offline {
            self.loading_online = true;
            self.player.stop();
            let client = self.netease.clone();
            let level = self.settings.quality.api_level().to_owned();
            self.request_metadata(&track, gen_id);
            let tx = self.tx.clone();
            let request =
                std::sync::Arc::downgrade(self.audio_request.insert(std::sync::Arc::new(())));
            thread::spawn(move || {
                let mut started = false;
                let send = |audio_path, stream, info: &cloudy_netease::StreamInfo| {
                    let _ = tx.send(WorkerMsg::OnlineTrackReady {
                        gen_id,
                        audio_path,
                        stream,
                        quality_label: info.quality_label().to_owned(),
                        gain_db: info.gain,
                        peak: info.peak,
                    });
                };
                let result = stream_audio(
                    &client,
                    track.id,
                    &level,
                    || request.strong_count() != 0,
                    |stream, info| {
                        started = true;
                        send(stream.path().to_owned(), Some(stream), info);
                    },
                );
                match result {
                    Ok((path, info)) if !started => send(path, None, &info),
                    Err(e) if request.strong_count() != 0 => {
                        let _ = tx.send(WorkerMsg::OnlineTrackFailed {
                            gen_id,
                            error: e.to_string(),
                        });
                    }
                    _ => {}
                }
            });
        }
    }

    // Lyrics and art never hold back a playable stream. Each independently
    // completes against the identity of the load that started it.
    fn request_metadata(&self, track: &SavedTrack, gen_id: u64) {
        let id = track.id;
        let client = self.netease.clone();
        let tx = self.tx.clone();
        thread::spawn(move || {
            let timeline = client
                .lyrics(id)
                .map(|ly| {
                    let built = Timeline::build(&ly.lrc, &ly.translation, &ly.yrc, &ly.roman);
                    if built.0.is_empty() {
                        Timeline::from_text(&ly.lrc)
                    } else {
                        built
                    }
                })
                .unwrap_or_default();
            let _ = tx.send(WorkerMsg::OnlineLyrics { gen_id, timeline });
        });
        if track.cover_url.is_empty() {
            return;
        }
        let url = track.cover_url.clone();
        let client = self.netease.clone();
        let tx = self.tx.clone();
        thread::spawn(move || {
            if let Ok(bytes) = fetch_cached_cover(&client, &url, SIDE)
                && let Ok(cover_pixels) = art::decode(&bytes)
            {
                let palette = art::extract_palette(&cover_pixels);
                let _ = tx.send(WorkerMsg::OnlineArtwork {
                    gen_id,
                    cover_pixels,
                    palette,
                });
            }
        });
    }

    fn request_words(&mut self) {
        self.words_request = None;
        if !self.settings.more_words || self.offline || !self.lyrics.wants_words() {
            return;
        }
        let Some(track) = self
            .current_track()
            .filter(|t| t.id > 0 && t.program_id == 0 && t.local_path.is_none())
            .cloned()
        else {
            return;
        };
        let request = std::sync::Arc::downgrade(self.words_request.insert(std::sync::Arc::new(())));
        let tx = self.tx.clone();
        let reference = self.lyrics.clone();
        thread::spawn(move || {
            if let Some(timeline) =
                cloudy_netease::wordlyrics::find(&track, &reference, || request.strong_count() > 0)
            {
                let _ = tx.send(WorkerMsg::MoreWords { request, timeline });
            }
        });
    }

    pub fn step_track(&mut self, back: bool) {
        if self.queue.step(back) {
            self.load_current_track();
        }
    }

    pub fn pump_downloads(&mut self) {
        if self.offline || self.active_download.is_some() || self.downloads.has_running() {
            return;
        }
        let Some(job) = self.downloads.next_pending().cloned() else {
            return;
        };
        let job_id = job.job_id;
        let token = std::sync::Arc::new(());
        let request = std::sync::Arc::downgrade(&token);
        self.active_download = Some((job_id, token));
        self.downloads
            .set_status(job_id, DownloadStatus::Running { done: 0, total: 0 });
        let _ = self.downloads.save(&self.dirs);

        let client = self.netease.clone();
        let level = self.settings.quality.api_level().to_owned();
        let dest = self.download_dir();
        let tx = self.tx.clone();
        thread::spawn(move || {
            let mut last_emit = Instant::now();
            let res = download_track_with_assets(
                &client,
                &job.track,
                &level,
                &dest,
                || request.strong_count() > 0,
                |done, total| {
                    if last_emit.elapsed() >= Duration::from_millis(120) {
                        last_emit = Instant::now();
                        let _ = tx.send(WorkerMsg::DownloadProgress {
                            job_id,
                            done,
                            total,
                        });
                    }
                },
            );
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
        let tx = self.account_tx.clone();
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
        let tx = self.account_tx.clone();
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
        let tx = self.account_tx.clone();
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
        let tx = self.account_tx.clone();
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
        let tx = self.account_tx.clone();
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
        let tx = self.account_tx.clone();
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
        let tx = self.account_tx.clone();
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
        let tx = self.account_tx.clone();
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
        let tx = self.account_tx.clone();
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
        let tx = self.account_tx.clone();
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
        let tx = self.account_tx.clone();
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
        let tx = self.account_tx.clone();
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

    fn reset_account(&mut self) {
        // Drop every pending reply from the prior account without interrupting local playback.
        (self.account_tx, self.account_rx) = mpsc::channel();
        self.login_client = None;
        self.qr_generation += 1;
        self.qr_status.clear();
        self.qr_key = None;
        self.qr_matrix = None;
        self.polling = false;
        self.profile = None;
        self.user_made.clear();
        self.user_saved.clear();
        self.liked_ids.clear();
        self.cloud_drive = None;
        self.cloud_loading = false;
        self.daily_songs.clear();
        self.daily_loading = false;
        self.fm_tracks.clear();
        self.fm_loading = false;
        self.discovery_playlists.clear();
        self.discovery_charts.clear();
        self.discovery_loading = false;
        self.discovery_error = None;
        self.comments = None;
        self.comments_thread.clear();
        self.comments_loading = false;
        self.active_playlist = None;
        self.active_artist = None;
        self.active_album = None;
        self.active_podcast = None;
        self.detail_loading = false;
        self.search_result = SearchResult::default();
        self.search_query.clear();
        self.search_focused = false;
        self.search_loading = false;
        self.podcasts_hot.clear();
        self.podcasts_rec.clear();
        self.podcasts_loading = false;
        self.modal = Modal::None;
        if !matches!(self.page, Page::Local | Page::Downloads | Page::Recent) {
            self.page = Page::Discovery;
            self.scroll_y = 0.;
        }
        self.prev_page = self.page;
        if !self.offline {
            self.fetch_discovery();
        }
    }

    pub fn start_qr_login(&mut self) {
        if self.offline || self.profile.is_some() || self.modal != Modal::Login {
            return;
        }
        let (generation, client) = self.prepare_qr();
        let tx = self.account_tx.clone();
        thread::spawn(move || {
            if let Ok(key) = client.qr_key()
                && let Ok((side, bits)) = NeteaseClient::qr_matrix(&key)
            {
                let _ = tx.send(WorkerMsg::QrReady {
                    generation,
                    key,
                    side,
                    bits,
                });
            } else {
                let _ = tx.send(WorkerMsg::QrFailed { generation });
            }
        });
    }

    fn prepare_qr(&mut self) -> (u64, NeteaseClient) {
        self.qr_generation += 1;
        let generation = self.qr_generation;
        self.polling = false;
        self.qr_key = None;
        self.qr_matrix = None;
        self.qr_status = "正在获取登录二维码…".into();
        let client = self.netease.pending_login();
        self.login_client = Some(client.clone());
        (generation, client)
    }

    fn poll_qr(&mut self) {
        if self.modal != Modal::Login || self.profile.is_some() || self.polling || self.offline {
            return;
        }
        let Some(key) = self.qr_key.clone() else {
            return;
        };
        if self.qr_last_poll.elapsed() < Duration::from_secs(2) {
            return;
        }
        self.qr_last_poll = Instant::now();
        let Some(client) = self.login_client.clone() else {
            return;
        };
        let generation = self.qr_generation;
        self.polling = true;
        let tx = self.account_tx.clone();
        thread::spawn(move || {
            let status = client
                .qr_check(&key)
                .unwrap_or_else(|_| QrStatus::Error(0, "网络连接失败，正在重试".into()));
            let _ = tx.send(WorkerMsg::QrPolled {
                generation,
                key,
                status,
            });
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

    fn peek_next_track(&self) -> Option<SavedTrack> {
        let len = self.queue.items().len();
        if len == 0 {
            return None;
        }
        let cur = self.queue.cursor()?;
        let next_idx = match self.queue.mode() {
            Mode::One => cur,
            Mode::Order => {
                if cur + 1 < len {
                    cur + 1
                } else {
                    return None;
                }
            }
            Mode::Loop | Mode::Shuffle => (cur + 1) % len,
        };
        self.queue.items().nth(next_idx).cloned()
    }

    fn maybe_plan_automix(&mut self) {
        self.automix_planned_gen = self.load_gen;
        let Some(cur_path) = self.player.queue().current().cloned() else {
            return;
        };
        if !cur_path.exists() {
            return;
        }
        let Some(next) = self.peek_next_track() else {
            return;
        };
        let gen_id = self.load_gen;
        let client = self.netease.clone();
        let level = self.settings.quality.api_level().to_owned();
        let tx = self.tx.clone();
        thread::spawn(move || {
            let next_path = if let Some(p) = next.local_path {
                p
            } else if next.id > 0 {
                match resolve_and_cache_audio(&client, next.id, &level) {
                    Ok((p, _)) => p,
                    Err(_) => return,
                }
            } else {
                return;
            };
            if let Some(plan) = cloudy_playback::automix::plan_files(&cur_path, &next_path) {
                let _ = tx.send(WorkerMsg::AutoMixPlanned {
                    gen_id,
                    next_path,
                    plan,
                });
            }
        });
    }

    fn handle_automix_transition(&mut self) {
        if let Some(tr) = self.current_track()
            && tr.id > 0
            && !self.offline
        {
            let client = self.netease.clone();
            let id = tr.id;
            let secs = self.duration().map_or(180, |d| d.as_secs());
            thread::spawn(move || {
                let _ = client.scrobble(id, 0, secs);
            });
        }
        if !self.queue.ended() {
            return;
        }
        let Some(track) = self.current_track().cloned() else {
            return;
        };
        self.load_gen += 1;
        let gen_id = self.load_gen;
        self.automix_planned_gen = 0;
        self.automix_badge = None;
        self.stop_captions();
        self.words_request = None;
        self.original_lyrics = None;
        self.lyrics = Timeline::default();
        self.lyrics_loaded = false;
        self.cover_pixels.clear();
        self.cover_palette = CoverPalette::default();
        self.cover_key = 0;
        self.quality_badge = track.quality_label.clone();
        self.follow = true;
        self.settled = false;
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
        } else if track.id > 0 && !self.offline {
            self.request_metadata(&track, gen_id);
        }
    }

    pub fn upload_cloud_files(&mut self, paths: Vec<PathBuf>) {
        if paths.is_empty() {
            return;
        }
        if !self.netease.has_session() {
            self.say("请先登录网易云账号再上传云盘");
            self.modal = Modal::Login;
            return;
        }
        let total_files = paths.len();
        self.cloud_upload_status = Some(format!("准备上传 {total_files} 个音频文件…"));
        let client = self.netease.clone();
        let tx = self.tx.clone();
        thread::spawn(move || {
            let mut uploaded = 0usize;
            let mut failed = 0usize;
            let mut last_error = None;
            for (i, path) in paths.iter().enumerate() {
                let name = path
                    .file_name()
                    .map(|n| n.to_string_lossy().into_owned())
                    .unwrap_or_default();
                let _ = tx.send(WorkerMsg::CloudUploadProgress {
                    status: format!("正在上传 ({}/{total_files})：{name}", i + 1),
                });
                let tx_p = tx.clone();
                let name_p = name.clone();
                match client.cloud_upload(path, move |sent, total| {
                    let pct = if total > 0 {
                        (sent as f64 / total as f64 * 100.0).min(100.0) as u32
                    } else {
                        0
                    };
                    let _ = tx_p.send(WorkerMsg::CloudUploadProgress {
                        status: format!("上传 ({}/{total_files}) {name_p} {pct}%", i + 1),
                    });
                }) {
                    Ok(_) => uploaded += 1,
                    Err(e) => {
                        failed += 1;
                        last_error = Some(e.to_string());
                    }
                }
            }
            let _ = tx.send(WorkerMsg::CloudUploadDone {
                uploaded,
                failed,
                last_error,
            });
        });
    }

    pub fn start_recognize(&mut self) {
        self.stop_recognize();
        self.recognize_gen += 1;
        let gen_id = self.recognize_gen;
        let cancel = std::sync::Arc::new(std::sync::atomic::AtomicBool::new(false));
        self.recognize_cancel = Some(cancel.clone());
        self.recognize_active = true;
        self.recognize_secs = 0.0;
        self.recognize_level = 0.0;
        self.recognize_results.clear();
        self.recognize_status = if self.recognize_mic {
            "正在通过麦克风聆听…".into()
        } else {
            "正在聆听系统正在播放的音频…".into()
        };
        let source = if self.recognize_mic {
            CaptureSource::Microphone
        } else {
            CaptureSource::System
        };
        let tx = self.tx.clone();
        thread::spawn(move || {
            let cap = match LiveCapture::start(source) {
                Ok(c) => c,
                Err(e) => {
                    let _ = tx.send(WorkerMsg::RecognizeDone {
                        gen_id,
                        results: Vec::new(),
                        error: Some(e.to_string()),
                    });
                    return;
                }
            };
            let asks = [6.0f32, 9.0, 12.0, 15.0];
            let mut next_ask = 0usize;
            let opened = Instant::now();
            loop {
                if cancel.load(std::sync::atomic::Ordering::Acquire) {
                    return;
                }
                if cap.failed.load(std::sync::atomic::Ordering::Acquire) {
                    let _ = tx.send(WorkerMsg::RecognizeDone {
                        gen_id,
                        results: Vec::new(),
                        error: Some("音频采集设备已中断".into()),
                    });
                    return;
                }
                let (secs, level) = cap.stats();
                let _ = tx.send(WorkerMsg::RecognizeProgress {
                    gen_id,
                    secs,
                    level,
                });
                if secs < 0.05 && opened.elapsed() > Duration::from_secs(8) {
                    let _ = tx.send(WorkerMsg::RecognizeDone {
                        gen_id,
                        results: Vec::new(),
                        error: Some("未检测到声音，请检查音源或音量".into()),
                    });
                    return;
                }
                if next_ask < asks.len() && secs >= asks[next_ask] {
                    let is_last = next_ask + 1 == asks.len();
                    next_ask += 1;
                    let (pcm, rate, _) = cap.snapshot();
                    match cloudy_netease::recognize::recognize_pcm(&pcm, rate) {
                        Ok(results) if !results.is_empty() || is_last => {
                            let _ = tx.send(WorkerMsg::RecognizeDone {
                                gen_id,
                                results,
                                error: None,
                            });
                            return;
                        }
                        Ok(_) => {}
                        Err(e) if is_last => {
                            let _ = tx.send(WorkerMsg::RecognizeDone {
                                gen_id,
                                results: Vec::new(),
                                error: Some(e.to_string()),
                            });
                            return;
                        }
                        Err(_) => {}
                    }
                }
                thread::sleep(Duration::from_millis(60));
            }
        });
    }

    pub fn stop_recognize(&mut self) {
        if let Some(flag) = self.recognize_cancel.take() {
            flag.store(true, std::sync::atomic::Ordering::Release);
        }
        self.recognize_active = false;
    }

    pub fn stop_captions(&mut self) {
        if let Some(flag) = self.captions_cancel.take() {
            flag.store(true, std::sync::atomic::Ordering::Release);
        }
        self.captions_active = false;
        self.captions_segments.clear();
    }

    pub fn toggle_captions(&mut self) {
        if self.captions_active {
            self.stop_captions();
            self.say("已关闭本地语音字幕");
            return;
        }
        let Some(audio_path) = self.player.queue().current().cloned() else {
            self.say("请先播放一首音频或播客节目");
            return;
        };
        if !audio_path.exists() {
            self.say("音频尚在缓存中，请稍候再试");
            return;
        }
        match speech::check_availability(&self.dirs.data) {
            speech::SpeechAvailability::Missing {
                expected_dir,
                reason,
            } => {
                self.say(format!(
                    "{reason}（目录：{}）",
                    expected_dir.to_string_lossy()
                ));
                return;
            }
            speech::SpeechAvailability::Ready { .. } => {}
        }
        let gen_id = self.load_gen;
        let cancel = std::sync::Arc::new(std::sync::atomic::AtomicBool::new(false));
        self.captions_cancel = Some(cancel.clone());
        self.captions_active = true;
        self.captions_segments.clear();
        self.say("正在本地转写实时字幕（Qwen3-ASR）…");
        let data_root = self.dirs.data.clone();
        let tx = self.tx.clone();
        thread::spawn(move || match speech::Recognizer::open(&data_root) {
            Ok(mut rec) => {
                let res = rec.transcribe_file(
                    &audio_path,
                    || !cancel.load(std::sync::atomic::Ordering::Acquire),
                    |segment| {
                        let _ = tx.send(WorkerMsg::CaptionSegment { gen_id, segment });
                    },
                );
                let _ = tx.send(WorkerMsg::CaptionStatus {
                    gen_id,
                    done: true,
                    error: res.err().map(|e| e.to_string()),
                });
            }
            Err(e) => {
                let _ = tx.send(WorkerMsg::CaptionStatus {
                    gen_id,
                    done: true,
                    error: Some(e.to_string()),
                });
            }
        });
    }

    pub fn tick(&mut self, dt: f32) -> Result<bool> {
        let before = self.player.state();
        self.player.update();
        if before != State::Failed
            && let Some(e) = self.player.error()
        {
            self.say(format!("播放错误：{e}"));
        }
        let mut changed = false;
        if self.player.take_transitioned() {
            self.handle_automix_transition();
            changed = true;
        }
        let now_state = self.player.state();
        changed |= before != now_state || now_state == State::Playing;

        if self.settings.automix
            && now_state == State::Playing
            && !self.offline
            && self.automix_planned_gen != self.load_gen
            && let Some(dur) = self.duration()
            && dur >= Duration::from_secs(15)
            && dur.saturating_sub(self.position()) <= Duration::from_secs(28)
        {
            self.maybe_plan_automix();
        }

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
            if self.queue.ended() {
                self.load_current_track();
            }
            changed = true;
        }
        self.keep_session(dt, self.player.state());
        self.last_track_state = self.player.state();

        // Enable real-time FFT only when Now Playing is visible & playing
        let need_fft =
            self.now_playing && now_state == State::Playing && !self.settings.power_saver;
        self.player.set_analyzing(need_fft);
        if need_fft {
            self.analysis = self.player.analysis();
        }

        // Drain worker messages
        while let Ok(msg) = self.rx.try_recv().or_else(|_| self.account_rx.try_recv()) {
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
                    if let Some(tr) = self.queue.current_mut() {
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
                    stream,
                    quality_label,
                    gain_db,
                    peak,
                } if gen_id == self.load_gen => {
                    self.loading_online = false;
                    self.quality_badge = quality_label.clone();
                    self.current_gain = (gain_db, peak);
                    if let Some(tr) = self.queue.current_mut() {
                        tr.quality_label = quality_label;
                    }
                    self.player
                        .set_replay_gain(gain_db, peak, self.settings.normalize_loudness);
                    let offset = self.seek_after_load.take().unwrap_or_default();
                    if let Some(source) = stream {
                        self.player.play_stream(source, offset, self.pause_on_load);
                    } else {
                        self.player
                            .play_at(vec![audio_path], 0, offset, self.pause_on_load);
                    }
                }
                WorkerMsg::OnlineLyrics { gen_id, timeline } if gen_id == self.load_gen => {
                    self.lyrics = timeline;
                    self.lyrics_loaded = true;
                    self.reset_lyric_springs();
                    self.request_words();
                }
                WorkerMsg::MoreWords { request, timeline }
                    if request.strong_count() > 0 && self.settings.more_words =>
                {
                    self.words_request = None;
                    self.original_lyrics = Some(std::mem::replace(&mut self.lyrics, timeline));
                    self.reset_lyric_springs();
                }
                WorkerMsg::OnlineArtwork {
                    gen_id,
                    cover_pixels,
                    palette,
                } if gen_id == self.load_gen => {
                    self.cover_pixels = cover_pixels;
                    self.cover_palette = palette;
                    self.cover_key = if self.cover_pixels.is_empty() {
                        0
                    } else {
                        self.load_gen.saturating_mul(2654435761) | 1
                    };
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
                } if self
                    .active_download
                    .as_ref()
                    .is_some_and(|(id, _)| *id == job_id) =>
                {
                    self.downloads
                        .set_status(job_id, DownloadStatus::Running { done, total });
                }
                WorkerMsg::DownloadFinished { job_id, result }
                    if self
                        .active_download
                        .as_ref()
                        .is_some_and(|(id, _)| *id == job_id) =>
                {
                    self.active_download = None;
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
                WorkerMsg::QrFailed { generation }
                    if generation == self.qr_generation && self.modal == Modal::Login =>
                {
                    self.qr_status = "二维码获取失败，请点击刷新".into();
                }
                WorkerMsg::QrReady {
                    generation,
                    key,
                    side,
                    bits,
                } if generation == self.qr_generation && self.modal == Modal::Login => {
                    self.qr_key = Some(key);
                    self.qr_matrix = Some((side, bits));
                    self.qr_status = "请使用网易云音乐 App 扫码登录".into();
                    self.qr_last_poll = Instant::now();
                }
                WorkerMsg::QrPolled {
                    generation,
                    key,
                    status,
                } if self.modal == Modal::Login
                    && generation == self.qr_generation
                    && self.qr_key.as_deref() == Some(&key) =>
                {
                    self.polling = false;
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
                            let Some(client) = self.login_client.take() else {
                                continue;
                            };
                            if let Err(e) = self.netease.accept_login(&client) {
                                self.qr_key = None;
                                self.qr_status = e.to_string();
                                continue;
                            }
                            self.reset_account();
                            self.qr_status = "登录成功".into();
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
                WorkerMsg::AutoMixPlanned {
                    gen_id,
                    next_path,
                    plan,
                } if gen_id == self.load_gen && self.settings.automix => {
                    self.automix_badge = Some(format!(
                        "{} {:.1}s",
                        plan.style.label(),
                        plan.overlap.as_secs_f32()
                    ));
                    self.player.stage_next(next_path, plan);
                }
                WorkerMsg::CloudUploadProgress { status } => {
                    self.cloud_upload_status = Some(status);
                }
                WorkerMsg::CloudUploadDone {
                    uploaded,
                    failed,
                    last_error,
                } => {
                    self.cloud_upload_status = None;
                    if failed == 0 {
                        self.say(format!("已成功上传 {uploaded} 首歌曲到云盘"));
                    } else if let Some(err) = last_error {
                        self.say(format!(
                            "云盘上传：成功 {uploaded} 首，失败 {failed} 首（{err}）"
                        ));
                    } else {
                        self.say(format!("云盘上传：成功 {uploaded} 首，失败 {failed} 首"));
                    }
                    if uploaded > 0 {
                        self.fetch_cloud();
                    }
                }
                WorkerMsg::RecognizeProgress {
                    gen_id,
                    secs,
                    level,
                } if gen_id == self.recognize_gen && self.recognize_active => {
                    self.recognize_secs = secs;
                    self.recognize_level = level;
                    self.recognize_status = format!("正在聆听… {secs:.1}s");
                }
                WorkerMsg::RecognizeDone {
                    gen_id,
                    results,
                    error,
                } if gen_id == self.recognize_gen => {
                    self.recognize_active = false;
                    self.recognize_cancel = None;
                    self.recognize_level = 0.0;
                    if let Some(err) = error {
                        self.recognize_status = err;
                    } else if results.is_empty() {
                        self.recognize_status = "未识别出匹配歌曲，可换个片段再试".into();
                    } else {
                        self.recognize_status = format!("识别到 {} 首候选歌曲", results.len());
                        self.recognize_results = results;
                    }
                }
                WorkerMsg::CaptionSegment { gen_id, segment }
                    if gen_id == self.load_gen && self.captions_active =>
                {
                    self.captions_segments.push(segment);
                    self.lyrics = speech::segments_to_timeline(&self.captions_segments);
                    self.lyrics_loaded = true;
                }
                WorkerMsg::CaptionStatus {
                    gen_id,
                    done,
                    error,
                } if gen_id == self.load_gen => {
                    if let Some(err) = error {
                        self.captions_active = false;
                        self.say(format!("本地字幕失败：{err}"));
                    } else if done {
                        self.say(format!(
                            "本地字幕生成完成（共 {} 句）",
                            self.captions_segments.len()
                        ));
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

    #[allow(dead_code)]
    pub fn apply_media_command(&mut self, cmd: crate::media::MediaCommand) {
        use crate::media::MediaCommand;
        match cmd {
            MediaCommand::Play => {
                if !self.wants_playback() {
                    self.activate(Action::Play);
                }
            }
            MediaCommand::Pause => {
                if self.wants_playback() {
                    self.activate(Action::Play);
                }
            }
            MediaCommand::PlayPause => self.activate(Action::Play),
            MediaCommand::Stop => self.player.stop(),
            MediaCommand::Next => self.activate(Action::Next),
            MediaCommand::Previous => self.activate(Action::Previous),
            MediaCommand::Seek(pos) => self.seek_to(pos),
            MediaCommand::SeekOffset(us) => {
                let cur = self.position().as_micros() as i128;
                let next = (cur + i128::from(us)).max(0) as u64;
                let clamped = self.duration().map_or(Duration::from_micros(next), |d| {
                    Duration::from_micros(next).min(d)
                });
                self.seek_to(clamped);
            }
            MediaCommand::SetVolume(v) => self.set_volume(v),
            MediaCommand::SetLoopMode(mode) => {
                self.queue.set_mode(mode);
                self.player.set_mode(mode);
                self.save_session();
            }
            MediaCommand::ToggleLike => self.activate(Action::ToggleLikeCurrent),
            MediaCommand::Raise => self.request_raise = true,
            MediaCommand::Quit => self.request_quit = true,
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
                if self.modal == modal && !matches!(modal, Modal::Settings(_)) {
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
            Action::CloseModal | Action::ModalBackdrop => {
                if self.modal == Modal::Recognize {
                    self.stop_recognize();
                }
                self.modal = Modal::None;
            }
            Action::ModalBody => {}
            Action::Previous => self.step_track(true),
            Action::Next => self.step_track(false),
            Action::Play if self.loading_online => {
                self.pause_on_load = !self.pause_on_load;
            }
            Action::Play => {
                if self.current_track().is_none() && !self.local_lib.tracks.is_empty() {
                    let tracks: Vec<_> =
                        self.local_lib.tracks.iter().map(|t| t.to_saved()).collect();
                    self.start_queue(tracks, 0);
                } else if matches!(self.player.state(), State::Idle | State::Failed)
                    && self.current_track().is_some()
                {
                    // A failed progressive source cannot be replayed. Resolve a fresh one at the last audible frame.
                    self.load_at(self.position(), false);
                } else {
                    self.player.pause(self.wants_playback());
                }
            }
            Action::Mode => {
                let mode = match self.queue.mode() {
                    Mode::Order => Mode::Loop,
                    Mode::Loop => Mode::One,
                    Mode::One => Mode::Shuffle,
                    Mode::Shuffle => Mode::Order,
                };
                // The decoder sees only one resolved file. The unified queue owns repetition.
                self.queue.set_mode(mode);
                self.save_session();
                let label = match mode {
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
                    self.seek_to(pos);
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
                    self.seek_to(Duration::from_nanos(line.start.max(0) as u64));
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
            Action::ToggleMoreWords => {
                self.settings.more_words = !self.settings.more_words;
                if !self.settings.more_words
                    && let Some(base) = self.original_lyrics.take()
                {
                    self.lyrics = base;
                    self.reset_lyric_springs();
                }
                self.request_words();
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
                if self.queue.jump(idx) {
                    self.load_current_track();
                }
            }
            Action::RemoveQueueIndex(idx) => {
                if self.queue.remove(idx) {
                    self.save_session();
                }
            }
            Action::ClearQueue => {
                // Drop delayed audio, cover and lyric replies together with their track.
                self.load_gen += 1;
                self.audio_request = None;
                self.words_request = None;
                self.original_lyrics = None;
                self.seek_after_load = None;
                self.drag_progress = None;
                self.lyrics = Timeline::default();
                self.lyrics_loaded = true;
                self.reset_lyric_springs();
                self.cover_key = 0;
                self.cover_pixels.clear();
                self.cover_palette = CoverPalette::default();
                self.quality_badge.clear();
                self.loading_online = false;
                let mode = self.queue.mode();
                self.queue = Queue::new(vec![]);
                self.queue.set_mode(mode);
                self.player.stop();
                if !self.offline {
                    self.save_session();
                }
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
            Action::UploadCloudFiles => self.request_upload_cloud = true,
            Action::StartRecognize => self.start_recognize(),
            Action::StopRecognize => {
                self.stop_recognize();
                self.recognize_status = "已停止识曲".into();
            }
            Action::SetRecognizeMic(mic) => {
                if self.recognize_mic != mic {
                    self.recognize_mic = mic;
                    if self.recognize_active {
                        self.start_recognize();
                    }
                }
            }
            Action::PlayRecognized(idx) => {
                if let Some(rec) = self.recognize_results.get(idx).cloned() {
                    let saved = rec.track.to_saved(self.settings.quality.label());
                    self.stop_recognize();
                    self.modal = Modal::None;
                    self.start_queue(vec![saved], 0);
                    if let Some(start) = rec.start {
                        self.seek_to(start);
                    }
                    self.now_playing = true;
                }
            }
            Action::ToggleCaptions => self.toggle_captions(),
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
                    let tx = self.account_tx.clone();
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
                if let Some(item) = self.downloads.items.get(idx)
                    && self
                        .active_download
                        .as_ref()
                        .is_some_and(|(id, _)| *id == item.job_id)
                {
                    self.active_download = None;
                }
                self.downloads.remove(idx);
                let _ = self.downloads.save(&self.dirs);
                self.pump_downloads();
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
            Action::ToggleAutoMix => {
                self.settings.automix = !self.settings.automix;
                if !self.settings.automix {
                    self.player.cancel_next();
                    self.automix_badge = None;
                } else {
                    self.automix_planned_gen = 0;
                }
                let _ = self.settings.save(&self.dirs);
                self.say(if self.settings.automix {
                    "已开启智能转场 (AutoMix)"
                } else {
                    "已关闭智能转场"
                });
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
            Action::ToggleTaskbarProgress => {
                self.settings.taskbar_progress = !self.settings.taskbar_progress;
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
                if let Err(err) = self.netease.logout() {
                    self.say(format!("无法清除本机登录信息：{err}"));
                    return;
                }
                self.netease = self.netease.pending_login();
                self.reset_account();
                self.say("已退出登录");
            }
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::path::Path;

    // Removing a running job cancels its transfer and late replies cannot complete a requeued copy.
    #[test]
    fn cancel_active_download() -> Result<()> {
        let root = std::env::temp_dir().join(format!("cloudy-cancel-{}", fastrand::u64(..)));
        let dirs = AppDirs::from_root(&root);
        let (player, _) = Player::offline(48000)?;
        let mut m = Model::new(dirs.clone(), player, vec![], None, true, Duration::ZERO);
        let song = SavedTrack {
            id: 15,
            ..Default::default()
        };
        let job_id = m.downloads.enqueue(song.clone()).unwrap();
        m.downloads
            .set_status(job_id, DownloadStatus::Running { done: 1, total: 20 });
        let token = std::sync::Arc::new(());
        let request = std::sync::Arc::downgrade(&token);
        m.active_download = Some((job_id, token));
        m.activate(Action::RemoveDownload(0));
        assert!(request.upgrade().is_none());
        assert!(DownloadQueue::load(&dirs).items.is_empty());
        let next_id = m.downloads.enqueue(song).unwrap();
        m.active_download = Some((next_id, std::sync::Arc::new(())));
        m.tx.send(WorkerMsg::DownloadProgress {
            job_id,
            done: 19,
            total: 20,
        })?;
        m.tx.send(WorkerMsg::DownloadFinished {
            job_id,
            result: Ok(("old.mp3".into(), "HQ".into())),
        })?;
        m.tick(0.)?;
        assert_eq!(m.active_download.as_ref().unwrap().0, next_id);
        assert_eq!(m.downloads.items.len(), 1);
        assert_eq!(m.downloads.items[0].status, DownloadStatus::Pending);
        assert!(m.toast.is_none());
        drop(m);
        std::fs::remove_dir_all(root)?;
        Ok(())
    }

    // After logout neither queued replies nor requests completing later may restore personal data.
    #[test]
    fn logout_discards_previous_account() -> Result<()> {
        let root = std::env::temp_dir().join(format!("cloudy-switch-{}", fastrand::u64(..)));
        let dirs = AppDirs::from_root(&root);
        let (player, _) = Player::offline(48000)?;
        let mut m = Model::new(dirs, player, vec![], None, true, Duration::ZERO);
        m.profile = Some(Profile::default());
        m.page = Page::Cloud;
        m.liked_ids.insert(17);
        m.cloud_loading = true;
        m.search_query = "previous".into();
        let old = m.account_tx.clone();
        old.send(WorkerMsg::AccountLoaded {
            profile: Some(Profile::default()),
            made: vec![],
            saved: vec![],
            liked: vec![42],
        })?;
        m.activate(Action::Logout);
        assert!(
            old.send(WorkerMsg::CloudLoaded {
                drive: Some(CloudDrive::default()),
                error: None
            })
            .is_err()
        );
        m.tick(0.)?;
        assert!(m.profile.is_none() && m.liked_ids.is_empty() && m.search_query.is_empty());
        assert!(!m.cloud_loading && m.cloud_drive.is_none());
        assert_eq!(m.page, Page::Discovery);
        m.account_tx.send(WorkerMsg::AccountLoaded {
            profile: Some(Profile::default()),
            made: vec![],
            saved: vec![],
            liked: vec![93],
        })?;
        m.tick(0.)?;
        assert_eq!(m.liked_ids, HashSet::from([93]));
        drop(m);
        std::fs::remove_dir_all(root)?;
        Ok(())
    }

    // A delayed QR response after refresh or dismissal must never replace the visible code or confirm login.
    #[test]
    fn refresh_rejects_old_qr() -> Result<()> {
        let root = std::env::temp_dir().join(format!("cloudy-qr-{}", fastrand::u64(..)));
        let dirs = AppDirs::from_root(&root);
        let (player, _) = Player::offline(48000)?;
        let mut m = Model::new(dirs, player, vec![], None, true, Duration::ZERO);
        m.activate(Action::OpenModal(Modal::Login));
        let (first, _) = m.prepare_qr();
        let (second, _) = m.prepare_qr();
        for (generation, key) in [(second, "current"), (first, "stale")] {
            m.account_tx.send(WorkerMsg::QrReady {
                generation,
                key: key.into(),
                side: 1,
                bits: vec![true],
            })?;
        }
        m.account_tx.send(WorkerMsg::QrPolled {
            generation: first,
            key: "current".into(),
            status: QrStatus::Confirmed,
        })?;
        m.tick(0.)?;
        assert_eq!(m.qr_key.as_deref(), Some("current"));
        assert!(m.login_client.is_some());
        m.activate(Action::CloseModal);
        m.account_tx.send(WorkerMsg::QrPolled {
            generation: second,
            key: "current".into(),
            status: QrStatus::Confirmed,
        })?;
        m.tick(0.)?;
        assert_eq!(m.modal, Modal::None);
        assert!(!m.dirs.auth_path().exists());
        drop(m);
        std::fs::remove_dir_all(root)?;
        Ok(())
    }

    // Late audio, lyrics and a supplementary transcript cannot resurrect a cleared queue.
    #[test]
    fn clear_drops_inflight_replies() -> Result<()> {
        let dirs = AppDirs::from_root(
            std::env::temp_dir().join(format!("cloudy-rs-clear-{}", std::process::id())),
        );
        let (player, _) = Player::offline(48000)?;
        let mut m = Model::new(
            dirs,
            player,
            vec![],
            Some(MotionLevel::Off),
            true,
            Duration::ZERO,
        );
        let gen_id = m.load_gen;
        let request = std::sync::Arc::downgrade(m.words_request.insert(std::sync::Arc::new(())));
        m.tx.send(WorkerMsg::OnlineTrackReady {
            gen_id,
            audio_path: "expired.mp3".into(),
            stream: None,
            quality_label: "HQ".into(),
            gain_db: 0.,
            peak: 0.,
        })?;
        m.tx.send(WorkerMsg::OnlineLyrics {
            gen_id,
            timeline: Timeline::from_text("[00:00]old"),
        })?;
        m.tx.send(WorkerMsg::MoreWords {
            request,
            timeline: Timeline::from_text("[0,10](0,10,0)old"),
        })?;
        m.activate(Action::ClearQueue);
        m.tick(0.)?;
        assert_eq!(m.player.state(), State::Idle);
        assert!(m.lyrics.0.is_empty() && m.quality_badge.is_empty());
        Ok(())
    }

    // A row partly behind the fixed header can only be clicked inside the scrolled viewport.
    #[test]
    fn scroll_clips_input() {
        use crate::canvas::rect;
        let mut hits = HitMap::default();
        hits.push(rect(0., 0., 200., 200.), Action::ModalBody);
        hits.push(rect(0., 0., 200., 48.), Action::ToggleTrans);
        hits.push(rect(0., 48., 200., 48.), Action::ToggleMoreWords);
        hits.clip_since(1, rect(0., 70., 200., 100.));
        assert_eq!(hits.hit(20., 12.).unwrap().0, Action::ModalBody);
        assert_eq!(hits.hit(20., 60.).unwrap().0, Action::ModalBody);
        assert_eq!(hits.hit(20., 75.).unwrap().0, Action::ToggleMoreWords);
    }

    // A drag previews position without seeking until release, including while paused, and lyric click seeks.
    #[test]
    fn seek_on_release_and_lyric_click() -> Result<()> {
        let root = std::env::temp_dir().join(format!("cloudy-rs-model-{}", std::process::id()));
        let dirs = AppDirs::from_root(&root);
        let (player, _out) = Player::offline(48000)?;
        let path =
            Path::new(env!("CARGO_MANIFEST_DIR")).join("../../tests/fixtures/player/seek.flac");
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
