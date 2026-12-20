//! Pure-Rust NetEase Cloud Drive uploader matching NetEase desktop/mobile clients:
//! MD5 check -> NOS token alloc -> NOS upload with progress -> cloud/info/v2 -> cloud/pub/v2.
use crate::{NeteaseClient, Result};
use lofty::{file::TaggedFileExt, prelude::Accessor, probe::Probe};
use md5::{Digest, Md5};
use serde_json::{Map, Value, json};
use std::{
    fs::File,
    io::{self, Read},
    path::Path,
    thread,
    time::{Duration, Instant},
};

const CLOUD_BUCKET: &str = "jd-musicrep-privatecloud-audio-public";
const CLOUD_BITRATE: &str = "999000";
const CLOUD_INFO_TRIES: usize = 6;
const CLOUD_INFO_WAIT: Duration = Duration::from_secs(4);

#[derive(Clone, Debug, Default)]
pub struct CloudUploadMeta {
    pub title: String,
    pub artist: String,
    pub album: String,
}

impl CloudUploadMeta {
    /// Extracts audio metadata from file tags via `lofty`, falling back to filename.
    pub fn from_path(path: &Path) -> Self {
        let mut meta = Self::default();
        if let Ok(probe) = Probe::open(path)
            && let Ok(tagged) = probe.read()
            && let Some(tag) = tagged.primary_tag().or_else(|| tagged.first_tag())
        {
            if let Some(t) = tag.title() {
                meta.title = t.into_owned();
            }
            if let Some(a) = tag.artist() {
                meta.artist = a.into_owned();
            }
            if let Some(al) = tag.album() {
                meta.album = al.into_owned();
            }
        }
        if meta.title.is_empty() {
            meta.title = cloud_file_name(path);
        }
        meta
    }
}

pub fn cloud_file_name(path: &Path) -> String {
    let stem = path
        .file_stem()
        .map(|s| s.to_string_lossy().into_owned())
        .unwrap_or_default();
    let compact: String = stem.split_whitespace().collect();
    let clean = compact.replace('.', "_");
    if clean.is_empty() {
        "song".into()
    } else {
        clean
    }
}

pub fn cloud_ext(path: &Path) -> String {
    path.extension()
        .map(|e| e.to_string_lossy().to_ascii_lowercase())
        .unwrap_or_default()
}

/// Escapes each path segment and only the first slash of a NOS object key.
pub fn nos_key(key: &str) -> String {
    let parts: Vec<String> = key.split('/').map(percent_encode).collect();
    if parts.len() < 2 {
        return parts.into_iter().next().unwrap_or_default();
    }
    format!("{}%2F{}", parts[0], parts[1..].join("/"))
}

fn percent_encode(s: &str) -> String {
    let mut out = String::with_capacity(s.len());
    for b in s.bytes() {
        if b.is_ascii_alphanumeric() || matches!(b, b'-' | b'_' | b'.' | b'~') {
            out.push(b as char);
        } else {
            out.push_str(&format!("%{b:02X}"));
        }
    }
    out
}

fn file_md5_and_size(path: &Path) -> Result<(String, u64)> {
    let mut f = File::open(path)?;
    let mut hasher = Md5::new();
    let mut buf = [0u8; 32768];
    let mut total = 0u64;
    loop {
        let n = f.read(&mut buf)?;
        if n == 0 {
            break;
        }
        hasher.update(&buf[..n]);
        total += n as u64;
    }
    Ok((hex::encode(hasher.finalize()), total))
}

fn json_id_string(v: &Value) -> String {
    match v {
        Value::String(s) => s.clone(),
        Value::Number(n) => n.to_string(),
        _ => String::new(),
    }
}

struct ProgressReader<R, F> {
    inner: R,
    sent: u64,
    total: u64,
    last: Instant,
    on_progress: F,
}

impl<R: Read, F: FnMut(u64, u64)> Read for ProgressReader<R, F> {
    fn read(&mut self, buf: &mut [u8]) -> io::Result<usize> {
        let n = self.inner.read(buf)?;
        self.sent += n as u64;
        if self.last.elapsed() >= Duration::from_millis(120) || self.sent >= self.total {
            self.last = Instant::now();
            (self.on_progress)(self.sent, self.total);
        }
        Ok(n)
    }
}

fn obj(v: Value) -> Map<String, Value> {
    match v {
        Value::Object(m) => m,
        _ => Map::new(),
    }
}

