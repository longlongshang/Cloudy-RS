//! Linux MPRIS2 (`org.mpris.MediaPlayer2.cloudy_rs`) over pure-Rust `zbus`:
//! exposes Now Playing metadata, cover artwork (`mpris:artUrl`), playback status,
//! timeline seeking, loop/shuffle, volume, and media control callbacks to GNOME Shell,
//! KDE Plasma, Waybar, Hyprland, and `playerctl`.
use crate::{
    art::SIDE,
    media::{MediaCommand, MediaSnapshot},
};
use cloudy_playback::queue::Mode;
use std::{
    collections::HashMap,
    path::PathBuf,
    sync::{
        Arc, Mutex,
        mpsc::{self, Receiver, Sender},
    },
    thread,
    time::{Duration, Instant},
};
use zbus::{
    blocking::connection::Builder,
    interface,
    object_server::SignalEmitter,
    zvariant::{ObjectPath, OwnedValue, Value},
};

struct MprisState {
    snap: MediaSnapshot,
    art_url: String,
    last_pos_at: Instant,
}

impl Default for MprisState {
    fn default() -> Self {
        Self {
            snap: MediaSnapshot {
                has_track: false,
                track_id: 0,
                title: String::new(),
                artist: String::new(),
                album: String::new(),
                cover_key: 0,
                duration: Duration::ZERO,
                position: Duration::ZERO,
                playing: false,
                paused: false,
                loading: false,
                liked: false,
                can_like: false,
                volume: 0.5,
                mode: Mode::Order,
                taskbar_progress: true,
            },
            art_url: String::new(),
            last_pos_at: Instant::now(),
        }
    }
}

struct RootInterface {
    cmd_tx: Sender<MediaCommand>,
}

#[interface(name = "org.mpris.MediaPlayer2")]
impl RootInterface {
    fn raise(&self) {
        let _ = self.cmd_tx.send(MediaCommand::Raise);
    }

    fn quit(&self) {
        let _ = self.cmd_tx.send(MediaCommand::Quit);
    }

    #[zbus(property)]
    fn can_quit(&self) -> bool {
        true
    }

    #[zbus(property)]
    fn can_raise(&self) -> bool {
        true
    }

    #[zbus(property)]
    fn has_track_list(&self) -> bool {
        false
    }

    #[zbus(property)]
    fn identity(&self) -> &'static str {
        "Cloudy-RS"
    }

    #[zbus(property)]
    fn desktop_entry(&self) -> &'static str {
        "cloudy-rs"
    }

    #[zbus(property)]
    fn supported_uri_schemes(&self) -> Vec<String> {
        vec!["file".into()]
    }

    #[zbus(property)]
    fn supported_mime_types(&self) -> Vec<String> {
        vec![
            "audio/mpeg".into(),
            "audio/flac".into(),
            "audio/mp4".into(),
            "audio/ogg".into(),
            "audio/wav".into(),
        ]
    }
}

struct PlayerInterface {
    state: Arc<Mutex<MprisState>>,
    cmd_tx: Sender<MediaCommand>,
}

#[interface(name = "org.mpris.MediaPlayer2.Player")]
impl PlayerInterface {
    fn next(&self) {
        let _ = self.cmd_tx.send(MediaCommand::Next);
    }

    fn previous(&self) {
        let _ = self.cmd_tx.send(MediaCommand::Previous);
    }

    fn pause(&self) {
        let _ = self.cmd_tx.send(MediaCommand::Pause);
    }

    fn play_pause(&self) {
        let _ = self.cmd_tx.send(MediaCommand::PlayPause);
    }

    fn stop(&self) {
        let _ = self.cmd_tx.send(MediaCommand::Stop);
    }

    fn play(&self) {
        let _ = self.cmd_tx.send(MediaCommand::Play);
    }

    fn seek(&self, offset: i64) {
        let _ = self.cmd_tx.send(MediaCommand::SeekOffset(offset));
    }

