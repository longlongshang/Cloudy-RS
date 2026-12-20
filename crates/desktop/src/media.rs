//! Cross-platform OS media center & taskbar integration:
//! - Windows: `media_controls.rs` (SMTC) + `media_win.rs` (Taskbar `ITaskbarList3`
//!   progress bar, dynamic window title, and 4 thumbnail toolbar buttons).
//! - Linux: `media_linux.rs` (MPRIS2 `org.mpris.MediaPlayer2.cloudy_rs` over D-Bus).
use crate::model::Model;
use cloudy_playback::{State, queue::Mode};
use std::time::Duration;

#[derive(Clone, Debug)]
#[allow(dead_code)]
pub enum MediaCommand {
    Play,
    Pause,
    PlayPause,
    Stop,
    Next,
    Previous,
    Seek(Duration),
    SeekOffset(i64),
    SetVolume(f32),
    SetLoopMode(Mode),
    ToggleLike,
    Raise,
    Quit,
}

#[derive(Clone, Debug, PartialEq)]
pub struct MediaSnapshot {
    pub has_track: bool,
    pub track_id: i64,
    pub title: String,
    pub artist: String,
    pub album: String,
    pub cover_key: u64,
    pub duration: Duration,
    pub position: Duration,
    pub playing: bool,
    pub paused: bool,
    pub loading: bool,
    pub liked: bool,
    pub can_like: bool,
    pub volume: f32,
    pub mode: Mode,
    pub taskbar_progress: bool,
}

impl MediaSnapshot {
    pub fn from_model(m: &Model) -> Self {
        let state = m.player.state();
        let (has_track, track_id, title, artist, album) = match m.current_track() {
            Some(tr) => (
                true,
                tr.id,
                tr.title.clone(),
                tr.artist.clone(),
                tr.album.clone(),
            ),
            None => (false, 0, String::new(), String::new(), String::new()),
        };
        let loading = m.loading_online || state == State::Loading;
        let playing = has_track && !loading && m.wants_playback() && state == State::Playing;
        let paused = has_track && !playing && state != State::Idle;
        Self {
            has_track,
            track_id,
            title,
            artist,
            album,
            cover_key: m.cover_key,
            duration: m.duration().unwrap_or_default(),
            position: m.position(),
            playing,
            paused,
            loading,
            liked: m.is_current_liked(),
            can_like: track_id > 0,
            volume: m.volume,
            mode: m.queue.mode(),
            taskbar_progress: m.settings.taskbar_progress,
        }
    }
}

/// Formats the window title matching Cloudy's taskbar convention (`Song - Artist - Cloudy-RS`).
pub fn song_title(title: &str, artist: &str) -> String {
    if title.is_empty() {
        return "Cloudy-RS".into();
    }
    if artist.is_empty() {
        format!("{title} - Cloudy-RS")
    } else {
        format!("{title} - {artist} - Cloudy-RS")
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    // Window titles preserve Cloudy's app suffix whether or not artist metadata is present.
    #[test]
    fn title_formatting_matches_cloudy() {
        assert_eq!(song_title("", ""), "Cloudy-RS");
        assert_eq!(song_title("晴天", "周杰伦"), "晴天 - 周杰伦 - Cloudy-RS");
        assert_eq!(song_title("Intro", ""), "Intro - Cloudy-RS");
    }
}
