//! Parse Cloudy's LRC and NetEase YRC into spans of the original UTF-8.
//! A row is followed by its word records. Times are nanoseconds.
mod sources;
mod sung;
mod timeline;
pub use sung::Sweep;
pub use timeline::{Line, Timeline, Word, spread};
#[repr(C)]
#[derive(Clone, Copy, Default, Debug, PartialEq, Eq)]
pub struct Mark {
    pub start: i64,
    pub end: i64,
    pub offset: u32,
    pub length: u32,
    pub words: u32,
    pub spaces: u32,
}

const SECOND: i64 = 1_000_000_000;
const MS: i64 = 1_000_000;

fn digits(s: &str) -> Option<(&str, &str)> {
    let n = s
        .as_bytes()
        .iter()
        .take_while(|b| b.is_ascii_digit())
        .count();
    (n != 0).then(|| s.split_at(n))
}

// The Go parser uses Atoi (saturating on overflow) and time.Duration
// arithmetic. Keep the same behavior even for broken timestamps.
fn number(s: &str) -> i64 {
    s.parse().unwrap_or(i64::MAX)
}

fn stamp(s: &str) -> Option<(i64, &str)> {
    clock(s, ']')
}

fn clock(s: &str, close: char) -> Option<(i64, &str)> {
    let (min, s) = digits(s)?;
    let (sec, mut s) = digits(s.strip_prefix(':')?)?;
    let mut frac = 0;
    if let Some(tail) = s.strip_prefix(['.', ':']) {
        let (f, tail) = digits(tail)?;
        frac = number(f).wrapping_mul(SECOND);
        for _ in 0..f.len().min(19) {
            frac /= 10;
        }
        s = tail;
    }
    let at = number(min)
        .wrapping_mul(60 * SECOND)
        .wrapping_add(number(sec).wrapping_mul(SECOND))
        .wrapping_add(frac);
    Some((at, s.strip_prefix(close)?))
}

/// Each time on a row carries the text after its last valid time.
pub fn lrc(input: &str, out: &mut [Mark]) -> Option<usize> {
    let mut count = 0;
    let mut base = 0;
    for raw in input.split('\n') {
        let first = count;
        let mut body = "";
        for (i, _) in raw.match_indices('[') {
            if let Some((start, rest)) = stamp(&raw[i + 1..]) {
                *out.get_mut(count)? = Mark {
                    start,
                    ..Mark::default()
                };
                count += 1;
                body = rest;
            }
        }
        let text = body.trim_start();
        for row in &mut out[first..count] {
            row.offset = (base + raw.len() - text.len()).try_into().ok()?;
            row.length = text.trim_end().len().try_into().ok()?;
        }
        base += raw.len() + 1;
    }
    Some(count)
}

fn interval(s: &str, word: bool) -> Option<(i64, i64, &str)> {
    let (start, rest) = digits(s)?;
    let (duration, rest) = digits(rest.strip_prefix(',')?)?;
    let body = if word {
        let (_, rest) = digits(rest.strip_prefix(',')?)?;
        rest.strip_prefix(')')?
    } else {
        rest.strip_prefix(']')?
    };
    let start = number(start).wrapping_mul(MS);
    Some((
        start,
        start.wrapping_add(number(duration).wrapping_mul(MS)),
        body,
    ))
}

/// Only YRC lines with at least one sung word survive. Empty or whitespace
/// markers append one ASCII space to the preceding word, including at EOF.
pub fn yrc(input: &str, out: &mut [Mark]) -> Option<usize> {
    let mut count = 0;
    let mut base = 0;
    for raw in input.split('\n') {
        let line_end = base + raw.len();
        base = line_end + 1;
        let Some((start, end, body)) = raw.strip_prefix('[').and_then(|s| interval(s, false))
        else {
            continue;
        };
        let row = count;
        let mut cursor = line_end - body.len();
        for (i, part) in body.split('(').enumerate() {
            cursor += part.len();
            let part_end = cursor;
            cursor += 1;
            if i == 0 {
                continue;
            }
            let Some((start, end, word)) = interval(part, true) else {
                continue;
            };
            if word.trim().is_empty() {
                if count > row {
                    out[count - 1].spaces = out[count - 1].spaces.checked_add(1)?;
                }
                continue;
            }
            if count == row {
                count += 1; // reserve the line before the first word
            }
            *out.get_mut(count)? = Mark {
                start,
                end,
                offset: (part_end - word.len()).try_into().ok()?,
                length: word.len().try_into().ok()?,
                ..Mark::default()
            };
            count += 1;
        }
        if count > row {
            out[row] = Mark {
                start,
                end,
                words: (count - row - 1).try_into().ok()?,
                ..Mark::default()
            };
        }
    }
    Some(count)
}

#[cfg(test)]
mod tests {
    use super::*;

    // A malformed bracket must not hide later valid times or eat body text.
    #[test]
    fn several_times_and_utf8() {
        let s = "[ti:title]\n[bad[0:01:23][1:02.125]  雨 [x]\r\n[0:3]";
        let mut m = [Mark::default(); 3];
        assert_eq!(lrc(s, &mut m), Some(3));
        assert_eq!([m[0].start, m[1].start], [1230 * MS, 62125 * MS]);
        for row in &m[..2] {
            assert_eq!(
                &s[row.offset as usize..(row.offset + row.length) as usize],
                "雨 [x]"
            );
        }
        assert_eq!(m[2].length, 0);
    }

    // YRC credits, malformed pieces and whitespace should not shift word spans.
    #[test]
    fn yrc_preserves_timings() {
        let s = "credit\n[2,90](0,1,0) (2,17,0)歌(19,2,1) (bad(21,12,0)曲\n[99,1](99,1,0) ";
        let mut m = [Mark::default(); 3];
        assert_eq!(yrc(s, &mut m), Some(3));
        assert_eq!((m[0].words, m[0].end), (2, 92 * MS));
        assert_eq!((m[1].spaces, m[1].end), (1, 19 * MS));
        assert_eq!(&s[m[2].offset as usize..][..m[2].length as usize], "曲");
        assert_eq!(yrc(s, &mut m[..2]), None);
    }
}