    fn set_position(&self, _track_id: ObjectPath<'_>, position: i64) {
        if position >= 0 {
            let _ = self
                .cmd_tx
                .send(MediaCommand::Seek(Duration::from_micros(position as u64)));
        }
    }

    #[zbus(property)]
    fn playback_status(&self) -> &'static str {
        let st = self.state.lock().unwrap_or_else(|e| e.into_inner());
        if !st.snap.has_track {
            "Stopped"
        } else if st.snap.playing {
            "Playing"
        } else {
            "Paused"
        }
    }

    #[zbus(property)]
    fn loop_status(&self) -> &'static str {
        let st = self.state.lock().unwrap_or_else(|e| e.into_inner());
        match st.snap.mode {
            Mode::One => "Track",
            Mode::Loop => "Playlist",
            Mode::Order | Mode::Shuffle => "None",
        }
    }

    #[zbus(property)]
    fn set_loop_status(&self, status: &str) {
        let mode = match status {
            "Track" => Mode::One,
            "Playlist" => Mode::Loop,
            _ => Mode::Order,
        };
        let _ = self.cmd_tx.send(MediaCommand::SetLoopMode(mode));
    }

    #[zbus(property)]
    fn shuffle(&self) -> bool {
        let st = self.state.lock().unwrap_or_else(|e| e.into_inner());
        st.snap.mode == Mode::Shuffle
    }

    #[zbus(property)]
    fn set_shuffle(&self, on: bool) {
        let _ = self.cmd_tx.send(MediaCommand::SetLoopMode(if on {
            Mode::Shuffle
        } else {
            Mode::Order
        }));
    }

    #[zbus(property)]
    fn rate(&self) -> f64 {
        1.0
    }

    #[zbus(property)]
    fn minimum_rate(&self) -> f64 {
        0.5
    }

    #[zbus(property)]
    fn maximum_rate(&self) -> f64 {
        2.0
    }

    #[zbus(property)]
    fn volume(&self) -> f64 {
        let st = self.state.lock().unwrap_or_else(|e| e.into_inner());
        f64::from(st.snap.volume)
    }

    #[zbus(property)]
    fn set_volume(&self, v: f64) {
        let _ = self
            .cmd_tx
            .send(MediaCommand::SetVolume((v as f32).clamp(0.0, 1.0)));
    }

    #[zbus(property)]
    fn position(&self) -> i64 {
        let st = self.state.lock().unwrap_or_else(|e| e.into_inner());
        let mut pos = st.snap.position;
        if st.snap.playing {
            pos = pos.saturating_add(st.last_pos_at.elapsed());
        }
        if !st.snap.duration.is_zero() {
            pos = pos.min(st.snap.duration);
        }
        pos.as_micros().min(i64::MAX as u128) as i64
    }

    #[zbus(property)]
    fn metadata(&self) -> HashMap<String, OwnedValue> {
        let st = self.state.lock().unwrap_or_else(|e| e.into_inner());
        let mut map = HashMap::new();
        if !st.snap.has_track {
            return map;
        }
        let id_path = format!(
            "/org/mpris/MediaPlayer2/cloudy_rs/track/{}",
            st.snap.track_id.unsigned_abs()
        );
        if let Ok(op) = ObjectPath::try_from(id_path.as_str())
            && let Ok(v) = OwnedValue::try_from(Value::from(op))
        {
            map.insert("mpris:trackid".into(), v);
        }
        let len_us = st.snap.duration.as_micros().min(i64::MAX as u128) as i64;
        if let Ok(v) = OwnedValue::try_from(Value::from(len_us)) {
            map.insert("mpris:length".into(), v);
        }
        if let Ok(v) = OwnedValue::try_from(Value::from(st.snap.title.as_str())) {
            map.insert("xesam:title".into(), v);
        }
        if !st.snap.artist.is_empty()
            && let Ok(v) = OwnedValue::try_from(Value::from(vec![st.snap.artist.clone()]))
        {
            map.insert("xesam:artist".into(), v);
        }
        if !st.snap.album.is_empty()
            && let Ok(v) = OwnedValue::try_from(Value::from(st.snap.album.as_str()))
        {
            map.insert("xesam:album".into(), v);
        }
        if !st.art_url.is_empty()
            && let Ok(v) = OwnedValue::try_from(Value::from(st.art_url.as_str()))
        {
            map.insert("mpris:artUrl".into(), v);
        }
        map
    }

    #[zbus(property)]
    fn can_go_next(&self) -> bool {
        true
    }

    #[zbus(property)]
    fn can_go_previous(&self) -> bool {
        true
    }

    #[zbus(property)]
    fn can_play(&self) -> bool {
        true
    }

    #[zbus(property)]
    fn can_pause(&self) -> bool {
        true
    }

    #[zbus(property)]
    fn can_seek(&self) -> bool {
        true
    }

    #[zbus(property)]
    fn can_control(&self) -> bool {
        true
    }

    #[zbus(signal)]
    async fn seeked(emitter: &SignalEmitter<'_>, position: i64) -> zbus::Result<()>;
}

