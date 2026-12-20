//! Pure-Rust `cloudy-dev` automation server speaking `automationProtocol = 4`
//! over a local Unix domain socket (`CLOUDY_AUTOMATION_SOCKET` or
//! `%TEMP%/cloudy-rs-automation.sock` / `/tmp/cloudy-rs-automation.sock`).
//! Requests are executed exclusively on the main UI thread via `poll(&mut Model)`.
use crate::model::{Action, Modal, Model, NpTab, Page, SettingsTab};
use cloudy_playback::State;
use serde::{Deserialize, Serialize};
use serde_json::Value;
use std::{
    collections::HashMap,
    io::{BufRead, BufReader, Write},
    path::PathBuf,
    sync::mpsc::{self, Receiver, Sender},
    thread,
    time::Duration,
};

#[cfg(unix)]
use std::os::unix::net::{UnixListener, UnixStream};
#[cfg(windows)]
use uds_windows::{UnixListener, UnixStream};

pub const AUTOMATION_PROTOCOL: u32 = 4;

#[derive(Clone, Debug, Deserialize)]
pub struct AutomationRequest {
    pub action: String,
    #[serde(default)]
    pub page: String,
    #[serde(default)]
    pub id: i64,
    #[serde(default)]
    pub query: String,
    #[serde(default)]
    pub paths: Vec<String>,
    pub position_ms: Option<i64>,
    pub volume: Option<f64>,
    pub enabled: Option<bool>,
    pub index: Option<usize>,
    #[serde(default)]
    pub args: HashMap<String, Value>,
}

#[derive(Clone, Debug, Serialize)]
pub struct AutomationResponse {
    #[serde(skip_serializing_if = "Option::is_none")]
    pub error: Option<String>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub protocol: Option<u32>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub app: Option<AutomationApp>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub state: Option<AutomationState>,
}

impl AutomationResponse {
    fn ok() -> Self {
        Self {
            error: None,
            protocol: None,
            app: None,
            state: None,
        }
    }

    fn err(msg: impl Into<String>) -> Self {
        Self {
            error: Some(msg.into()),
            protocol: None,
            app: None,
            state: None,
        }
    }
}

#[derive(Clone, Debug, Serialize)]
pub struct AutomationActionInfo {
    pub name: &'static str,
    pub about: &'static str,
}

#[derive(Clone, Debug, Serialize)]
pub struct AutomationApp {
    pub name: &'static str,
    pub version: &'static str,
    pub pid: u32,
    pub exe: String,
    pub isolated: bool,
    pub rust_core: bool,
    pub actions: Vec<AutomationActionInfo>,
    pub pages: Vec<&'static str>,
}

#[derive(Clone, Debug, Serialize)]
pub struct AutomationTrack {
    pub id: i64,
    pub name: String,
    pub artist: String,
    pub duration_ms: u64,
    pub local: bool,
}

#[derive(Clone, Debug, Serialize)]
pub struct AutomationState {
    pub page: String,
    pub now_playing: bool,
    pub mini_mode: bool,
    pub modal: String,
    pub playing: bool,
    pub paused: bool,
    pub position_ms: u64,
    pub duration_ms: u64,
    pub volume: f32,
    pub muted: bool,
    pub desktop_lyrics: bool,
    pub automix: bool,
    pub signed_in: bool,
    pub current_track: Option<AutomationTrack>,
    pub queue_len: usize,
    pub queue_index: Option<usize>,
    pub downloads_len: usize,
}

