//! Disk cache for streamed NetEase audio files and cover artwork.
use crate::{NeteaseClient, Result, client::sized_cover_url, types::StreamInfo};
use cloudy_storage::write_file_atomic;
use md5::{Digest, Md5};
use std::{fs, path::PathBuf};

const MAX_AUDIO_BYTES: usize = 256 << 20;
const MAX_COVER_BYTES: usize = 8 << 20;

/// Resolve and cache an online NetEase track on disk, returning the local path
/// plus the resolved `StreamInfo`. Reuses the cached file if already present.
pub fn resolve_and_cache_audio(
    client: &NeteaseClient,
    track_id: i64,
    level: &str,
) -> Result<(PathBuf, StreamInfo)> {
    let dir = client.dirs().audio_cache_dir();
    fs::create_dir_all(&dir)?;

    // Check if any supported extension for this track_id + level is already cached.
    for ext in ["flac", "mp3", "m4a", "wav", "aac"] {
        let candidate = dir.join(format!("{track_id}_{level}.{ext}"));
        if let Ok(meta) = fs::metadata(&candidate)
            && meta.len() > 1024
        {
            return Ok((
                candidate,
                StreamInfo {
                    url: String::new(),
                    size: meta.len() as i64,
                    format: ext.to_owned(),
                    level: level.to_owned(),
                    gain: 0.0,
                    peak: 0.0,
                },
            ));
        }
    }

    let info = client.song_url(track_id, level)?;
    let safe_level = sanitize(&info.level);
    let safe_ext = sanitize(&info.format);
    let target = dir.join(format!("{track_id}_{safe_level}.{safe_ext}"));
    if let Ok(meta) = fs::metadata(&target)
        && meta.len() > 1024
    {
        return Ok((target, info));
    }

    let bytes = client.fetch_bytes(&info.url, MAX_AUDIO_BYTES)?;
    write_file_atomic(&target, &bytes)?;
    Ok((target, info))
}

/// Fetch and disk-cache a cover image URL resized by NetEase CDN (`?param=PxP`).
pub fn fetch_cached_cover(client: &NeteaseClient, raw_url: &str, px: u32) -> Result<Vec<u8>> {
    if raw_url.is_empty() {
        return Ok(Vec::new());
    }
    let sized = sized_cover_url(raw_url, px);
    let key = hex::encode(Md5::digest(sized.as_bytes()));
    let dir = client.dirs().cover_cache_dir();
    let path = dir.join(format!("{key}.img"));
    if let Ok(bytes) = fs::read(&path)
        && !bytes.is_empty()
    {
        return Ok(bytes);
    }
    let bytes = client.fetch_bytes(&sized, MAX_COVER_BYTES)?;
    if !bytes.is_empty() {
        let _ = write_file_atomic(&path, &bytes);
    }
    Ok(bytes)
}

fn sanitize(s: &str) -> String {
    let clean: String = s
        .chars()
        .filter(|c| c.is_ascii_alphanumeric() || *c == '-' || *c == '_')
        .collect();
    if clean.is_empty() {
        "bin".into()
    } else {
        clean
    }
}
