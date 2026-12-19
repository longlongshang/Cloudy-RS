//! Persistent one-at-a-time download queue matching Cloudy's `jobQueue` semantics:
//! failed jobs stay retryable and in-flight jobs reset to pending across restarts.
use crate::{AppDirs, Result, read_json, session::SavedTrack, write_json_atomic};
use serde::{Deserialize, Serialize};
use std::path::PathBuf;

#[derive(Clone, Debug, PartialEq, Eq, Serialize, Deserialize)]
#[serde(tag = "kind", rename_all = "lowercase")]
pub enum DownloadStatus {
    Pending,
    Running { done: u64, total: u64 },
    Done { path: PathBuf, quality: String },
    Failed { error: String },
}

#[derive(Clone, Debug, PartialEq, Eq, Serialize, Deserialize)]
pub struct DownloadItem {
    pub job_id: u64,
    pub track: SavedTrack,
    pub status: DownloadStatus,
}

#[derive(Clone, Debug, Default, PartialEq, Eq, Serialize, Deserialize)]
#[serde(default)]
pub struct DownloadQueue {
    pub next_id: u64,
    pub items: Vec<DownloadItem>,
}

impl DownloadQueue {
    pub fn load(dirs: &AppDirs) -> Self {
        let mut q: Self = read_json(&dirs.downloads_path())
            .ok()
            .flatten()
            .unwrap_or_default();
        if q.next_id == 0 {
            q.next_id = q
                .items
                .iter()
                .map(|i| i.job_id)
                .max()
                .unwrap_or(0)
                .saturating_add(1);
        }
        // Any download interrupted by app exit resets cleanly to Pending.
        for item in &mut q.items {
            if matches!(item.status, DownloadStatus::Running { .. }) {
                item.status = DownloadStatus::Pending;
            }
        }
        q
    }

    pub fn save(&self, dirs: &AppDirs) -> Result<()> {
        write_json_atomic(&dirs.downloads_path(), self)
    }

    pub fn enqueue(&mut self, track: SavedTrack) -> Option<u64> {
        if track.id <= 0 {
            return None;
        }
        if let Some(existing) = self.items.iter_mut().find(|i| i.track.id == track.id) {
            if matches!(existing.status, DownloadStatus::Failed { .. }) {
                existing.status = DownloadStatus::Pending;
                return Some(existing.job_id);
            }
            return None;
        }
        self.next_id = self.next_id.max(1);
        let id = self.next_id;
        self.next_id += 1;
        self.items.insert(
            0,
            DownloadItem {
                job_id: id,
                track,
                status: DownloadStatus::Pending,
            },
        );
        Some(id)
    }

    pub fn has_running(&self) -> bool {
        self.items
            .iter()
            .any(|i| matches!(i.status, DownloadStatus::Running { .. }))
    }

    pub fn next_pending(&self) -> Option<&DownloadItem> {
        self.items
            .iter()
            .rev()
            .find(|i| matches!(i.status, DownloadStatus::Pending))
    }

    pub fn set_status(&mut self, job_id: u64, status: DownloadStatus) {
        if let Some(item) = self.items.iter_mut().find(|i| i.job_id == job_id) {
            item.status = status;
        }
    }

    pub fn retry_failed(&mut self) -> usize {
        let mut count = 0;
        for item in &mut self.items {
            if matches!(item.status, DownloadStatus::Failed { .. }) {
                item.status = DownloadStatus::Pending;
                count += 1;
            }
        }
        count
    }

    pub fn remove(&mut self, index: usize) {
        if index < self.items.len() {
            self.items.remove(index);
        }
    }

    pub fn clear_done(&mut self) {
        self.items
            .retain(|i| !matches!(i.status, DownloadStatus::Done { .. }));
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    // Interrupted downloads resume as Pending after persistence round-trip, and failed items retry cleanly.
    #[test]
    fn download_queue_persists_and_retries() -> Result<()> {
        let root = std::env::temp_dir().join(format!("cloudy-rs-dl-{}", std::process::id()));
        let dirs = AppDirs::from_root(&root);
        let mut q = DownloadQueue::default();
        let tr = SavedTrack {
            id: 42,
            title: "Test Song".into(),
            ..Default::default()
        };
        let id = q.enqueue(tr.clone()).unwrap();
        assert!(q.enqueue(tr).is_none()); // deduplicated
        q.set_status(
            id,
            DownloadStatus::Running {
                done: 50,
                total: 100,
            },
        );
        q.save(&dirs)?;

        let mut loaded = DownloadQueue::load(&dirs);
        assert_eq!(loaded.items.len(), 1);
        assert_eq!(loaded.items[0].status, DownloadStatus::Pending);

        loaded.set_status(
            id,
            DownloadStatus::Failed {
                error: "timeout".into(),
            },
        );
        assert_eq!(loaded.retry_failed(), 1);
        assert_eq!(loaded.items[0].status, DownloadStatus::Pending);
        let _ = std::fs::remove_dir_all(&root);
        Ok(())
    }
}
