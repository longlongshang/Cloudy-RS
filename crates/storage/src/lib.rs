//! Persistent settings, session/queue restore, play history, and local music
//! library indexing for Cloudy-RS. All files stay inside Cloudy-RS's own data
//! directory so the original Go Cloudy profile is never touched.
pub mod download;
pub mod local;
pub mod session;
pub mod settings;

use serde::{Serialize, de::DeserializeOwned};
use std::{
    fs::{self, File},
    io::{self, Write},
    path::{Path, PathBuf},
    sync::atomic::{AtomicU64, Ordering},
};

pub type Result<T> = std::result::Result<T, Box<dyn std::error::Error + Send + Sync>>;

static TEMP_SEQ: AtomicU64 = AtomicU64::new(1);

/// Isolated data and cache roots for Cloudy-RS.
#[derive(Clone, Debug)]
pub struct AppDirs {
    pub data: PathBuf,
    pub cache: PathBuf,
}

impl AppDirs {
    /// Standard user profile paths for Cloudy-RS (separate from original Cloudy).
    pub fn standard() -> Self {
        #[cfg(windows)]
        {
            let roaming = std::env::var_os("APPDATA")
                .map(PathBuf::from)
                .unwrap_or_else(|| PathBuf::from("."));
            let local = std::env::var_os("LOCALAPPDATA")
                .map(PathBuf::from)
                .unwrap_or_else(|| roaming.clone());
            Self {
                data: roaming.join("Cloudy-RS"),
                cache: local.join("Cloudy-RS").join("cache"),
            }
        }
        #[cfg(target_os = "macos")]
        {
            let home = std::env::var_os("HOME")
                .map(PathBuf::from)
                .unwrap_or_else(|| PathBuf::from("."));
            Self {
                data: home.join("Library/Application Support/Cloudy-RS"),
                cache: home.join("Library/Caches/Cloudy-RS"),
            }
        }
        #[cfg(all(not(windows), not(target_os = "macos")))]
        {
            Self::from_xdg(
                std::env::var_os("XDG_CONFIG_HOME").map(PathBuf::from),
                std::env::var_os("XDG_CACHE_HOME").map(PathBuf::from),
                std::env::var_os("HOME").map(PathBuf::from),
            )
        }
    }

    /// Resolve XDG Base Directory paths for Linux / Unix environments.
    pub fn from_xdg(
        xdg_config: Option<PathBuf>,
        xdg_cache: Option<PathBuf>,
        home: Option<PathBuf>,
    ) -> Self {
        let home = home
            .filter(|p| !p.as_os_str().is_empty())
            .unwrap_or_else(|| PathBuf::from("."));
        let config_root = xdg_config
            .filter(|p| !p.as_os_str().is_empty())
            .unwrap_or_else(|| home.join(".config"));
        let cache_root = xdg_cache
            .filter(|p| !p.as_os_str().is_empty())
            .unwrap_or_else(|| home.join(".cache"));
        Self {
            data: config_root.join("cloudy-rs"),
            cache: cache_root.join("cloudy-rs"),
        }
    }

    /// Custom isolated directory root for testing or `--isolated` runs.
    pub fn from_root(root: impl Into<PathBuf>) -> Self {
        let root = root.into();
        Self {
            data: root.join("data"),
            cache: root.join("cache"),
        }
    }

    pub fn settings_path(&self) -> PathBuf {
        self.data.join("settings.json")
    }

    pub fn session_path(&self) -> PathBuf {
        self.data.join("session.json")
    }

    pub fn history_path(&self) -> PathBuf {
        self.data.join("history.json")
    }

    pub fn local_index_path(&self) -> PathBuf {
        self.data.join("local-library.json")
    }

    pub fn downloads_path(&self) -> PathBuf {
        self.data.join("downloads.json")
    }

    pub fn default_download_dir(&self) -> PathBuf {
        self.data.join("downloads")
    }

    pub fn device_id_path(&self) -> PathBuf {
        self.data.join("device-id")
    }

    pub fn auth_path(&self) -> PathBuf {
        self.data.join("netease-session.json")
    }

    pub fn audio_cache_dir(&self) -> PathBuf {
        self.cache.join("audio")
    }

    pub fn cover_cache_dir(&self) -> PathBuf {
        self.cache.join("covers")
    }

    /// Compute total size in bytes of the cache directory.
    pub fn cache_size_bytes(&self) -> u64 {
        dir_size(&self.cache)
    }

    /// Clear all cached audio and cover files.
    pub fn clear_cache(&self) -> io::Result<()> {
        if self.cache.exists() {
            fs::remove_dir_all(&self.cache)?;
        }
        Ok(())
    }
}