const ACTIONS: &[AutomationActionInfo] = &[
    AutomationActionInfo {
        name: "hello",
        about: "Return protocol version, capabilities, actions, and pages",
    },
    AutomationActionInfo {
        name: "state",
        about: "Return current player, queue, modal, and page state",
    },
    AutomationActionInfo {
        name: "navigate",
        about: "Open a page (discovery, daily, fm, search, podcast, cloud, downloads, local, recent, playlist, album, artist)",
    },
    AutomationActionInfo {
        name: "back",
        about: "Go back to previous page",
    },
    AutomationActionInfo {
        name: "open_settings",
        about: "Open Settings modal",
    },
    AutomationActionInfo {
        name: "close_settings",
        about: "Close Settings modal",
    },
    AutomationActionInfo {
        name: "open_now_playing",
        about: "Open Now Playing overlay",
    },
    AutomationActionInfo {
        name: "close_now_playing",
        about: "Close Now Playing overlay",
    },
    AutomationActionInfo {
        name: "open_queue",
        about: "Open Now Playing on the Queue tab",
    },
    AutomationActionInfo {
        name: "open_comments",
        about: "Open the Comments drawer for the current track",
    },
    AutomationActionInfo {
        name: "open_song_recognition",
        about: "Open the Song Recognition (听歌识曲) dialog",
    },
    AutomationActionInfo {
        name: "close_song_recognition",
        about: "Close the Song Recognition dialog and cancel active capture",
    },
    AutomationActionInfo {
        name: "open_mini",
        about: "Switch to the always-on-top Mini Player window",
    },
    AutomationActionInfo {
        name: "close_mini",
        about: "Return from Mini Player to the main window",
    },
    AutomationActionInfo {
        name: "set_desktop_lyrics",
        about: "Toggle floating Desktop Lyrics (enabled)",
    },
    AutomationActionInfo {
        name: "set_automix",
        about: "Toggle AutoMix beat-aligned crossfade (enabled)",
    },
    AutomationActionInfo {
        name: "play_files",
        about: "Load and play local audio file paths",
    },
    AutomationActionInfo {
        name: "play_queue_item",
        about: "Jump to queue item at index",
    },
    AutomationActionInfo {
        name: "pause",
        about: "Pause playback",
    },
    AutomationActionInfo {
        name: "resume",
        about: "Resume playback",
    },
    AutomationActionInfo {
        name: "next",
        about: "Skip to next track",
    },
    AutomationActionInfo {
        name: "previous",
        about: "Return to previous track",
    },
    AutomationActionInfo {
        name: "seek",
        about: "Seek current track to position_ms",
    },
    AutomationActionInfo {
        name: "set_volume",
        about: "Set volume (0.0 to 1.0)",
    },
    AutomationActionInfo {
        name: "quit",
        about: "Quit the application",
    },
];

const PAGES: &[&str] = &[
    "discovery",
    "daily",
    "fm",
    "search",
    "podcast",
    "cloud",
    "downloads",
    "local",
    "recent",
    "playlist",
    "album",
    "artist",
];

struct PendingReq {
    req: AutomationRequest,
    reply: Sender<AutomationResponse>,
}

pub struct AutomationServer {
    socket_path: PathBuf,
    rx: Receiver<PendingReq>,
    isolated: bool,
}

impl AutomationServer {
    /// Starts the default automation server (`CLOUDY_AUTOMATION_SOCKET` or temp dir socket).
    pub fn start(isolated: bool) -> Option<Self> {
        let path = std::env::var_os("CLOUDY_AUTOMATION_SOCKET")
            .filter(|v| !v.is_empty())
            .map(PathBuf::from)
            .unwrap_or_else(|| std::env::temp_dir().join("cloudy-rs-automation.sock"));
        Self::start_at(path, isolated)
    }

    pub fn start_at(socket_path: PathBuf, isolated: bool) -> Option<Self> {
        // Do not hijack a live Cloudy-RS instance already listening on the same socket.
        if UnixStream::connect(&socket_path).is_ok() {
            return None;
        }
        let _ = std::fs::remove_file(&socket_path);
        let listener = UnixListener::bind(&socket_path).ok()?;
        let (tx, rx) = mpsc::channel::<PendingReq>();
        thread::Builder::new()
            .name("cloudy-automation".into())
            .spawn(move || {
                for conn in listener.incoming().flatten() {
                    let tx_c = tx.clone();
                    thread::spawn(move || serve_connection(conn, tx_c));
                }
            })
            .ok()?;
        Some(Self {
            socket_path,
            rx,
            isolated,
        })
    }

