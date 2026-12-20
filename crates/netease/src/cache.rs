//! Disk cache for streamed NetEase audio files and cover artwork.
use crate::{NeteaseClient, Result, client::sized_cover_url, types::StreamInfo};
use cloudy_playback::stream::{Download, Stream};
use cloudy_storage::write_file_atomic;
use md5::{Digest, Md5};
use std::{
    fs,
    io::Read,
    path::{Path, PathBuf},
};

const MAX_AUDIO_BYTES: usize = 256 << 20;
const MAX_COVER_BYTES: usize = 8 << 20;

/// Resolve and cache an online NetEase track on disk, returning the local path
/// plus the resolved `StreamInfo`. Reuses the cached file if already present.
pub fn resolve_and_cache_audio(
    client: &NeteaseClient,
    track_id: i64,
    level: &str,
) -> Result<(PathBuf, StreamInfo)> {
    stream_audio(client, track_id, level, || true, |_, _| {})
}

/// Hand a growing file to the decoder as soon as its header is available.
/// A cache hit or a chunked response only returns a completed path.
pub fn stream_audio(
    client: &NeteaseClient,
    track_id: i64,
    level: &str,
    interested: impl Fn() -> bool,
    ready: impl FnOnce(Stream, &StreamInfo),
) -> Result<(PathBuf, StreamInfo)> {
    let dir = client.dirs().audio_cache_dir();
    fs::create_dir_all(&dir)?;

    // Check if any supported extension for this track_id + level is already cached.
    for ext in ["flac", "mp3", "m4a", "wav", "aac"] {
        let candidate = dir.join(format!("{track_id}_{}.{ext}", sanitize(level)));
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

    if !interested() {
        return Err("playback cancelled".into());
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

    if !interested() {
        return Err("playback cancelled".into());
    }
    let (response, total) = client.asset_response(&info.url, MAX_AUDIO_BYTES)?;
    receive_audio(
        response.into_reader(),
        total,
        &target,
        interested,
        |s| ready(s, &info),
        |_, _| {},
    )?;
    Ok((target, info))
}

fn receive_audio(
    mut reader: impl Read,
    total: Option<u64>,
    target: &Path,
    interested: impl Fn() -> bool,
    ready: impl FnOnce(Stream),
    mut progress: impl FnMut(u64, u64),
) -> Result<()> {
    let mut file = Download::new(target, total)?;
    let mut announce = Some(ready);
    let mut bytes = 0u64;
    let mut buf = [0; 32 * 1024];
    loop {
        if !interested() {
            return Err("playback cancelled".into());
        }
        let n = reader.read(&mut buf)?;
        if !interested() {
            return Err("playback cancelled".into());
        }
        if n == 0 {
            break;
        }
        bytes += n as u64;
        if bytes > MAX_AUDIO_BYTES as u64 {
            return Err("audio exceeds size limit".into());
        }
        file.append(&buf[..n])?;
        progress(bytes, total.unwrap_or_default());
        if bytes >= 65536
            && total.is_some_and(|size| bytes < size)
            && let Some(ready) = announce.take()
            && let Some(source) = file.stream()
        {
            ready(source);
        }
    }
    file.finish()?;
    Ok(())
}

/// Download a track directly into `dest_dir` organized cleanly as `Artist/Album/Title.ext`,
/// alongside sidecar `.lrc` / `.yrc` / `.tlyric.lrc` / `.roman.lrc` and `cover.jpg`.
pub fn download_track_with_assets(
    client: &NeteaseClient,
    track: &cloudy_storage::session::SavedTrack,
    level: &str,
    dest_dir: &std::path::Path,
    interested: impl Fn() -> bool,
    on_progress: impl FnMut(u64, u64),
) -> Result<(PathBuf, StreamInfo)> {
    if !interested() {
        return Err("download cancelled".into());
    }
    let info = client.song_url(track.id, level)?;
    if !interested() {
        return Err("download cancelled".into());
    }
    let ext = sanitize(&info.format);
    let safe_artist = sanitize_filename(&track.artist, "未知歌手");
    let safe_album = sanitize_filename(&track.album, "未知专辑");
    let safe_title = sanitize_filename(&track.title, &format!("track_{}", track.id));
    let folder = dest_dir.join(&safe_artist).join(&safe_album);
    fs::create_dir_all(&folder)?;
    let target = folder.join(format!("{safe_title}.{ext}"));

    let (response, total) = client.asset_response(&info.url, MAX_AUDIO_BYTES)?;
    receive_audio(
        response.into_reader(),
        total,
        &target,
        &interested,
        |_| {},
        on_progress,
    )?;

    // Best-effort sidecar lyrics & cover art
    if interested()
        && let Ok(ly) = client.lyrics(track.id)
        && interested()
    {
        if !ly.lrc.is_empty() {
            let _ = write_file_atomic(&target.with_extension("lrc"), ly.lrc.as_bytes());
        }
        if !ly.yrc.is_empty() {
            let _ = write_file_atomic(&target.with_extension("yrc"), ly.yrc.as_bytes());
        }
        if !ly.translation.is_empty() {
            let _ = write_file_atomic(
                &target.with_extension("tlyric.lrc"),
                ly.translation.as_bytes(),
            );
        }
        if !ly.roman.is_empty() {
            let _ = write_file_atomic(&target.with_extension("roman.lrc"), ly.roman.as_bytes());
        }
    }
    if interested()
        && !track.cover_url.is_empty()
        && let Ok(img) = fetch_cached_cover(client, &track.cover_url, 600)
        && interested()
        && !img.is_empty()
    {
        let _ = write_file_atomic(&folder.join("cover.jpg"), &img);
    }
    Ok((target, info))
}

fn sanitize_filename(s: &str, fallback: &str) -> String {
    let cleaned: String = s
        .trim()
        .chars()
        .map(|c| match c {
            '<' | '>' | ':' | '"' | '/' | '\\' | '|' | '?' | '*' => '_',
            c if c.is_control() => '_',
            c => c,
        })
        .collect();
    let trimmed = cleaned.trim().trim_end_matches('.');
    if trimmed.is_empty() {
        fallback.to_owned()
    } else {
        trimmed.chars().take(96).collect()
    }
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

#[cfg(test)]
mod tests {
    use super::*;
    use std::cell::Cell;

    // A stream appears once before completion, while a cancelled or truncated transfer leaves no cache hit.
    #[test]
    fn audio_publication() -> Result<()> {
        let target =
            std::env::temp_dir().join(format!("cloudy-transfer-{}.flac", fastrand::u64(..)));
        let bytes = include_bytes!("../../../tests/fixtures/player/seek.flac");
        let total = Some(bytes.len() as u64);
        let active = Cell::new(true);
        let result = receive_audio(
            &bytes[..],
            total,
            &target,
            || active.get(),
            |s| {
                assert_eq!(s.path(), target);
                assert!(!target.exists());
                active.set(false);
            },
            |_, _| {},
        );
        assert!(result.is_err() && !active.get() && !target.exists());
        assert!(
            receive_audio(&bytes[..65536], total, &target, || true, |_| {}, |_, _| {}).is_err()
        );
        assert!(!target.exists());
        let mut progress = vec![];
        let mut early = false;
        receive_audio(
            &bytes[..],
            total,
            &target,
            || true,
            |_| early = true,
            |done, total| progress.push((done, total)),
        )?;
        assert!(early);
        assert!(progress.windows(2).all(|w| w[0].0 < w[1].0));
        assert_eq!(
            progress.last(),
            Some(&(bytes.len() as u64, bytes.len() as u64))
        );
        assert_eq!(fs::read(&target)?, bytes);
        fs::remove_file(&target)?;

        // Without a declared length, only the finished file is seekable.
        receive_audio(
            &bytes[..],
            None,
            &target,
            || true,
            |_| panic!("unexpected stream"),
            |_, _| {},
        )?;
        assert_eq!(fs::read(&target)?, bytes);
        fs::remove_file(target)?;
        Ok(())
    }
}
