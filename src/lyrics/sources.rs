//! Additional timed lyric formats, shared by local files and remote lookups.
use super::{Line, MS, Timeline, Word};
use base64::{Engine, engine::general_purpose::STANDARD};
use flate2::read::ZlibDecoder;
use std::{io::Read, time::Duration};

const LIMIT: usize = 4 << 20;
// Kugou's fixed file-format mask, applied to the compressed payload.
const KRC_MASK: [u8; 16] = [
    64, 71, 97, 119, 94, 50, 116, 71, 81, 54, 49, 45, 206, 210, 110, 105,
];

fn time(s: &str) -> Option<i64> {
    let s = s.trim();
    let mut parts = s.strip_suffix('s').unwrap_or(s).split(':');
    let mut secs = 0.;
    for part in parts.by_ref().take(3) {
        secs = secs * 60. + part.parse::<f64>().ok()?;
    }
    if parts.next().is_some() {
        return None;
    }
    Duration::try_from_secs_f64(secs)
        .ok()?
        .as_nanos()
        .try_into()
        .ok()
}

fn finish(line: &mut Line) {
    line.words.retain(|w| !w.text.is_empty());
    let mut text = String::new();
    for w in &line.words {
        text.push_str(&w.text);
    }
    line.text = text.trim().to_owned();
}

// TTML permits spans around other spans. Walk descendants iteratively so
// nested emphasis inside a syllable remains part of the same word.
fn ttml_line(p: roxmltree::Node<'_, '_>) -> Line {
    let mut line = Line {
        start: p.attribute("begin").and_then(time).unwrap_or_default(),
        end: p.attribute("end").and_then(time).unwrap_or_default(),
        timed: true,
        ..Default::default()
    };
    let mut skip = None;
    let mut translation = None;
    let mut in_word = None;
    enum Edge<T> {
        Open(T),
        Close(T),
    }
    use Edge::*;
    let mut pending = vec![Close(p)];
    pending.extend(p.children().rev().map(Open));
    while let Some(edge) = pending.pop() {
        if let Open(n) = &edge
            && skip.is_none()
            && n.is_element()
            && !n.has_tag_name("p")
        {
            pending.push(Close(*n));
            pending.extend(n.children().rev().map(Open));
        }
        match edge {
            Close(n) => {
                if skip == Some(n) {
                    skip = None;
                }
                if translation == Some(n) {
                    translation = None;
                }
                if in_word == Some(n) {
                    in_word = None;
                }
            }
            Open(_) if skip.is_some() => (),
            Open(n) if n.is_text() => {
                let text = n.text().unwrap_or_default();
                if translation.is_some() {
                    line.translation.push_str(text);
                } else if let Some(w) = line.words.last_mut() {
                    if in_word.is_some() || !text.trim().is_empty() {
                        w.text.push_str(text);
                    } else if !w.text.ends_with(' ') {
                        w.text.push(' ');
                    }
                }
            }
            Open(n) if n.has_tag_name("span") => {
                let role = n
                    .attributes()
                    .find(|a| a.name() == "role")
                    .map(|r| r.value());
                match role {
                    Some("x-bg" | "x-roman") => skip = Some(n),
                    Some("x-translation") if translation.is_none() => translation = Some(n),
                    _ if translation.is_none() && in_word.is_none() => {
                        if let (Some(start), Some(end)) = (
                            n.attribute("begin").and_then(time),
                            n.attribute("end").and_then(time),
                        ) {
                            line.words.push(Word {
                                start,
                                end,
                                text: String::new(),
                            });
                            in_word = Some(n);
                        }
                    }
                    _ => (),
                }
            }
            _ => (),
        }
    }
    finish(&mut line);
    line.translation = line.translation.trim().to_owned();
    if let (Some(first), Some(last)) = (line.words.first(), line.words.last()) {
        if line.start == 0 || first.start < line.start {
            line.start = first.start;
        }
        line.end = line.end.max(last.end);
    }
    line
}

fn translations(encoded: &str) -> Option<Vec<String>> {
    let data = STANDARD.decode(encoded.trim()).ok()?;
    let value: serde_json::Value = serde_json::from_slice(&data).ok()?;
    let block = value
        .get("content")?
        .as_array()?
        .iter()
        .find(|v| v["type"].as_i64() == Some(1))?;
    block
        .get("lyricContent")?
        .as_array()?
        .iter()
        .map(|pieces| {
            let joined = pieces
                .as_array()?
                .iter()
                .map(|v| v.as_str())
                .collect::<Option<String>>()?;
            Some(joined.trim().to_owned())
        })
        .collect()
}

fn ms(value: &str) -> Option<i64> {
    if !value.bytes().all(|b| b.is_ascii_digit()) {
        return None;
    }
    value.parse::<i64>().ok()?.checked_mul(MS)
}

fn krc_line(s: &str) -> Option<Line> {
    let (timing, content) = s.strip_prefix('[')?.split_once(']')?;
    let (at, len) = timing.split_once(',')?;
    let start = ms(at)?;
    let mut line = Line {
        start,
        end: start.checked_add(ms(len)?)?,
        timed: true,
        ..Default::default()
    };
    for part in content.split('<').skip(1) {
        let Some((token, text)) = part.split_once('>') else {
            continue;
        };
        let mut fields = token.split(',');
        let (Some(offset), Some(length), Some(kind)) = (
            fields.next().and_then(ms),
            fields.next().and_then(ms),
            fields.next(),
        ) else {
            continue;
        };
        if fields.next().is_some()
            || kind.is_empty()
            || !kind.bytes().all(|b| b.is_ascii_digit())
            || text.is_empty()
        {
            continue;
        }
        let Some(start) = start.checked_add(offset) else {
            continue;
        };
        let Some(end) = start.checked_add(length) else {
            continue;
        };
        line.words.push(Word {
            text: text.to_owned(),
            start,
            end,
        });
    }
    finish(&mut line);
    Some(line)
}