    /// Drains and executes pending automation requests on the main UI thread.
    pub fn poll(&self, m: &mut Model) -> bool {
        let mut acted = false;
        while let Ok(item) = self.rx.try_recv() {
            acted = true;
            let resp = execute(m, item.req, self.isolated);
            let _ = item.reply.send(resp);
        }
        acted
    }
}

impl Drop for AutomationServer {
    fn drop(&mut self) {
        let _ = std::fs::remove_file(&self.socket_path);
    }
}

fn serve_connection(stream: UnixStream, tx: Sender<PendingReq>) {
    let Ok(mut writer) = stream.try_clone() else {
        return;
    };
    let reader = BufReader::new(stream);
    for line in reader.lines() {
        let Ok(line) = line else {
            break;
        };
        if line.trim().is_empty() {
            continue;
        }
        let resp = match serde_json::from_str::<AutomationRequest>(&line) {
            Ok(req) => {
                let (rtx, rrx) = mpsc::channel();
                if tx.send(PendingReq { req, reply: rtx }).is_err() {
                    break;
                }
                rrx.recv_timeout(Duration::from_secs(5))
                    .unwrap_or_else(|_| AutomationResponse::err("app did not respond in time"))
            }
            Err(_) => AutomationResponse::err("invalid automation request"),
        };
        if let Ok(mut json) = serde_json::to_string(&resp) {
            json.push('\n');
            if writer.write_all(json.as_bytes()).is_err() || writer.flush().is_err() {
                break;
            }
        }
    }
}

fn build_state(m: &Model) -> AutomationState {
    let state = m.player.state();
    let playing = m.wants_playback() && state == State::Playing;
    let paused = m.current_track().is_some() && !playing;
    AutomationState {
        page: match m.page {
            Page::Discovery => "discovery".into(),
            Page::Daily => "daily".into(),
            Page::PersonalFm => "fm".into(),
            Page::Search => "search".into(),
            Page::Podcast => "podcast".into(),
            Page::PodcastDetail(id) => format!("podcast:{id}"),
            Page::Cloud => "cloud".into(),
            Page::Downloads => "downloads".into(),
            Page::Local => "local".into(),
            Page::Recent => "recent".into(),
            Page::Playlist(id) => format!("playlist:{id}"),
            Page::Album(id) => format!("album:{id}"),
            Page::Artist(id) => format!("artist:{id}"),
        },
        now_playing: m.now_playing,
        mini_mode: m.mini_mode,
        modal: match m.modal {
            Modal::None => "none".into(),
            Modal::Settings(_) => "settings".into(),
            Modal::Effects => "effects".into(),
            Modal::Login => "login".into(),
            Modal::QueueDrawer => "queue".into(),
            Modal::Comments => "comments".into(),
            Modal::Recognize => "recognize".into(),
        },
        playing,
        paused,
        position_ms: m.position().as_millis() as u64,
        duration_ms: m.duration().unwrap_or_default().as_millis() as u64,
        volume: m.volume,
        muted: m.settings.muted,
        desktop_lyrics: m.settings.desktop_lyrics,
        automix: m.settings.automix,
        signed_in: m.profile.is_some(),
        current_track: m.current_track().map(|t| AutomationTrack {
            id: t.id,
            name: t.title.clone(),
            artist: t.artist.clone(),
            duration_ms: t.duration_ms,
            local: t.local_path.is_some(),
        }),
        queue_len: m.queue.items().len(),
        queue_index: m.queue.cursor(),
        downloads_len: m.downloads.items.len(),
    }
}