fn dir_size(path: &Path) -> u64 {
    let Ok(entries) = fs::read_dir(path) else {
        return 0;
    };
    let mut total = 0u64;
    for entry in entries.flatten() {
        let p = entry.path();
        if p.is_dir() {
            total = total.saturating_add(dir_size(&p));
        } else if let Ok(meta) = entry.metadata() {
            total = total.saturating_add(meta.len());
        }
    }
    total
}

/// Atomically write bytes to `path` via a sibling temporary file + sync + rename.
/// On Windows, `fs::rename` over an existing file can fail with `AlreadyExists` or
/// sharing contention, so we fall back to removing the destination after flushing.
pub fn write_file_atomic(path: &Path, bytes: &[u8]) -> io::Result<()> {
    if let Some(parent) = path.parent()
        && !parent.as_os_str().is_empty()
    {
        fs::create_dir_all(parent)?;
    }
    let seq = TEMP_SEQ.fetch_add(1, Ordering::Relaxed);
    let pid = std::process::id();
    let name = path.file_name().and_then(|s| s.to_str()).unwrap_or("file");
    let tmp = path.with_file_name(format!(".{name}.{pid}.{seq}.tmp"));
    let write_res = (|| -> io::Result<()> {
        let mut f = File::create(&tmp)?;
        f.write_all(bytes)?;
        f.sync_all()?;
        Ok(())
    })();
    if let Err(err) = write_res {
        let _ = fs::remove_file(&tmp);
        return Err(err);
    }
    if fs::rename(&tmp, path).is_ok() {
        return Ok(());
    }
    let _ = fs::remove_file(path);
    if let Err(err) = fs::rename(&tmp, path) {
        let _ = fs::remove_file(&tmp);
        return Err(err);
    }
    Ok(())
}

pub fn read_json<T: DeserializeOwned>(path: &Path) -> Result<Option<T>> {
    match fs::read(path) {
        Ok(bytes) => Ok(Some(serde_json::from_slice(&bytes)?)),
        Err(err) if err.kind() == io::ErrorKind::NotFound => Ok(None),
        Err(err) => Err(err.into()),
    }
}

pub fn write_json_atomic<T: Serialize>(path: &Path, value: &T) -> Result<()> {
    let bytes = serde_json::to_vec_pretty(value)?;
    write_file_atomic(path, &bytes)?;
    Ok(())
}

/// Format a byte count for display in Settings (e.g. "76 MB", "1.2 GB").
pub fn format_bytes(bytes: u64) -> String {
    const KB: f64 = 1024.0;
    const MB: f64 = KB * 1024.0;
    const GB: f64 = MB * 1024.0;
    let b = bytes as f64;
    if b >= GB {
        format!("{:.1} GB", b / GB)
    } else if b >= MB {
        format!("{:.0} MB", b / MB)
    } else if b >= KB {
        format!("{:.0} KB", b / KB)
    } else {
        format!("{bytes} B")
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn temp_dir(tag: &str) -> PathBuf {
        let seq = TEMP_SEQ.fetch_add(1, Ordering::Relaxed);
        std::env::temp_dir().join(format!(
            "cloudy-rs-storage-{tag}-{}-{seq}",
            std::process::id()
        ))
    }

    // Atomic JSON writes overwrite cleanly without leaving temporary sibling files behind.
    #[test]
    fn atomic_write_replaces_cleanly() -> Result<()> {
        let root = temp_dir("atomic");
        let path = root.join("settings.json");
        write_file_atomic(&path, b"first")?;
        assert_eq!(fs::read(&path)?, b"first");
        write_file_atomic(&path, b"second")?;
        assert_eq!(fs::read(&path)?, b"second");
        let entries: Vec<_> = fs::read_dir(&root)?.flatten().collect();
        assert_eq!(entries.len(), 1);
        let _ = fs::remove_dir_all(&root);
        Ok(())
    }

    // Linux XDG resolution honors XDG_CONFIG_HOME / XDG_CACHE_HOME and falls back to HOME.
    #[test]
    fn xdg_dirs_follow_spec() {
        let home = PathBuf::from("/home/tester");
        let fallback = AppDirs::from_xdg(None, None, Some(home.clone()));
        assert_eq!(
            fallback.data,
            PathBuf::from("/home/tester/.config/cloudy-rs")
        );
        assert_eq!(
            fallback.cache,
            PathBuf::from("/home/tester/.cache/cloudy-rs")
        );

        let custom = AppDirs::from_xdg(
            Some(PathBuf::from("/xdg/cfg")),
            Some(PathBuf::from("/xdg/cache")),
            Some(home),
        );
        assert_eq!(custom.data, PathBuf::from("/xdg/cfg/cloudy-rs"));
        assert_eq!(custom.cache, PathBuf::from("/xdg/cache/cloudy-rs"));
    }
}
