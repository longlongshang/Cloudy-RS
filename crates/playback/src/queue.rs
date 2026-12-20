//! The order shown by Now Playing is independent of the original track list.
use std::collections::HashSet;

#[derive(Default, Clone, Copy, PartialEq, Eq, Debug)]
pub enum Mode {
    #[default]
    Order,
    Loop,
    One,
    Shuffle,
}

#[derive(Clone, Debug)]
pub struct Queue<T> {
    tracks: Vec<T>,
    order: Vec<usize>,
    at: usize,
    mode: Mode,
}

impl<T> Queue<T> {
    pub fn new(tracks: Vec<T>) -> Self {
        Self {
            order: (0..tracks.len()).collect(),
            tracks,
            at: 0,
            mode: Mode::Order,
        }
    }

    pub fn items(&self) -> impl ExactSizeIterator<Item = &T> {
        self.order.iter().map(|&id| &self.tracks[id])
    }
    pub fn tracks(&self) -> &[T] {
        &self.tracks
    }
    pub fn order(&self) -> &[usize] {
        &self.order
    }
    /// Restore a permutation without shuffling it a second time. A session
    /// predating separate play order stored the sequence directly in tracks.
    pub fn restore(tracks: Vec<T>, order: Vec<usize>, at: usize, mode: Mode) -> Option<Self> {
        if at >= tracks.len() {
            return None;
        }
        if order.is_empty() {
            let mut queue = Self::new(tracks);
            queue.at = at;
            queue.set_mode(mode);
            return Some(queue);
        }
        if tracks.len() != order.len() {
            return None;
        }
        let mut seen = vec![false; tracks.len()];
        for &i in &order {
            if std::mem::replace(seen.get_mut(i)?, true) {
                return None;
            }
        }
        Some(Self {
            tracks,
            order,
            at,
            mode,
        })
    }
    pub fn cursor(&self) -> Option<usize> {
        (!self.order.is_empty()).then_some(self.at)
    }
    pub fn current(&self) -> Option<&T> {
        self.order.get(self.at).map(|&id| &self.tracks[id])
    }
    pub fn current_mut(&mut self) -> Option<&mut T> {
        let i = *self.order.get(self.at)?;
        self.tracks.get_mut(i)
    }
    pub fn mode(&self) -> Mode {
        self.mode
    }
    pub fn set_mode(&mut self, mode: Mode) {
        if let Some(&id) = self.order.get(self.at) {
            if mode == Mode::Shuffle && self.mode != mode {
                self.order.swap(0, self.at);
                fastrand::shuffle(&mut self.order[1..]);
                self.at = 0;
            } else if mode != Mode::Shuffle && self.mode == Mode::Shuffle {
                self.order = (0..self.tracks.len()).collect();
                self.at = id;
            }
        }
        self.mode = mode;
    }
    pub fn jump(&mut self, row: usize) -> bool {
        if row >= self.order.len() {
            return false;
        }
        self.at = row;
        true
    }
    /// Manual previous/next wrap even in order and single-track repeat modes.
    pub fn step(&mut self, back: bool) -> bool {
        let n = self.order.len();
        if n == 0 {
            return false;
        }
        self.at = if back {
            (self.at + n - 1) % n
        } else {
            (self.at + 1) % n
        };
        true
    }
    pub fn ended(&mut self) -> bool {
        match self.mode {
            Mode::One => self.current().is_some(),
            Mode::Order => self.jump(self.at + 1),
            _ => self.step(false),
        }
    }
    pub fn remove(&mut self, row: usize) -> bool {
        if row == self.at || row >= self.order.len() {
            return false;
        }
        let id = self.order.remove(row);
        self.tracks.remove(id);
        for i in &mut self.order {
            if *i > id {
                *i -= 1;
            }
        }
        if row < self.at {
            self.at -= 1;
        }
        true
    }
    pub fn reorder(&mut self, rows: &[usize], before: usize) {
        let Some(&cur) = self.order.get(self.at) else {
            return;
        };
        let mut seen = HashSet::new();
        let picked: Vec<_> = rows
            .iter()
            .filter_map(|&r| self.order.get(r).copied().filter(|id| seen.insert(*id)))
            .collect();
        let to = self
            .order
            .iter()
            .take(before)
            .filter(|id| !seen.contains(*id))
            .count();
        self.order.retain(|id| !seen.contains(id));
        self.order.splice(to..to, picked);
        self.at = self.order.iter().position(|&id| id == cur).unwrap();
    }
    pub fn clear_upcoming(&mut self) {
        if let Some(&id) = self.order.get(self.at) {
            let track = self.tracks.swap_remove(id);
            self.tracks.clear();
            self.tracks.push(track);
            self.order = vec![0];
            self.at = 0;
        }
    }
}