impl NeteaseClient {
    /// Uploads a local audio file to the signed-in user's NetEase Cloud Drive.
    pub fn cloud_upload<F>(&self, path: &Path, mut on_progress: F) -> Result<i64>
    where
        F: FnMut(u64, u64),
    {
        let ext = cloud_ext(path);
        let (md5_hex, size) = file_md5_and_size(path)?;
        if size == 0 {
            return Err("文件是空的".into());
        }
        let meta = CloudUploadMeta::from_path(path);

        // Step 1: check MD5
        let check = self.eapi_post(
            "/api/cloud/upload/check",
            obj(json!({
                "bitrate": CLOUD_BITRATE,
                "ext": "",
                "length": size,
                "md5": md5_hex,
                "songId": "0",
                "version": 1,
            })),
        )?;
        let code = check["code"].as_i64().unwrap_or(0);
        if code != 200 {
            let msg = format!(
                "{}{}",
                check["message"].as_str().unwrap_or(""),
                check["msg"].as_str().unwrap_or("")
            );
            if code == 507 || msg.contains("空间") {
                return Err("云盘空间不足".into());
            }
            return Err(format!("上传校验失败 ({code}): {msg}").into());
        }
        let need_upload = check["needUpload"].as_bool().unwrap_or(true);
        let check_song_id = json_id_string(&check["songId"]);

        // Step 2: allocate NOS token
        let alloc = self.eapi_post(
            "/api/nos/token/alloc",
            obj(json!({
                "bucket": CLOUD_BUCKET,
                "ext": ext,
                "filename": cloud_file_name(path),
                "local": false,
                "nos_product": 3,
                "type": "audio",
                "md5": md5_hex,
            })),
        )?;
        let alloc_code = alloc["code"].as_i64().unwrap_or(0);
        if alloc_code != 200 {
            return Err(format!("申请上传令牌失败 ({alloc_code})").into());
        }
        let obj_key = alloc["result"]["objectKey"]
            .as_str()
            .ok_or("missing NOS objectKey")?
            .to_owned();
        let token = alloc["result"]["token"]
            .as_str()
            .ok_or("missing NOS token")?
            .to_owned();
        let resource_id = alloc["result"]["resourceId"].as_i64().unwrap_or(0);

        // Step 3: upload binary bytes to NOS if NetEase doesn't already have MD5
        if need_upload {
            let lbs_url =
                format!("https://wanproxy.127.net/lbs?version=1.0&bucketname={CLOUD_BUCKET}");
            let lbs: Value = serde_json::from_reader(ureq::get(&lbs_url).call()?.into_reader())?;
            let host = lbs["upload"]
                .as_array()
                .and_then(|arr| arr.first())
                .and_then(|v| v.as_str())
                .ok_or("无可用云盘上传节点")?;
            let upload_url = format!(
                "{}/{}/{}?offset=0&complete=true&version=1.0",
                host.trim_end_matches('/'),
                CLOUD_BUCKET,
                nos_key(&obj_key)
            );
            let file = File::open(path)?;
            let reader = ProgressReader {
                inner: file,
                sent: 0,
                total: size,
                last: Instant::now(),
                on_progress: &mut on_progress,
            };
            let agent = ureq::AgentBuilder::new()
                .timeout_connect(Duration::from_secs(15))
                .build();
            let resp = agent
                .post(&upload_url)
                .set("x-nos-token", &token)
                .set("Content-MD5", &md5_hex)
                .set("Content-Type", "audio/mpeg")
                .set("Content-Length", &size.to_string())
                .send(reader)?;
            if resp.status() != 200 {
                return Err(format!("上传文件失败：HTTP {}", resp.status()).into());
            }
        } else {
            on_progress(size, size);
        }

        // Step 4: register metadata (retry on 409 while NOS finishes indexing)
        let filename = path
            .file_name()
            .map(|n| n.to_string_lossy().into_owned())
            .unwrap_or_else(|| "song.mp3".into());
        let title = if meta.title.is_empty() {
            cloud_file_name(path)
        } else {
            meta.title
        };
        let artist = if meta.artist.is_empty() {
            "未知艺术家".into()
        } else {
            meta.artist
        };
        let album = if meta.album.is_empty() {
            "未知专辑".into()
        } else {
            meta.album
        };

        let mut final_song_id = String::new();
        for attempt in 0..CLOUD_INFO_TRIES {
            let info = self.eapi_post(
                "/api/upload/cloud/info/v2",
                obj(json!({
                    "md5": md5_hex,
                    "songid": check_song_id,
                    "filename": filename,
                    "song": title,
                    "album": album,
                    "artist": artist,
                    "bitrate": CLOUD_BITRATE,
                    "resourceId": resource_id,
                })),
            );
            match info {
                Ok(val) => {
                    let c = val["code"].as_i64().unwrap_or(0);
                    if c == 200 {
                        final_song_id = json_id_string(&val["songId"]);
                        break;
                    }
                    if c == 409 && attempt + 1 < CLOUD_INFO_TRIES {
                        thread::sleep(CLOUD_INFO_WAIT);
                        continue;
                    }
                    return Err(format!("登记云盘歌曲失败 ({c})").into());
                }
                Err(e) if attempt + 1 < CLOUD_INFO_TRIES => {
                    let _ = e;
                    thread::sleep(CLOUD_INFO_WAIT);
                }
                Err(e) => return Err(e),
            }
        }

        // Step 5: publish to user's private cloud
        let pub_res =
            self.eapi_post("/api/cloud/pub/v2", obj(json!({ "songid": final_song_id })))?;
        let pub_code = pub_res["code"].as_i64().unwrap_or(0);
        if pub_code != 200 && pub_code != 201 {
            return Err(format!("发布到云盘失败 ({pub_code})").into());
        }
        Ok(final_song_id.parse::<i64>().unwrap_or(0))
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    // NOS keys escape only the first slash, filenames strip spaces/dots, and lofty extracts tags from fixtures.
    #[test]
    fn cloud_upload_helpers_and_tags() {
        assert_eq!(nos_key("obj/dir/track 1.flac"), "obj%2Fdir/track%201.flac");
        assert_eq!(cloud_file_name(Path::new("My Song.v2.flac")), "MySong_v2");
        assert_eq!(cloud_ext(Path::new("TEST.FLAC")), "flac");

        let sample =
            Path::new(env!("CARGO_MANIFEST_DIR")).join("../../tests/fixtures/local/tagged.m4a");
        if sample.exists() {
            let meta = CloudUploadMeta::from_path(&sample);
            assert!(!meta.title.is_empty());
        }
    }
}