enum UpdateMsg {
    Sync {
        snap: MediaSnapshot,
        cover_rgba: Option<Vec<u8>>,
        seeked_us: Option<i64>,
    },
}

#[derive(Default, PartialEq, Eq)]
struct SyncSig {
    has_track: bool,
    track_id: i64,
    title: String,
    artist: String,
    cover_key: u64,
    playing: bool,
    mode: Mode,
    vol_q: u16,
}

fn block_on<F: std::future::Future>(fut: F) -> F::Output {
    use std::{
        pin::pin,
        task::{Context, Poll, Wake, Waker},
    };
    struct ThreadWake(thread::Thread);
    impl Wake for ThreadWake {
        fn wake(self: Arc<Self>) {
            self.0.unpark();
        }
        fn wake_by_ref(self: &Arc<Self>) {
            self.0.unpark();
        }
    }
    let waker = Waker::from(Arc::new(ThreadWake(thread::current())));
    let mut cx = Context::from_waker(&waker);
    let mut fut = pin!(fut);
    loop {
        match fut.as_mut().poll(&mut cx) {
            Poll::Ready(out) => return out,
            Poll::Pending => thread::park(),
        }
    }
}

pub struct LinuxMedia {
    cmd_rx: Receiver<MediaCommand>,
    upd_tx: Sender<UpdateMsg>,
    last_sig: SyncSig,
    last_cover_key: u64,
    last_pos: Duration,
    last_pos_at: Instant,
}

