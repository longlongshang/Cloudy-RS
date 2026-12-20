//! Optional word timings for catalog songs. Requests use a fresh anonymous
//! agent so no account headers, cookies or local paths go to lyric providers.
use crate::eapi::percent_encode;
use cloudy_core::lyrics::Timeline;
use cloudy_storage::session::SavedTrack;
use serde_json::Value;
use std::{
    io::Read,
    time::{Duration, Instant},
};

const BASES: [&str; 3] = [
    "https://raw.githubusercontent.com/amll-dev/amll-ttml-db/main/ncm-lyrics/",
    "https://gh-proxy.com/https://raw.githubusercontent.com/amll-dev/amll-ttml-db/main/ncm-lyrics/",
    "https://ghfast.top/https://raw.githubusercontent.com/amll-dev/amll-ttml-db/main/ncm-lyrics/",
];
const KUGOU: &str = "https://lyrics.kugou.com";
const LIMIT: u64 = 4 << 20;

enum Reply {
    Data(Vec<u8>),
    Missing,
    Retry,
}

pub fn find(
    track: &SavedTrack,
    reference: &Timeline,
    current: impl Fn() -> bool,
) -> Option<Timeline> {
    if !current() {
        return None;
    }
    let deadline = Instant::now() + Duration::from_secs(10);
    let agent = ureq::AgentBuilder::new().https_only(true).build();
    lookup(track, reference, |url| {
        let remaining = deadline.checked_duration_since(Instant::now())?;
        if !current() || remaining.is_zero() {
            return None;
        }
        let response = agent
            .get(url)
            .timeout(remaining.min(Duration::from_secs(8)))
            .set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64)")
            .call();
        Some(match response {
            Ok(r) if r.status() == 200 => {
                let mut data = vec![];
                if r.into_reader()
                    .take(LIMIT + 1)
                    .read_to_end(&mut data)
                    .is_ok()
                    && data.len() <= LIMIT as usize
                {
                    Reply::Data(data)
                } else {
                    Reply::Retry
                }
            }
            Err(ureq::Error::Status(403 | 429 | 500..=599, _)) | Err(ureq::Error::Transport(_)) => {
                Reply::Retry
            }
            _ => Reply::Missing,
        })
    })
}

fn lookup(
    track: &SavedTrack,
    reference: &Timeline,
    mut fetch: impl FnMut(&str) -> Option<Reply>,
) -> Option<Timeline> {
    if track.local_path.is_some() || track.id <= 0 || !reference.wants_words() {
        return None;
    }
    for base in BASES {
        match fetch(&format!("{base}{}.ttml", track.id))? {
            Reply::Retry => continue,
            Reply::Missing => break,
            Reply::Data(bytes) => {
                if let Ok(text) = std::str::from_utf8(&bytes)
                    && let Some(t) = Timeline::from_ttml(text).with_reference(reference)
                {
                    return Some(t);
                }
                break;
            }
        }
    }
    if track.title.trim().is_empty() || track.duration_ms == 0 {
        return None;
    }
    let keyword = if track.artist.is_empty() {
        track.title.clone()
    } else {
        format!("{} - {}", track.artist, track.title)
    };
    let url = format!(
        "{KUGOU}/search?ver=1&man=yes&client=pc&keyword={}&duration={}&hash=",
        percent_encode(&keyword),
        track.duration_ms
    );
    let Reply::Data(raw) = fetch(&url)? else {
        return None;
    };
    let search: Value = serde_json::from_slice(&raw).ok()?;
    let (id, key) = pick(search.get("candidates")?.as_array()?, track)?;
    let url = format!(
        "{KUGOU}/download?ver=1&client=pc&id={}&accesskey={}&fmt=krc&charset=utf8",
        percent_encode(id),
        percent_encode(key)
    );
    let Reply::Data(raw) = fetch(&url)? else {
        return None;
    };
    let reply: Value = serde_json::from_slice(&raw).ok()?;
    let mut timeline = Timeline::from_krc_response(reply.get("content")?.as_str()?);
    if timeline
        .0
        .first()
        .is_some_and(|l| l.text.contains(" - ") && fold(&l.text).contains(&fold(&track.title)))
    {
        timeline.0.remove(0);
    }
    for line in &mut timeline.0 {
        if line.translation.contains("翻译由") || line.translation.contains("大模型") {
            line.translation.clear();
        }
    }
    if !timeline.uneven() {
        return None;
    }
    timeline.with_reference(reference)
}

fn fold(s: &str) -> String {
    let end = s
        .find(['(', '（', '[', '【'])
        .filter(|&i| i > 0)
        .unwrap_or(s.len());
    s[..end]
        .chars()
        .filter(|c| c.is_alphanumeric())
        .flat_map(char::to_lowercase)
        .collect()
}