fn execute(m: &mut Model, req: AutomationRequest, isolated: bool) -> AutomationResponse {
    let _ = &req.args;
    match req.action.as_str() {
        "hello" => {
            let exe = std::env::current_exe()
                .map(|p| p.to_string_lossy().into_owned())
                .unwrap_or_default();
            AutomationResponse {
                error: None,
                protocol: Some(AUTOMATION_PROTOCOL),
                app: Some(AutomationApp {
                    name: "Cloudy-RS",
                    version: env!("CARGO_PKG_VERSION"),
                    pid: std::process::id(),
                    exe,
                    isolated,
                    rust_core: true,
                    actions: ACTIONS.to_vec(),
                    pages: PAGES.to_vec(),
                }),
                state: Some(build_state(m)),
            }
        }
        "state" => AutomationResponse {
            error: None,
            protocol: None,
            app: None,
            state: Some(build_state(m)),
        },
        "navigate" => {
            match req.page.as_str() {
                "discovery" => m.activate(Action::Nav(Page::Discovery)),
                "daily" => m.activate(Action::Nav(Page::Daily)),
                "fm" => m.activate(Action::Nav(Page::PersonalFm)),
                "search" => {
                    m.activate(Action::Nav(Page::Search));
                    if !req.query.is_empty() {
                        m.search_query = req.query;
                        m.submit_search();
                    }
                }
                "podcast" => {
                    if req.id > 0 {
                        m.activate(Action::OpenPodcast(req.id));
                    } else {
                        m.activate(Action::Nav(Page::Podcast));
                    }
                }
                "cloud" => m.activate(Action::Nav(Page::Cloud)),
                "downloads" => m.activate(Action::Nav(Page::Downloads)),
                "local" => m.activate(Action::Nav(Page::Local)),
                "recent" => m.activate(Action::Nav(Page::Recent)),
                "playlist" if req.id > 0 => m.activate(Action::OpenPlaylist(req.id)),
                "album" if req.id > 0 => m.activate(Action::OpenAlbum(req.id)),
                "artist" if req.id > 0 => m.activate(Action::OpenArtist(req.id)),
                other => return AutomationResponse::err(format!("unknown page: {other}")),
            }
            let mut r = AutomationResponse::ok();
            r.state = Some(build_state(m));
            r
        }
        "back" => {
            m.activate(Action::Back);
            AutomationResponse::ok()
        }
        "open_settings" => {
            m.modal = Modal::Settings(SettingsTab::Appearance);
            AutomationResponse::ok()
        }
        "close_settings" => {
            if matches!(m.modal, Modal::Settings(_)) {
                m.modal = Modal::None;
            }
            AutomationResponse::ok()
        }
        "open_now_playing" => {
            m.activate(Action::OpenNowPlaying);
            AutomationResponse::ok()
        }
        "close_now_playing" => {
            m.activate(Action::CloseNowPlaying);
            AutomationResponse::ok()
        }
        "open_queue" => {
            if m.current_track().is_some() {
                m.now_playing = true;
                m.np_tab = NpTab::Queue;
            } else {
                m.modal = Modal::QueueDrawer;
            }
            AutomationResponse::ok()
        }
        "open_comments" => {
            m.activate(Action::OpenComments);
            AutomationResponse::ok()
        }
        "open_song_recognition" => {
            m.modal = Modal::Recognize;
            AutomationResponse::ok()
        }
        "close_song_recognition" => {
            m.stop_recognize();
            if m.modal == Modal::Recognize {
                m.modal = Modal::None;
            }
            AutomationResponse::ok()
        }
        "open_mini" => {
            if !m.mini_mode {
                m.activate(Action::ToggleMiniMode);
            }
            AutomationResponse::ok()
        }
        "close_mini" => {
            if m.mini_mode {
                m.activate(Action::ToggleMiniMode);
            }
            AutomationResponse::ok()
        }
        "set_desktop_lyrics" => {
            if let Some(on) = req.enabled
                && m.settings.desktop_lyrics != on
            {
                m.activate(Action::ToggleDesktopLyrics);
            }
            AutomationResponse::ok()
        }
        "set_automix" => {
            if let Some(on) = req.enabled
                && m.settings.automix != on
            {
                m.activate(Action::ToggleAutoMix);
            }
            AutomationResponse::ok()
        }
        "play_files" => {
            let paths: Vec<PathBuf> = req.paths.into_iter().map(PathBuf::from).collect();
            m.add_local_files(paths);
            AutomationResponse::ok()
        }
        "play_queue_item" => {
            if let Some(idx) = req.index {
                m.activate(Action::PlayQueueIndex(idx));
                AutomationResponse::ok()
            } else {
                AutomationResponse::err("missing index")
            }
        }
        "pause" => {
            if m.wants_playback() {
                m.activate(Action::Play);
            }
            AutomationResponse::ok()
        }
        "resume" => {
            if !m.wants_playback() {
                m.activate(Action::Play);
            }
            AutomationResponse::ok()
        }
        "next" => {
            m.activate(Action::Next);
            AutomationResponse::ok()
        }
        "previous" => {
            m.activate(Action::Previous);
            AutomationResponse::ok()
        }
        "seek" => {
            if let Some(ms) = req.position_ms {
                m.seek_to(Duration::from_millis(ms.max(0) as u64));
                AutomationResponse::ok()
            } else {
                AutomationResponse::err("missing position_ms")
            }
        }
        "set_volume" => {
            if let Some(v) = req.volume {
                m.set_volume(v as f32);
                AutomationResponse::ok()
            } else {
                AutomationResponse::err("missing volume")
            }
        }
        "quit" => {
            m.request_quit = true;
            AutomationResponse::ok()
        }
        other => AutomationResponse::err(format!("unknown action: {other}")),
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use cloudy_playback::Player;
    use cloudy_storage::{AppDirs, settings::MotionLevel};

    // Real Unix domain socket exchanges hello, state, navigation, mini-mode, and volume commands on main thread.
    #[test]
    fn automation_socket_protocol_roundtrip() -> cloudy_playback::Result<()> {
        let id = fastrand::u64(..);
        let root = std::env::temp_dir().join(format!("cloudy-auto-root-{id}"));
        let sock = std::env::temp_dir().join(format!("cloudy-auto-{id}.sock"));
        let server = AutomationServer::start_at(sock.clone(), true).expect("bind socket");

        let (player, _out) = Player::offline(48000)?;
        let mut m = Model::new(
            AppDirs::from_root(&root),
            player,
            Vec::new(),
            Some(MotionLevel::Off),
            true,
            Duration::ZERO,
        );

        let sock_bg = sock.clone();
        let client = thread::spawn(move || -> Vec<Value> {
            let mut stream = UnixStream::connect(&sock_bg).expect("connect");
            let mut reader = BufReader::new(stream.try_clone().expect("clone"));
            let mut replies = Vec::new();
            for cmd in [
                r#"{"action":"hello"}"#,
                r#"{"action":"navigate","page":"downloads"}"#,
                r#"{"action":"open_mini"}"#,
                r#"{"action":"set_volume","volume":0.75}"#,
                r#"{"action":"open_song_recognition"}"#,
                r#"{"action":"state"}"#,
                r#"{"action":"close_song_recognition"}"#,
            ] {
                writeln!(stream, "{cmd}").expect("write");
                stream.flush().expect("flush");
                let mut line = String::new();
                reader.read_line(&mut line).expect("read");
                replies.push(serde_json::from_str(&line).expect("json"));
            }
            replies
        });

        let deadline = std::time::Instant::now() + Duration::from_secs(5);
        while !client.is_finished() && std::time::Instant::now() < deadline {
            server.poll(&mut m);
            thread::sleep(Duration::from_millis(5));
        }
        let replies = client.join().expect("client thread");
        assert_eq!(replies[0]["protocol"], AUTOMATION_PROTOCOL);
        assert_eq!(replies[0]["app"]["version"], env!("CARGO_PKG_VERSION"));
        assert_eq!(replies[0]["app"]["rust_core"], true);
        assert_eq!(replies[1]["state"]["page"], "downloads");
        assert_eq!(replies[5]["state"]["mini_mode"], true);
        assert_eq!(replies[5]["state"]["modal"], "recognize");
        assert!((m.volume - 0.75).abs() < 0.01);
        assert_eq!(m.modal, Modal::None);

        drop(server);
        let _ = std::fs::remove_dir_all(&root);
        let _ = std::fs::remove_file(&sock);
        Ok(())
    }
}
