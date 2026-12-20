//! Song-time model shared by the desktop and the player. All timestamps are
//! nanoseconds, including word boundaries between adjacent LRC lines.
use super::{MS, Mark, SECOND, clock, lrc, yrc};
use std::collections::HashMap;
use unicode_script::{Script, UnicodeScript};

const UNTIMED: i64 = 3600000 * SECOND;
#[derive(Debug, Default, Clone, PartialEq)]
pub struct Word {
    pub text: String,
    pub start: i64,
    pub end: i64,
}

#[derive(Debug, Default, Clone, PartialEq)]
pub struct Line {
    pub text: String,
    pub start: i64,
    pub end: i64,
    pub timed: bool,
    pub words: Vec<Word>,
    pub translation: String,
    pub roman: String,
}

#[derive(Default, Debug, Clone)]
pub struct Timeline(pub Vec<Line>);

impl Timeline {
    pub fn index(&self, at: i64) -> Option<usize> {
        self.0.partition_point(|l| l.start <= at).checked_sub(1)
    }
    pub fn plain(&self) -> bool {
        self.0.first().is_some_and(|l| l.start >= UNTIMED)
    }
    pub fn from_text(input: &str) -> Self {
        let text = input.trim().trim_start_matches('\u{feff}').trim();
        if text.starts_with('<') && text.contains("<span") {
            let t = Self::from_ttml(text);
            if !t.0.is_empty() {
                return t;
            }
        }
        if text.contains("]<") && text.contains(",0>") {
            let t = Self::from_krc(text);
            if !t.0.is_empty() {
                return t;
            }
        }
        if text.contains('(') {
            let rows = parse(text, true);
            if !rows.is_empty() {
                return Self(rows);
            }
        }
        let mut rows = parse(text, false);
        if !rows.is_empty() {
            for row in &mut rows {
                enhanced(row);
            }
            complete(&mut rows);
            return Self(rows);
        }
        let mut lines = Vec::<Line>::new();
        for line in text
            .replace("\r\n", "\n")
            .split(['\r', '\n'])
            .map(str::trim)
        {
            if line.is_empty() && lines.last().is_none_or(|l| l.text.is_empty()) {
                continue;
            }
            lines.push(Line {
                start: UNTIMED,
                end: UNTIMED,
                text: line.to_owned(),
                ..Default::default()
            });
        }
        Self(lines)
    }
    pub fn build(original: &str, translation: &str, word_timed: &str, roman: &str) -> Self {
        let mut rows = parse(word_timed, true);
        let mut timed = parse(original, false);
        complete(&mut timed);
        if rows.is_empty() {
            rows = std::mem::take(&mut timed);
        }
        let mut extra = parse(translation, false);
        let mut matches = vec![None; timed.len()];
        for (k, line) in extra.iter_mut().enumerate() {
            if line.text.is_empty() {
                continue;
            }
            if let Some(i) = nearest(&timed, line.start) {
                matches[i].get_or_insert(k);
            }
            if let Some(i) = nearest(&rows, line.start)
                && rows[i].translation.is_empty()
            {
                rows[i].translation = std::mem::take(&mut line.text);
            }
        }
        if !extra.is_empty() && !timed.is_empty() {
            for (k, j) in matches.into_iter().zip(align(&rows, &timed).pairs) {
                if let (Some(k), Some(j)) = (k, j)
                    && rows[j].translation.is_empty()
                {
                    rows[j].translation = std::mem::take(&mut extra[k].text);
                }
            }
        }
        for line in parse(roman, false) {
            if let Some(i) = nearest(&rows, line.start)
                && rows[i].roman.is_empty()
            {
                rows[i].roman = line.text;
            }
        }
        Self(rows)
    }

    /// Carry translations and romanizations across recordings of the same
    /// verse. Reject a remote transcript with fewer than a third of the
    /// original words matched, as in Cloudy's Agrees and KeepTranslations.
    pub fn with_reference(mut self, reference: &Self) -> Option<Self> {
        if self.0.is_empty() {
            return None;
        }
        let alignment = align(&self.0, &reference.0);
        if alignment.worded >= 6 && alignment.matched * 3 < alignment.worded {
            return None;
        }
        let replace = reference.0.iter().any(|l| !l.translation.is_empty());
        if replace {
            for row in &mut self.0 {
                row.translation.clear();
            }
        }
        for (src, dst) in reference.0.iter().zip(alignment.pairs) {
            let Some(j) = dst else {
                continue;
            };
            if replace {
                self.0[j].translation.clone_from(&src.translation);
            }
            if self.0[j].roman.is_empty() {
                self.0[j].roman.clone_from(&src.roman);
            }
        }
        Some(self)
    }

