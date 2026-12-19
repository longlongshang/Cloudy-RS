//! Local music library scanner with incremental metadata caching.
use crate::{AppDirs, Result, read_json, session::SavedTrack, write_json_atomic};
use cloudy_playback::Metadata;
use serde::{Deserialize, Serialize};
use std::{
    collections::HashMap,
    fs,
    path::{Path, PathBuf},
    time::UNIX_EPOCH,
};

const AUDIO_EXTS: &[&str] = &["mp3", "flac", "m4a", "wav", "aif", "aiff", "ogg", "aac"];

#[derive(Clone, Debug, PartialEq, Eq, Serialize, Deserialize)]
pub struct LocalTrack {
    pub path: PathBuf,
    pub title: String,
    pub artist: String,
    pub album: String,
    pub duration_ms: u64,
    pub sample_rate: u32,
    pub bits_per_sample: u32,
    pub quality_label: String,
    pub size_bytes: u64,
    pub modified_secs: u64,
}

impl LocalTrack {
    pub fn to_saved(&self) -> SavedTrack {
        SavedTrack {
            id: 0,
            local_path: Some(self.path.clone()),
            title: self.title.clone(),
            artist: self.artist.clone(),
            album: self.album.clone(),
            cover_url: String::new(),
            duration_ms: self.duration_ms,
            quality_label: self.quality_label.clone(),
            artist_id: 0,
            album_id: 0,
            program_id: 0,
        }
    }
}

#[derive(Clone, Debug, Default, Serialize, Deserialize)]
#[serde(default)]
pub struct LocalLibrary {
    pub tracks: Vec<LocalTrack>,
}

impl LocalLibrary {
    pub fn load(dirs: &AppDirs) -> Self {
        read_json(&dirs.local_index_path())
            .ok()
            .flatten()
            .unwrap_or_default()
    }

    pub fn save(&self, dirs: &AppDirs) -> Result<()> {
        write_json_atomic(&dirs.local_index_path(), self)
    }

    /// Recursively scan `folders`, reusing cached tags when file size and mtime match.
    pub fn scan(&mut self, folders: &[PathBuf]) {
        let prev: HashMap<PathBuf, LocalTrack> =
            self.tracks.drain(..).map(|t| (t.path.clone(), t)).collect();
        let mut files = Vec::new();
        for folder in folders {
            collect_audio_files(folder, &mut files);
        }
        files.sort();
        files.dedup();

        let mut next = Vec::with_capacity(files.len());
        for path in files {
            let Ok(fs_meta) = fs::metadata(&path) else {
                continue;
            };
            let size_bytes = fs_meta.len();
            let modified_secs = fs_meta
                .modified()
                .ok()
                .and_then(|t| t.duration_since(UNIX_EPOCH).ok())
                .map_or(0, |d| d.as_secs());

            if let Some(cached) = prev.get(&path)
                && cached.size_bytes == size_bytes
                && cached.modified_secs == modified_secs
            {
                next.push(cached.clone());
                continue;
            }
            next.push(inspect_file(path, size_bytes, modified_secs));
        }
        next.sort_by(|a, b| {
            a.title
                .to_lowercase()
                .cmp(&b.title.to_lowercase())
                .then_with(|| a.path.cmp(&b.path))
        });
        self.tracks = next;
    }

    /// Filter tracks by a case-insensitive substring on title, artist, or album.
    pub fn filter(&self, query: &str) -> Vec<&LocalTrack> {
        let q = query.trim().to_lowercase();
        if q.is_empty() {
            return self.tracks.iter().collect();
        }
        self.tracks
            .iter()
            .filter(|t| {
                t.title.to_lowercase().contains(&q)
                    || t.artist.to_lowercase().contains(&q)
                    || t.album.to_lowercase().contains(&q)
            })
            .collect()
    }
}

pub fn is_audio_file(path: &Path) -> bool {
    path.extension()
        .and_then(|s| s.to_str())
        .is_some_and(|ext| AUDIO_EXTS.iter().any(|&a| ext.eq_ignore_ascii_case(a)))
}

fn collect_audio_files(dir: &Path, out: &mut Vec<PathBuf>) {
    if dir.is_file() {
        if is_audio_file(dir) {
            out.push(dir.to_path_buf());
        }
        return;
    }
    let Ok(entries) = fs::read_dir(dir) else {
        return;
    };
    for entry in entries.flatten() {
        let path = entry.path();
        if path.is_dir() {
            collect_audio_files(&path, out);
        } else if is_audio_file(&path) {
            out.push(path);
        }
    }
}

fn inspect_file(path: PathBuf, size_bytes: u64, modified_secs: u64) -> LocalTrack {
    let fallback_title = path
        .file_stem()
        .unwrap_or_default()
        .to_string_lossy()
        .into_owned();
    let meta = Metadata::read(&path).unwrap_or_default();
    let quality_label = meta.quality_label(&path).to_owned();
    LocalTrack {
        title: if meta.title.is_empty() {
            fallback_title
        } else {
            meta.title
        },
        artist: if meta.artist.is_empty() {
            "未知歌手".into()
        } else {
            meta.artist
        },
        album: if meta.album.is_empty() {
            "未知专辑".into()
        } else {
            meta.album
        },
        duration_ms: meta.duration_ms,
        sample_rate: meta.sample_rate,
        bits_per_sample: meta.bits_per_sample,
        quality_label,
        size_bytes,
        modified_secs,
        path,
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    // Scanning the repository's local testdata reads Chinese MP4 tags and filters by artist.
    #[test]
    fn scans_repo_testdata() {
        let dir = Path::new(env!("CARGO_MANIFEST_DIR")).join("../../internal/local/testdata");
        let mut lib = LocalLibrary::default();
        lib.scan(&[dir]);
        assert!(!lib.tracks.is_empty());
        let tagged = lib
            .tracks
            .iter()
            .find(|t| t.title == "雨夜")
            .expect("tagged.m4a should be indexed");
        assert_eq!(tagged.artist, "Cloudy Test");
        assert_eq!(tagged.album, "测试专辑");
        assert_eq!(lib.filter("Cloudy Test").len(), 1);
    }
}