impl LinuxMedia {
    pub fn new() -> Self {
        let (cmd_tx, cmd_rx) = mpsc::channel();
        let (upd_tx, upd_rx) = mpsc::channel::<UpdateMsg>();
        let shared = Arc::new(Mutex::new(MprisState::default()));

        let state_bg = shared.clone();
        thread::spawn(move || {
            let Ok(conn) = Builder::session()
                .and_then(|b| b.name("org.mpris.MediaPlayer2.cloudy_rs"))
                .and_then(|b| {
                    b.serve_at(
                        "/org/mpris/MediaPlayer2",
                        RootInterface {
                            cmd_tx: cmd_tx.clone(),
                        },
                    )
                })
                .and_then(|b| {
                    b.serve_at(
                        "/org/mpris/MediaPlayer2",
                        PlayerInterface {
                            state: state_bg.clone(),
                            cmd_tx,
                        },
                    )
                })
                .and_then(Builder::build)
            else {
                return;
            };

            let art_path: PathBuf = std::env::temp_dir().join("cloudy-rs-mpris-cover.png");
            while let Ok(UpdateMsg::Sync {
                snap,
                cover_rgba,
                seeked_us,
            }) = upd_rx.recv()
            {
                let mut art_url_update = None;
                if let Some(rgba) = cover_rgba {
                    if let Some(img) = image::RgbaImage::from_raw(SIDE, SIDE, rgba)
                        && img.save(&art_path).is_ok()
                    {
                        art_url_update = Some(format!("file://{}", art_path.display()));
                    }
                } else if snap.cover_key == 0 {
                    art_url_update = Some(String::new());
                }

                let (meta_changed, status_changed, mode_changed, vol_changed) = {
                    let mut st = state_bg.lock().unwrap_or_else(|e| e.into_inner());
                    let prev = st.snap.clone();
                    let mc = prev.track_id != snap.track_id
                        || prev.title != snap.title
                        || prev.artist != snap.artist
                        || prev.cover_key != snap.cover_key;
                    let sc = prev.has_track != snap.has_track || prev.playing != snap.playing;
                    let modc = prev.mode != snap.mode;
                    let vc = (prev.volume - snap.volume).abs() > 0.01;
                    st.snap = snap;
                    st.last_pos_at = Instant::now();
                    if let Some(url) = art_url_update {
                        st.art_url = url;
                    }
                    (mc, sc, modc, vc)
                };

                if let Ok(iface) = conn
                    .object_server()
                    .interface::<_, PlayerInterface>("/org/mpris/MediaPlayer2")
                {
                    let emitter = iface.signal_emitter();
                    let guard = iface.get();
                    block_on(async {
                        if status_changed {
                            let _ = guard.playback_status_changed(emitter).await;
                        }
                        if meta_changed {
                            let _ = guard.metadata_changed(emitter).await;
                        }
                        if mode_changed {
                            let _ = guard.loop_status_changed(emitter).await;
                            let _ = guard.shuffle_changed(emitter).await;
                        }
                        if vol_changed {
                            let _ = guard.volume_changed(emitter).await;
                        }
                        if let Some(pos_us) = seeked_us {
                            let _ = PlayerInterface::seeked(emitter, pos_us).await;
                        }
                    });
                }
            }
        });

        Self {
            cmd_rx,
            upd_tx,
            last_sig: SyncSig::default(),
            last_cover_key: 0,
            last_pos: Duration::ZERO,
            last_pos_at: Instant::now(),
        }
    }

    pub fn poll_commands(&self) -> Vec<MediaCommand> {
        let mut out = Vec::new();
        while let Ok(cmd) = self.cmd_rx.try_recv() {
            out.push(cmd);
        }
        out
    }

    pub fn sync(&mut self, snap: &MediaSnapshot, cover_pixels: &[u8]) {
        let vol_q = (snap.volume * 100.0).round() as u16;
        let sig = SyncSig {
            has_track: snap.has_track,
            track_id: snap.track_id,
            title: snap.title.clone(),
            artist: snap.artist.clone(),
            cover_key: snap.cover_key,
            playing: snap.playing,
            mode: snap.mode,
            vol_q,
        };
        let same_track = self.last_sig.has_track
            && snap.has_track
            && self.last_sig.track_id == snap.track_id
            && self.last_sig.title == snap.title;
        let expected_pos = if self.last_sig.playing {
            self.last_pos.saturating_add(self.last_pos_at.elapsed())
        } else {
            self.last_pos
        };
        let seeked_us =
            if same_track && expected_pos.abs_diff(snap.position) > Duration::from_millis(1800) {
                Some(snap.position.as_micros().min(i64::MAX as u128) as i64)
            } else {
                None
            };
        if sig == self.last_sig && seeked_us.is_none() {
            return;
        }
        self.last_sig = sig;
        self.last_pos = snap.position;
        self.last_pos_at = Instant::now();
        let cover_payload = if snap.cover_key != self.last_cover_key {
            self.last_cover_key = snap.cover_key;
            if !cover_pixels.is_empty() {
                Some(cover_pixels.to_vec())
            } else {
                None
            }
        } else {
            None
        };
        let _ = self.upd_tx.send(UpdateMsg::Sync {
            snap: snap.clone(),
            cover_rgba: cover_payload,
            seeked_us,
        });
    }
}