fn featured(title: &str) -> &str {
    for (i, ch) in title.char_indices() {
        if !ch.is_whitespace() && !"（([【".contains(ch) {
            continue;
        }
        let tail = &title[i + ch.len_utf8()..];
        for prefix in ["feat.", "ft.", "featuring"] {
            let Some(head) = tail.get(..prefix.len()) else {
                continue;
            };
            if head.eq_ignore_ascii_case(prefix) {
                let rest = &tail[head.len()..];
                if prefix == "featuring" && !rest.starts_with(char::is_whitespace) {
                    continue;
                }
                return rest
                    .split(['(', ')', '（', '）', '[', ']', '【', '】'])
                    .next()
                    .unwrap_or_default();
            }
        }
    }
    ""
}

fn pick<'a>(items: &'a [Value], track: &SavedTrack) -> Option<(&'a str, &'a str)> {
    let name = fold(&track.title);
    let artists: Vec<_> = [track.artist.as_str(), featured(&track.title)]
        .into_iter()
        .flat_map(|s| s.split(['、', '/', '／', '&', '＆', ',', '，', ';', '；']))
        .map(fold)
        .filter(|s| !s.is_empty())
        .collect();
    items.iter().find_map(|item| {
        let id = item.get("id")?.as_str()?;
        let key = item.get("accesskey")?.as_str()?;
        if key.is_empty()
            || id.is_empty()
            || item.get("duration")?.as_u64()?.abs_diff(track.duration_ms) > 3000
            || fold(item.get("song")?.as_str()?) != name
        {
            return None;
        }
        let singer = fold(
            item.get("singer")
                .and_then(Value::as_str)
                .unwrap_or_default(),
        );
        if !track.artist.is_empty()
            && !singer.is_empty()
            && !artists.iter().any(|a| singer.contains(a))
        {
            return None;
        }
        Some((id, key))
    })
}

#[cfg(test)]
mod tests {
    use super::*;
    use serde_json::json;

    fn track() -> SavedTrack {
        SavedTrack {
            id: 42,
            title: "晴天 (feat. ねんね)".into(),
            artist: "周杰伦".into(),
            duration_ms: 269000,
            ..Default::default()
        }
    }

    // A missing AMLL file is final across mirrors. The next provider must check artist and duration.
    #[test]
    fn fallback_matches_track() {
        let mut calls = vec![];
        let t = lookup(&track(), &Timeline::from_text("[00:01]晴天"), |url| {
            calls.push(url.to_owned());
            Some(if url.ends_with(".ttml") {
                Reply::Missing
            } else if url.contains("/search?") {
                Reply::Data(json!({"candidates":[
                    {"id":"1","accesskey":"k","duration":269000,"song":"晴天","singer":"别人"},
                    {"id":"2","accesskey":"k","duration":280000,"song":"晴天","singer":"周杰伦"},
                    {"id":"3","accesskey":"k","duration":269010,"song":"晴 天","singer":"ねんね"}
                ]}).to_string().into_bytes())
            } else {
                Reply::Data(br#"{"content":"a3JjMTjb6kFqAkSX4AYEonvjvlhydbBG7kmo848w9R/45GiY2hC478Son19KLrFUtWpuC1ZJrA=="}"#.to_vec())
            })
        });
        assert!(t.unwrap().uneven());
        assert_eq!(calls.len(), 3);
        assert!(calls[2].contains("&id=3&"));
    }

    // The lookup stops after an accepted version, retaining the original translation and reading.
    #[test]
    fn retry_then_merge() {
        let base = Timeline::build("[00:04]Hi", "[00:04]你好", "", "[00:04]hai");
        let mut n = 0;
        let t = lookup(&track(), &base, |_| {
            n += 1;
            Some(if n == 1 {
                Reply::Retry
            } else {
                Reply::Data(br#"<tt><p><span begin="1s" end="2s">hi</span></p></tt>"#.to_vec())
            })
        })
        .unwrap();
        assert_eq!(n, 2);
        assert_eq!(t.0[0].translation, "你好");
        assert_eq!(t.0[0].roman, "hai");
    }

    // A wrong song cannot steal translations, and local filenames must never reach the providers.
    #[test]
    fn reject_other_recordings_and_local_files() {
        let reference =
            Timeline::from_text("[00:01]甲\n[00:02]乙\n[00:03]丙\n[00:04]丁\n[00:05]戊\n[00:06]己");
        let wrong = Timeline::from_text("[1000,500](1000,500,0)wrong");
        assert!(wrong.with_reference(&reference).is_none());
        let mut local = track();
        local.local_path = Some("private.mp3".into());
        assert!(lookup(&local, &reference, |_| panic!("unexpected network request")).is_none());
    }
}