impl<T: Eq + std::hash::Hash> Queue<T> {
    pub fn play_next(&mut self, tracks: impl IntoIterator<Item = T>) -> usize {
        let mut picked = Vec::new();
        let mut seen = HashSet::new();
        for track in tracks {
            if self.current() == Some(&track) {
                continue;
            }
            let id = self
                .tracks
                .iter()
                .position(|t| *t == track)
                .unwrap_or_else(|| {
                    self.tracks.push(track);
                    self.tracks.len() - 1
                });
            if seen.insert(id) {
                picked.push(id);
            }
        }
        let current = self.order.get(self.at).copied();
        self.order.retain(|id| !seen.contains(id));
        let pos = current.map_or(0, |cur| {
            self.order.iter().position(|&id| id == cur).unwrap() + 1
        });
        self.at = pos.saturating_sub(1);
        let placed = picked.len();
        self.order.splice(pos..pos, picked);
        placed
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    // A restored shuffle traverses the same rows and rejects corrupt permutations.
    #[test]
    fn restore_order() {
        let mut q = Queue::restore(vec![11, 22, 33], vec![1, 2, 0], 1, Mode::Shuffle).unwrap();
        assert_eq!(q.current(), Some(&33));
        q.step(true);
        assert_eq!(q.current(), Some(&22));
        q.set_mode(Mode::Order);
        assert_eq!(q.cursor(), Some(1));
        assert_eq!(q.current(), Some(&22));
        for order in [vec![0, 0], vec![0], vec![0, 2]] {
            assert!(Queue::restore(vec![1, 2], order, 0, Mode::Order).is_none());
        }
        assert!(Queue::restore(vec![1, 2], vec![0, 1], 2, Mode::Order).is_none());
    }
    // Moving earlier rows and reusing tracks must leave the playing item selected.
    #[test]
    fn editing_queue() {
        let mut q = Queue::new(vec![1, 2, 3, 4, 5]);
        q.jump(2);
        assert_eq!(q.play_next([1, 3, 4, 1, 6]), 3);
        assert!(q.items().copied().eq([2, 3, 1, 4, 6, 5]));
        q.reorder(&[1, 0, 1, 99], 6);
        assert!(q.items().copied().eq([1, 4, 6, 5, 3, 2]));
        assert!(q.remove(0));
        assert!(!q.remove(3));
        assert_eq!(q.current(), Some(&3));
        q.set_mode(Mode::Shuffle);
        assert_eq!(q.cursor(), Some(0));
        assert_eq!(q.current(), Some(&3));
        q.set_mode(Mode::Order);
        assert_eq!(q.current(), Some(&3));
        assert!(q.items().copied().eq([2, 3, 4, 5, 6]));
        q.clear_upcoming();
        assert!(q.items().copied().eq([3]));
    }

    // Only automatic progression stops at the end or repeats a single track.
    #[test]
    fn navigation() {
        let mut q = Queue::new(vec![]);
        assert!(!q.step(true));
        q.play_next([2, 3]);
        assert!(q.step(true));
        assert!(!q.ended());
        q.set_mode(Mode::One);
        assert!(q.ended());
        assert_eq!(q.current(), Some(&3));
        q.step(false);
        assert_eq!(q.current(), Some(&2));
        q.set_mode(Mode::Loop);
        assert!(q.ended() && q.ended());
        assert_eq!(q.current(), Some(&2));
    }
}
