//! Keep playback state off the render thread. A single writer preserves
//! ordering across seeks and a queue clear, and flushes on normal shutdown.
use super::*;
use std::thread::JoinHandle;

#[derive(Default)]
pub(super) struct Writer {
    pending: Option<Sender<SessionState>>,
    worker: Option<JoinHandle<()>>,
    pub(super) elapsed: f32,
}

impl Writer {
    fn save(&mut self, dirs: &AppDirs, state: SessionState) {
        let tx = self.pending.get_or_insert_with(|| {
            let (tx, rx) = mpsc::channel::<SessionState>();
            let dirs = dirs.clone();
            self.worker = Some(thread::spawn(move || {
                while let Ok(mut snapshot) = rx.recv() {
                    for newer in rx.try_iter() {
                        snapshot = newer;
                    }
                    if let Err(e) = snapshot.save(&dirs) {
                        eprintln!("无法保存播放进度 {e}");
                    }
                }
            }));
            tx
        });
        let _ = tx.send(state);
        self.elapsed = 0.;
    }
}

impl Drop for Writer {
    fn drop(&mut self) {
        self.pending.take();
        if let Some(worker) = self.worker.take() {
            let _ = worker.join();
        }
    }
}

impl Model {
    pub(super) fn restore_queue(&mut self, session: SessionState) {
        let mode = match session.mode.as_str() {
            "loop" => Mode::Loop,
            "one" => Mode::One,
            "shuffle" => Mode::Shuffle,
            _ => Mode::Order,
        };
        let Some(queue) = Queue::restore(session.tracks, session.order, session.index, mode) else {
            return;
        };
        let mut offset = session.position_ms;
        if let Some(t) = queue.current()
            && t.duration_ms > 0
            && offset >= t.duration_ms
        {
            offset = 0;
        }
        self.queue = queue;
        self.load_at(Duration::from_millis(offset), true);
    }

    fn snapshot(&self) -> SessionState {
        let mode = match self.queue.mode() {
            Mode::Order => "order",
            Mode::Loop => "loop",
            Mode::One => "one",
            Mode::Shuffle => "shuffle",
        };
        let position = self.position();
        SessionState {
            tracks: self.queue.tracks().to_vec(),
            order: self.queue.order().to_vec(),
            index: self.queue.cursor().unwrap_or_default(),
            mode: mode.to_owned(),
            position_ms: position.as_millis().min(u64::MAX as u128) as u64,
            volume: self.volume,
        }
    }

    pub(super) fn save_session(&mut self) {
        if !self.offline {
            let state = self.snapshot();
            self.session_writer.save(&self.dirs, state);
        }
    }
    pub(super) fn keep_session(&mut self, dt: f32, state: State) {
        if self.offline || self.current_track().is_none() {
            return;
        }
        if state == State::Playing {
            self.session_writer.elapsed += dt.max(0.);
            if self.session_writer.elapsed >= 30. {
                self.save_session();
            }
        } else if state != self.last_track_state && matches!(state, State::Paused | State::Ended) {
            self.save_session();
        }
    }
}

impl Drop for Model {
    fn drop(&mut self) {
        if self.current_track().is_some() {
            self.save_session();
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    // Restoring saved playback must not start the device, discard the shuffle, or record another listen.
    #[test]
    fn resume_without_starting_audio() -> Result<()> {
        let root = std::env::temp_dir().join(format!(
            "cloudy-session-{}-{}",
            std::process::id(),
            fastrand::u64(..)
        ));
        let dirs = AppDirs::from_root(&root);
        let (player, mut device) = Player::offline(48000)?;
        let mut model = Model::new(dirs.clone(), player, vec![], None, true, Duration::ZERO);
        let mut tracks = vec![];
        for name in ["seek.flac", "seek.mp3", "vbr.mp3"] {
            let path = Path::new(env!("CARGO_MANIFEST_DIR"))
                .join("../../tests/fixtures/player")
                .join(name);
            tracks.push(SavedTrack {
                title: name.into(),
                local_path: Some(path),
                ..Default::default()
            });
        }
        let state = SessionState {
            tracks,
            order: vec![2, 0, 1],
            index: 1,
            mode: "shuffle".into(),
            position_ms: 1750,
            volume: 0.,
        };
        let mut writer = Writer::default();
        writer.save(&dirs, SessionState::default());
        writer.save(&dirs, state.clone());
        drop(writer);
        model.restore_queue(SessionState::load(&dirs));
        while model.player.state() == State::Loading {
            model.tick(0.)?;
            thread::yield_now();
        }
        assert_eq!(model.player.state(), State::Paused);
        assert_eq!(device.write(&mut [0f32; 128], 2), 0);
        assert_eq!(model.snapshot().position_ms, 1750);
        assert_eq!(model.queue.order(), state.order);
        assert_eq!(model.queue.mode(), Mode::Shuffle);
        assert_eq!(model.current_track().unwrap().title, "seek.flac");
        assert!(model.history.entries.is_empty());
        model.activate(Action::RemoveQueueIndex(1));
        assert_eq!(model.queue.order().len(), 3);
        model.activate(Action::Next);
        assert_eq!(model.current_track().unwrap().title, "seek.mp3");
        model.activate(Action::Previous);
        assert_eq!(model.current_track().unwrap().title, "seek.flac");
        assert_eq!(model.player.position(), Duration::ZERO);
        drop(model);
        let _ = std::fs::remove_dir_all(root);
        Ok(())
    }
}
