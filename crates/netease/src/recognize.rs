//! Pure-Rust NetEase Cloud Music audio recognition client (`/api/music/audio/match`):
//! encrypts `cloudy_core::afp` zlib payloads with AES-128-ECB and parses matched tracks
//! with start-offset consistency checking (`settle_starts`).
use crate::{Result, Track};
use aes::{
    Aes128,
    cipher::{BlockEncrypt, KeyInit, generic_array::GenericArray},
};
use serde_json::Value;
use std::{collections::HashSet, time::Duration};

const AFP_AES_KEY: &[u8; 16] = b"4B97221F27F02907";
const MATCH_URL: &str = "https://interface.music.163.com/api/music/audio/match";
const STARTS_APART: Duration = Duration::from_secs(2);

#[derive(Clone, Debug)]
pub struct RecognizedSong {
    pub track: Track,
    pub start: Option<Duration>,
}

/// Encrypts a zlib-compressed AFP payload with PKCS#7 padding + AES-128-ECB and Base64 encodes it.
pub fn encrypt_afp_base64(zlib_payload: &[u8]) -> String {
    let pad = 16 - (zlib_payload.len() % 16);
    let mut data = Vec::with_capacity(zlib_payload.len() + pad);
    data.extend_from_slice(zlib_payload);
    data.resize(zlib_payload.len() + pad, pad as u8);

    let cipher = Aes128::new(GenericArray::from_slice(AFP_AES_KEY));
    for chunk in data.as_chunks_mut::<16>().0 {
        cipher.encrypt_block(GenericArray::from_mut_slice(chunk));
    }
    base64_encode(&data)
}

fn base64_encode(bytes: &[u8]) -> String {
    const TABLE: &[u8; 64] = b"ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/";
    let mut out = String::with_capacity(bytes.len().div_ceil(3) * 4);
    for chunk in bytes.chunks(3) {
        let b0 = chunk[0];
        let b1 = if chunk.len() > 1 { chunk[1] } else { 0 };
        let b2 = if chunk.len() > 2 { chunk[2] } else { 0 };
        out.push(TABLE[(b0 >> 2) as usize] as char);
        out.push(TABLE[(((b0 & 0x03) << 4) | (b1 >> 4)) as usize] as char);
        if chunk.len() > 1 {
            out.push(TABLE[(((b1 & 0x0f) << 2) | (b2 >> 6)) as usize] as char);
        } else {
            out.push('=');
        }
        if chunk.len() > 2 {
            out.push(TABLE[(b2 & 0x3f) as usize] as char);
        } else {
            out.push('=');
        }
    }
    out
}

fn random_uuid() -> String {
    let a = fastrand::u32(..);
    let b = fastrand::u16(..);
    let c = (fastrand::u16(..) & 0x0fff) | 0x4000;
    let d = (fastrand::u16(..) & 0x3fff) | 0x8000;
    let e = fastrand::u64(..) & 0x0000_ffff_ffff_ffff;
    format!("{a:08x}-{b:04x}-{c:04x}-{d:04x}-{e:012x}")
}

/// Fingerprints mono PCM locally via `cloudy_core::afp` and queries NetEase's audio-match API.
pub fn recognize_pcm(pcm: &[f32], sample_rate: u32) -> Result<Vec<RecognizedSong>> {
    let (zlib_payload, form_duration) =
        cloudy_core::afp::extract_adaptive_zlib(pcm, sample_rate, 0.0, 0.0)?;
    let rawdata = encrypt_afp_base64(&zlib_payload);
    let session = random_uuid();
    let dur_str = form_duration.to_string();

    let agent = ureq::AgentBuilder::new()
        .timeout(Duration::from_secs(10))
        .build();
    let resp = agent
        .post(MATCH_URL)
        .set("accept", "*/*")
        .set("accept-language", "zh-CN,zh-TW;q=0.9,zh;q=0.8")
        .set("cache-control", "no-cache")
        .set("pragma", "no-cache")
        .send_form(&[
            ("sessionId", session.as_str()),
            ("algorithmCode", "shazam_v2"),
            ("duration", dur_str.as_str()),
            ("rawdata", rawdata.as_str()),
            ("times", "2"),
            ("decrypt", "1"),
        ])?;
    let val: Value = serde_json::from_reader(resp.into_reader())?;
    parse_match_response(&val)
}

pub fn parse_match_response(val: &Value) -> Result<Vec<RecognizedSong>> {
    let code = val["code"].as_i64().unwrap_or(0);
    if code != 200 {
        return Err(format!("听歌识曲服务返回错误 ({code})").into());
    }
    let Some(arr) = val["data"]["result"].as_array() else {
        return Ok(Vec::new());
    };
    let mut results = Vec::new();
    let mut seen = HashSet::new();
    for item in arr {
        let song_v = &item["song"];
        let id = song_v["id"].as_i64().unwrap_or(0);
        let name = song_v["name"].as_str().unwrap_or("");
        if id <= 0 || name.is_empty() || !seen.insert(id) {
            continue;
        }
        let mut track: Track = serde_json::from_value(song_v.clone()).unwrap_or_default();
        if track.id == 0 {
            track.id = id;
        }
        if track.name.is_empty() {
            track.name = name.to_owned();
        }
        if track.duration_ms == 0 {
            track.duration_ms = song_v["duration"].as_u64().unwrap_or(0);
        }
        let start = item["startTime"]
            .as_i64()
            .map(|ms| ms.max(0) as u64)
            .filter(|&ms| track.duration_ms == 0 || ms < track.duration_ms)
            .map(Duration::from_millis);
        results.push(RecognizedSong { track, start });
        if results.len() == 3 {
            break;
        }
    }
    settle_starts(&mut results);
    Ok(results)
}

fn settle_starts(results: &mut [RecognizedSong]) {
    let mut lo = Duration::MAX;
    let mut hi = Duration::ZERO;
    let mut count = 0usize;
    for r in results.iter() {
        if let Some(s) = r.start {
            lo = lo.min(s);
            hi = hi.max(s);
            count += 1;
        }
    }
    if count >= 2 && hi.saturating_sub(lo) > STARTS_APART {
        for r in results.iter_mut() {
            r.start = None;
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use serde_json::json;

    // AFP encryption produces valid block-aligned Base64, and disagreeing match offsets are cleared.
    #[test]
    fn encrypt_and_settle_starts() {
        let b64 = encrypt_afp_base64(b"hello-afp-payload");
        assert!(b64.len() >= 40 && b64.len().is_multiple_of(4));

        let resp = json!({
            "code": 200,
            "data": {
                "result": [
                    { "startTime": 10000, "song": { "id": 1, "name": "Song A", "duration": 200000 } },
                    { "startTime": 50000, "song": { "id": 2, "name": "Song B", "duration": 200000 } }
                ]
            }
        });
        let matches = parse_match_response(&resp).unwrap();
        assert_eq!(matches.len(), 2);
        assert!(matches[0].start.is_none() && matches[1].start.is_none());
    }
}
