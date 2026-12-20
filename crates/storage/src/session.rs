//! Persistent playback session (queue + position) and play history.
use crate::{AppDirs, Result, read_json, write_json_atomic};
use serde::{Deserialize, Serialize};
use std::{
    path::PathBuf,
    time::{SystemTime, UNIX_EPOCH},
};

const MAX_HISTORY: usize = 200;

/// Unified track descriptor persisted across sessions for both local and online tracks.
#[derive(Clone, Debug, Default, PartialEq, Eq, Serialize, Deserialize)]
#[serde(default)]
pub struct SavedTrack {
    /// NetEase track ID (0 for purely local files).
    pub id: i64,
    /// Local filesystem path if this is a local or downloaded track.
    pub local_path: Option<PathBuf>,
    pub title: String,
    pub artist: String,
    pub album: String,
    pub cover_url: String,
    pub duration_ms: u64,
    pub quality_label: String,
    pub artist_id: i64,
    pub album_id: i64,
    pub program_id: i64,
}

impl SavedTrack {
    pub fn same_track(&self, other: &Self) -> bool {
        if self.id > 0 && other.id > 0 {
            return self.id == other.id;
        }
        self.local_path.is_some() && self.local_path == other.local_path
    }

    pub fn thread_id(&self) -> Option<String> {
        if self.program_id > 0 {
            Some(format!("A_DJ_1_{}", self.program_id))
        } else if self.id > 0 {
            Some(format!("R_SO_4_{}", self.id))
        } else {
            None
        }
    }
}

#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(default)]
pub struct SessionState {
    pub tracks: Vec<SavedTrack>,
    pub order: Vec<usize>,
    pub index: usize,
    pub mode: String,
    pub position_ms: u64,
    pub volume: f32,
}

impl SessionState {
    pub fn load(dirs: &AppDirs) -> Self {
        read_json(&dirs.session_path())
            .ok()
            .flatten()
            .unwrap_or_default()
    }

    pub fn save(&self, dirs: &AppDirs) -> Result<()> {
        write_json_atomic(&dirs.session_path(), self)
    }
}

#[derive(Clone, Debug, PartialEq, Eq, Serialize, Deserialize)]
pub struct HistoryEntry {
    pub track: SavedTrack,
    pub played_at_secs: u64,
}

#[derive(Clone, Debug, Default, PartialEq, Eq, Serialize, Deserialize)]
#[serde(default)]
pub struct PlayHistory {
    pub entries: Vec<HistoryEntry>,
}

impl PlayHistory {
    pub fn load(dirs: &AppDirs) -> Self {
        read_json(&dirs.history_path())
            .ok()
            .flatten()
            .unwrap_or_default()
    }

    pub fn save(&self, dirs: &AppDirs) -> Result<()> {
        write_json_atomic(&dirs.history_path(), self)
    }

    /// Record a track as most recently played, deduplicating older entries.
    pub fn record(&mut self, track: SavedTrack) {
        let now = SystemTime::now()
            .duration_since(UNIX_EPOCH)
            .map_or(0, |d| d.as_secs());
        self.entries.retain(|e| !e.track.same_track(&track));
        self.entries.insert(
            0,
            HistoryEntry {
                track,
                played_at_secs: now,
            },
        );
        self.entries.truncate(MAX_HISTORY);
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    // Recording a track deduplicates previous plays and places it at the top.
    #[test]
    fn history_deduplicates_and_persists() -> Result<()> {
        let root = std::env::temp_dir().join(format!("cloudy-rs-hist-{}", std::process::id()));
        let dirs = AppDirs::from_root(&root);
        let mut h = PlayHistory::default();
        let a = SavedTrack {
            id: 101,
            title: "Song A".into(),
            ..Default::default()
        };
        let b = SavedTrack {
            id: 202,
            title: "Song B".into(),
            ..Default::default()
        };
        h.record(a.clone());
        h.record(b.clone());
        h.record(a.clone());
        assert_eq!(h.entries.len(), 2);
        assert_eq!(h.entries[0].track.id, 101);
        assert_eq!(h.entries[1].track.id, 202);
        h.save(&dirs)?;
        let loaded = PlayHistory::load(&dirs);
        assert_eq!(loaded, h);
        let _ = std::fs::remove_dir_all(&root);
        Ok(())
    }
}