    pub fn wants_words(&self) -> bool {
        !self.0.is_empty() && !self.plain() && !self.0.iter().any(|l| l.timed)
    }
}

fn nearest(rows: &[Line], at: i64) -> Option<usize> {
    let next = rows.partition_point(|l| l.start < at);
    let prev = next
        .checked_sub(1)
        .map(|i| rows.partition_point(|l| l.start < rows[i].start));
    prev.into_iter()
        .chain([next])
        .filter(|&i| i < rows.len() && rows[i].start.abs_diff(at) < 1500 * MS as u64)
        .min_by_key(|&i| rows[i].start.abs_diff(at))
}

fn key(line: &Line) -> String {
    line.text
        .chars()
        .map(|c| {
            if ('！'..='～').contains(&c) {
                char::from_u32(c as u32 - 0xfee0).unwrap()
            } else {
                c
            }
        })
        .filter(|c| c.is_alphanumeric())
        .map(|c| c.to_lowercase().next().unwrap())
        .collect()
}

// Estimate upload offsets from unique verses. Match by words first, then by
// shifted time, reserving a destination at most once even in a repeated chorus.
struct Alignment {
    pairs: Vec<Option<usize>>,
    matched: usize,
    worded: usize,
}
fn align(to: &[Line], from: &[Line]) -> Alignment {
    let mut targets = HashMap::<String, Vec<usize>>::new();
    for (i, line) in to.iter().enumerate() {
        targets.entry(key(line)).or_default().push(i);
    }
    let source: Vec<_> = from.iter().map(key).collect();
    let mut counts = HashMap::new();
    for s in &source {
        *counts.entry(s).or_insert(0usize) += 1;
    }
    let mut gaps = vec![];
    for (i, s) in source.iter().enumerate() {
        if !s.is_empty()
            && counts[s] == 1
            && let Some(j) = targets.get(s)
            && j.len() == 1
        {
            gaps.push(to[j[0]].start.saturating_sub(from[i].start));
        }
    }
    gaps.sort_unstable();
    let offset = gaps.get(gaps.len() / 2).copied().unwrap_or_default();
    let mut pair = vec![None; from.len()];
    let mut matched = 0;
    let mut taken = vec![false; to.len()];
    for same in [true, false] {
        for (i, s) in source.iter().enumerate() {
            if pair[i].is_some() || (same && s.is_empty()) {
                continue;
            }
            let at = from[i].start.saturating_add(offset);
            let reach = if same { 5 * SECOND } else { 1500 * MS };
            let start = to.partition_point(|l| l.start < at.saturating_sub(reach));
            let end = to.partition_point(|l| l.start < at.saturating_add(reach));
            let best = (start..end)
                .filter(|&j| {
                    !taken[j]
                        && (!same || targets.get(s).is_some_and(|v| v.binary_search(&j).is_ok()))
                })
                .min_by_key(|&j| to[j].start.abs_diff(at));
            if let Some(j) = best
                && to[j].start.abs_diff(at) < reach as u64
            {
                taken[j] = true;
                pair[i] = Some(j);
                matched += usize::from(same);
            }
        }
    }
    Alignment {
        pairs: pair,
        matched,
        worded: source.iter().filter(|s| !s.is_empty()).count(),
    }
}

fn parse(text: &str, timed: bool) -> Vec<Line> {
    let n = text
        .bytes()
        .filter(|&b| b == b'[' || (timed && b == b'('))
        .count()
        .min(text.len() / 5);
    if n == 0 {
        return vec![];
    }
    let mut marks = vec![Mark::default(); n];
    let count = if timed {
        yrc(text, &mut marks)
    } else {
        lrc(text, &mut marks)
    }
    .unwrap_or_default();
    let mut iter = marks[..count].iter();
    let span = |m: &Mark| &text[m.offset as usize..m.offset as usize + m.length as usize];
    let mut rows = vec![];
    let mut budget = 16usize << 20;
    while let Some(m) = iter.next() {
        let mut line = Line {
            start: m.start,
            end: m.end,
            timed,
            ..Default::default()
        };
        if timed {
            for w in iter.by_ref().take(m.words as usize) {
                let mut word = span(w).to_owned();
                word.extend(std::iter::repeat_n(' ', w.spaces as usize));
                line.text.push_str(&word);
                line.words.push(Word {
                    start: w.start,
                    end: w.end,
                    text: word,
                });
            }
            line.text = line.text.trim().to_owned();
        } else {
            // A malformed line can repeat a long body under thousands of timestamps.
            if span(m).len() > budget {
                break;
            }
            budget -= span(m).len();
            line.text = span(m).to_owned();
        }
        rows.push(line);
    }
    rows.sort_by_key(|l| l.start);
    rows
}