impl Timeline {
    pub fn from_ttml(text: &str) -> Self {
        if text.len() > LIMIT {
            return Self::default();
        }
        let options = roxmltree::ParsingOptions {
            allow_dtd: false,
            nodes_limit: 200_000,
            ..Default::default()
        };
        let Ok(doc) = roxmltree::Document::parse_with_options(text, options) else {
            return Self::default();
        };
        let mut rows: Vec<_> = doc
            .descendants()
            .filter(|n| n.has_tag_name("p"))
            .map(ttml_line)
            .filter(|l| !l.text.is_empty())
            .collect();
        rows.sort_by_key(|l| l.start);
        Self(rows)
    }

    pub fn from_krc(text: &str) -> Self {
        if text.len() > LIMIT {
            return Self::default();
        }
        let mut trans = vec![];
        let mut rows = vec![];
        for s in text.trim_start_matches('\u{feff}').lines().map(str::trim) {
            if let Some((encoded, _)) = s.strip_prefix("[language:").and_then(|s| s.split_once(']'))
            {
                trans = translations(encoded).unwrap_or_default();
            } else if let Some(line) = krc_line(s) {
                rows.push(line);
            }
        }
        // An empty timed row still consumes its translation slot in the file.
        for (line, tr) in rows.iter_mut().zip(trans) {
            line.translation = tr;
        }
        rows.retain(|l| !l.text.is_empty());
        rows.sort_by_key(|l| l.start);
        Self(rows)
    }

    /// Accept a local binary .krc file or the decoded text variant.
    pub fn from_krc_bytes(bytes: &[u8]) -> Self {
        if bytes.len() > LIMIT {
            return Self::default();
        }
        let Some(packed) = bytes.strip_prefix(b"krc1") else {
            return std::str::from_utf8(bytes)
                .map(Self::from_krc)
                .unwrap_or_default();
        };
        let raw: Vec<u8> = packed
            .iter()
            .zip(KRC_MASK.iter().cycle())
            .map(|(a, b)| a ^ b)
            .collect();
        let mut text = String::new();
        if ZlibDecoder::new(&raw[..])
            .take((LIMIT + 1) as u64)
            .read_to_string(&mut text)
            .is_err()
        {
            return Self::default();
        }
        Self::from_krc(&text)
    }

    pub fn from_krc_response(encoded: &str) -> Self {
        if encoded.len() > LIMIT * 4 / 3 + 4 {
            return Self::default();
        }
        match STANDARD.decode(encoded.trim()) {
            Ok(bytes) if bytes.starts_with(b"krc1") => Self::from_krc_bytes(&bytes),
            _ => Self::default(),
        }
    }

    /// Reject a source that merely divides each line into equal intervals.
    pub fn uneven(&self) -> bool {
        let (mut checked, mut even) = (0, 0);
        for line in self.0.iter().filter(|l| l.words.len() >= 3) {
            checked += 1;
            let width = |w: &Word| w.end.saturating_sub(w.start);
            let first = width(&line.words[0]);
            if line.words[1..]
                .iter()
                .all(|w| first.abs_diff(width(w)) <= 20 * MS as u64)
            {
                even += 1;
            }
        }
        checked > 0 && even * 8 < checked * 7
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    // Nested formatting, spaces and translations survive, while backing vocals never become words.
    #[test]
    fn ttml_spans() {
        let t = Timeline::from_ttml(
            r#"<tt xmlns="urn:ttml" xmlns:ttm="urn:meta"><body>
          <p begin="00:20.686" end="00:22.46"><span begin="20.686s" end="20.904s">He<span>ll</span>o</span> <span begin="20.904" end="21.5">world</span><span ttm:role="x-bg"><span begin="21" end="22">ooh</span></span><span ttm:role="x-translation">你<span>好</span>世界</span><span ttm:role="x-roman">hi</span></p>
          <p><span begin="1:00:01.000" end="1:00:02.000">晚</span></p></body></tt>"#,
        );
        assert_eq!(t.0.len(), 2);
        let a = &t.0[0];
        assert_eq!(a.text, "Hello world");
        assert_eq!(a.translation, "你好世界");
        assert_eq!(
            (a.start, a.words[1].start, a.end),
            (20686 * MS, 20904 * MS, 22460 * MS)
        );
        assert_eq!(t.0[1].start, 3601000 * MS);
    }

    // Real KRC files use relative times, a compressed envelope and per-row translation slots.
    #[test]
    fn krc_payload() {
        use std::io::Write;
        let language=STANDARD.encode(r#"{"content":[{"type":0,"lyricContent":[["skip"]]},{"type":1,"lyricContent":[["空"],["故","事"]]}]}"#);
        let text = format!(
            "\u{feff}[language:{language}]\n[0,1000]\n[1000,1800]<0,500,0>故<500,700,0>事<1200,300,0>啊"
        );
        let mut z = flate2::write::ZlibEncoder::new(vec![], Default::default());
        z.write_all(text.as_bytes()).unwrap();
        let mut bytes = b"krc1".to_vec();
        bytes.extend(
            z.finish()
                .unwrap()
                .iter()
                .zip(KRC_MASK.iter().cycle())
                .map(|(a, b)| a ^ b),
        );
        let result = Timeline::from_krc_response(&STANDARD.encode(bytes));
        assert!(result.uneven());
        assert_eq!(result.0.len(), 1);
        assert_eq!(result.0[0].translation, "故事");
        assert_eq!(result.0[0].words[1].end, 2200 * MS);
        assert!(Timeline::from_krc_bytes(b"krc1invalid").0.is_empty());
    }
}
