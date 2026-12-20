use super::Line;

/// A word's boundaries in UTF-16 units, as used by both text renderers.
/// The actual glyph widths come from the layout, never the character count.
#[derive(Clone, Copy, Debug, Default, PartialEq)]
pub struct Sweep {
    pub start: usize,
    pub end: usize,
    pub fraction: f32,
}

impl Sweep {
    pub fn width(self, offset: impl Fn(usize) -> f32) -> f32 {
        let left = offset(self.start);
        left + (offset(self.end) - left) * self.fraction
    }
}

impl Line {
    /// An overlap ends at the next onset. Silence holds the last syllable
    /// at full brightness up to the start of the next one.
    pub fn sung_at(&self, at: i64) -> Option<(usize, f32)> {
        let i = self
            .words
            .iter()
            .take_while(|w| at >= w.start)
            .count()
            .checked_sub(1)?;
        let word = &self.words[i];
        let end = self
            .words
            .get(i + 1)
            .filter(|n| n.start >= word.start)
            .map_or(word.end, |n| n.start.min(word.end));
        let fraction = if at >= end || end <= word.start {
            1.
        } else {
            at.abs_diff(word.start) as f64 / end.abs_diff(word.start) as f64
        };
        Some((i, fraction as f32))
    }

    /// Untimed lines illuminate as a unit. Before the first word, timed
    /// lines have no illuminated glyphs even if the line has begun.
    pub fn sweep(&self, at: i64) -> Option<Sweep> {
        if !self.timed || self.words.is_empty() {
            return None;
        }
        let Some((i, fraction)) = self.sung_at(at) else {
            return Some(Sweep::default());
        };
        let mut leading = true;
        let mut offset = 0;
        for w in &self.words[..i] {
            let s = if leading {
                w.text.trim_start()
            } else {
                &w.text
            };
            if !s.is_empty() {
                leading = false;
            }
            offset += s.encode_utf16().count();
        }
        let word = &self.words[i].text;
        let ink =
            if leading { word.trim_start() } else { word }.trim_end_matches([' ', '\t', '　']);
        Some(Sweep {
            start: offset,
            end: offset + ink.encode_utf16().count(),
            fraction,
        })
    }
}

#[cfg(test)]
mod tests {
    use crate::lyrics::{MS, Timeline};
    // Overlaps, holds and zero-length words have the same cutoffs as Cloudy's SungAt.
    #[test]
    fn overlap_and_gap() {
        let lines =
            Timeline::from_text("[1000,1600](1000,400,0)a(1600,400,0)b(1900,700,0)c(2600,0,0)d");
        let line = &lines.0[0];
        assert_eq!(line.sung_at(999 * MS), None);
        for (at, index, f) in [
            (1000, 0, 0.),
            (1100, 0, 0.25),
            (1500, 0, 1.),
            (1750, 1, 0.5),
            (1900, 2, 0.),
            (2250, 2, 0.5),
            (2600, 3, 1.),
        ] {
            assert_eq!(line.sung_at(at * MS), Some((index, f)));
        }
    }
    // Emoji use two code units, and a trailing full-width space takes no time from its word.
    #[test]
    fn glyph_boundaries() {
        let lines = Timeline::from_text("[00:01]<00:01>🎵　<00:02>晚<00:03>");
        let first = lines.0[0].sweep(1500 * MS).unwrap();
        assert_eq!(first.width(|i| [0., 0., 24., 35., 50.][i]), 12.);
        assert_eq!(lines.0[0].sweep(2500 * MS).unwrap().start, 3);
    }
}