fn enhanced(l: &mut Line) {
    let mut words: Vec<Word> = vec![];
    let mut start = l.start;
    let mut prev = 0;
    let mut found = false;
    for (i, _) in l.text.match_indices('<') {
        let Some((at, after)) = clock(&l.text[i + 1..], '>') else {
            continue;
        };
        let text = &l.text[prev..i];
        if !text.trim().is_empty() {
            words.push(Word {
                text: text.into(),
                start,
                end: at,
            });
        } else if !text.is_empty()
            && let Some(last) = words.last_mut()
        {
            last.text.push(' ');
        }
        start = at;
        prev = l.text.len() - after.len();
        found = true;
    }
    if !found {
        return;
    }
    if prev < l.text.len() {
        words.push(Word {
            text: l.text[prev..].into(),
            start,
            end: 0,
        });
    }
    if let Some(first) = words.first() {
        l.timed = true;
        l.start = l.start.min(first.start);
    }
    l.text = words
        .iter()
        .map(|w| w.text.as_str())
        .collect::<String>()
        .trim()
        .to_owned();
    l.words = words;
}

fn complete(lines: &mut Vec<Line>) {
    lines.retain(|l| !l.text.is_empty());
    lines.sort_by_key(|l| l.start);
    let mut next = i64::MAX;
    for line in lines.iter_mut().rev() {
        let end = next.min(line.start.saturating_add(6 * SECOND));
        if let Some(w) = line.words.last_mut() {
            if w.end == 0 {
                w.end = w.start.max(end);
            }
            line.end = w.end;
        } else {
            line.end = end;
            line.words = spread(&line.text, line.start, end);
        }
        next = line.start;
    }
}

pub fn spread(text: &str, start: i64, end: i64) -> Vec<Word> {
    let mut chunks = vec![];
    let mut current = String::new();
    for c in text.chars() {
        let cjk = matches!(
            c.script(),
            Script::Han | Script::Hiragana | Script::Katakana | Script::Hangul
        );
        if c.is_whitespace() || cjk {
            if !current.is_empty() {
                if !cjk {
                    current.push(' ');
                }
                chunks.push(std::mem::take(&mut current));
            }
            if cjk {
                chunks.push(c.to_string());
            }
        } else {
            current.push(c);
        }
    }
    if !current.is_empty() {
        chunks.push(current);
    }
    let total = chunks
        .iter()
        .map(|s| s.trim().chars().count())
        .sum::<usize>()
        .max(1);
    let span = (end.saturating_sub(start) as f64 * 0.85) as i64;
    let mut at = start;
    chunks
        .into_iter()
        .map(|text| {
            let width = span as i128 * text.trim().chars().count() as i128 / total as i128;
            let begin = at;
            at = at.saturating_add(width as i64);
            Word {
                text,
                start: begin,
                end: at,
            }
        })
        .collect()
}

#[cfg(test)]
mod tests {
    use super::*;
    // Karaoke tags can start earlier than the row; a trailing tag ends the final word.
    #[test]
    fn enhanced_and_plain() {
        let t =
            Timeline::from_text("[00:02]<00:01.2>Hello <00:02.3>你<00:03>\r\n[00:05]日本語 ABC");
        assert_eq!(t.index(1199 * MS), None);
        assert_eq!(t.index(1200 * MS), Some(0));
        assert_eq!(t.0[0].text, "Hello 你");
        assert_eq!(t.0[0].end, 3 * SECOND);
        assert_eq!(t.0[1].words.len(), 4);
        let plain = Timeline::from_text("one\r\ntwo\n\nthree");
        assert!(plain.plain());
        assert_eq!(plain.0.len(), 4);
        assert_eq!(plain.index(100 * SECOND), None);
    }
    // A translated verse remains attached when YRC and LRC begin several seconds apart.
    #[test]
    fn offset_translation() {
        let t = Timeline::build(
            "[00:04]Ｈi！\n[00:12]bye",
            "[00:04]你好\n[00:12]再见",
            "[1000,2500](1000,500,0)hi\n[9000,1200](9000,500,0)Bye",
            "[00:01]hai",
        );
        assert_eq!(t.0[0].translation, "你好");
        assert_eq!(t.0[1].translation, "再见");
        assert_eq!(t.0[0].roman, "hai");
        assert_eq!(t.0[0].words[0].end, 1500 * MS);
    }
}
