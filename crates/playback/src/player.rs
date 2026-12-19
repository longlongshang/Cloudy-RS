use super::{
    Renderer, Result, Settings,
    analysis::{AnalysisSnapshot, Analyzer},
    output::{Clock, Frame, Output},
    queue::{Mode, Queue},
};
use std::{
    path::PathBuf,
    sync::{
        Arc, Mutex,
        atomic::{AtomicBool, Ordering::*},
        mpsc::{self, Receiver, RecvTimeoutError, Sender},
    },
    thread::{self, JoinHandle},
    time::Duration,
};

enum Command {
    Load(u64, PathBuf, Duration),
    Effects(Option<Box<Settings>>),
    Stop,
}
enum Event {
    Ready(Option<Duration>),
    Finished,
    Failed(String),
}

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum State {
    Idle,
    Loading,
    Playing,
    Paused,
    Ended,
    Failed,
}

/// The application owns navigation. Only the decode thread opens files and
/// stale completions cannot advance a newer queue or undo a seek.
pub struct Player {
    queue: Queue<PathBuf>,
    rate: u32,
    clock: Arc<Clock>,
    tx: Option<Sender<Command>>,
    rx: Receiver<(u64, Event)>,
    thread: Option<JoinHandle<()>>,
    device: Option<cpal::Stream>,
    state: State,
    offset: Duration,
    duration: Option<Duration>,
    error: Option<String>,
    analyzing: Arc<AtomicBool>,
    analysis: Arc<Mutex<AnalysisSnapshot>>,
}

impl Player {
    /// Open the default device only when the user requests audible playback.
    pub fn open() -> Result<Self> {
        let (device, config) = Output::default_device()?;
        let (mut p, out) = Self::offline(config.sample_rate().0)?;
        p.device = Some(out.start(device, config)?);
        Ok(p)
    }

    /// Drive the same callback manually without opening an audio device.
    pub fn offline(rate: u32) -> Result<(Self, Output)> {
        if !(8000..=768000).contains(&rate) {
            return Err("unsupported output rate".into());
        }
        let (frames, out) = Output::pair(rate);
        let clock = out.clock();
        let (tx, commands) = mpsc::channel();
        let (events, rx) = mpsc::channel();
        let active = clock.clone();
        let analyzing = Arc::new(AtomicBool::new(false));
        let analysis = Arc::new(Mutex::new(AnalysisSnapshot::default()));
        let analyzing_worker = analyzing.clone();
        let analysis_worker = analysis.clone();
        let thread = thread::Builder::new()
            .name("cloudy-decode".into())
            .spawn(move || {
                decode_worker(
                    rate,
                    active,
                    frames,
                    commands,
                    events,
                    analyzing_worker,
                    analysis_worker,
                );
            })?;
        Ok((
            Self {
                queue: Queue::new(vec![]),
                rate,
                clock,
                tx: Some(tx),
                rx,
                thread: Some(thread),
                device: None,
                state: State::Idle,
                offset: Duration::ZERO,
                duration: None,
                error: None,
                analyzing,
                analysis,
            },
            out,
        ))
    }

    pub fn queue(&self) -> &Queue<PathBuf> {
        &self.queue
    }
    pub fn state(&self) -> State {
        self.state
    }
    pub fn error(&self) -> Option<&str> {
        self.error.as_deref()
    }
    pub fn duration(&self) -> Option<Duration> {
        self.duration
    }
    pub fn position(&self) -> Duration {
        self.offset + Duration::from_secs_f64(self.clock.elapsed() as f64 / self.rate as f64)
    }
    pub fn set_volume(&self, volume: f32) {
        self.clock.volume(volume);
    }
    pub fn set_mode(&mut self, mode: Mode) {
        self.queue.set_mode(mode);
    }
    pub fn set_effects(&mut self, effects: Option<Settings>) {
        self.send(Command::Effects(effects.map(Box::new)));
    }
    pub fn set_analyzing(&self, enabled: bool) {
        self.analyzing.store(enabled, Release);
    }
    pub fn analysis(&self) -> AnalysisSnapshot {
        self.analysis.lock().map(|g| g.clone()).unwrap_or_default()
    }
    pub fn play(&mut self, tracks: Vec<PathBuf>, row: usize) {
        let mode = self.queue.mode();
        self.queue = Queue::new(tracks);
        self.queue.jump(row);
        self.queue.set_mode(mode);
        self.load(Duration::ZERO, false);
    }
    pub fn play_next(&mut self, tracks: Vec<PathBuf>) -> usize {
        let start = self.queue.current().is_none();
        let n = self.queue.play_next(tracks);
        if start && n > 0 {
            self.load(Duration::ZERO, false);
        }
        n
    }
    pub fn remove(&mut self, row: usize) -> bool {
        self.queue.remove(row)
    }
    pub fn reorder(&mut self, rows: &[usize], before: usize) {
        self.queue.reorder(rows, before);
    }
    pub fn clear_upcoming(&mut self) {
        self.queue.clear_upcoming();
    }
    pub fn jump(&mut self, row: usize) {
        if self.queue.jump(row) {
            self.load(Duration::ZERO, false);
        }
    }
    pub fn step(&mut self, back: bool) {
        if self.queue.step(back) {
            self.load(Duration::ZERO, false);
        }
    }
    pub fn seek(&mut self, at: Duration) {
        if self.queue.current().is_some() {
            let at = self.duration.map_or(at, |d| d.min(at));
            self.load(at, self.clock.paused.load(Acquire));
        }
    }
    pub fn pause(&mut self, paused: bool) {
        if !paused && matches!(self.state, State::Ended | State::Failed) {
            self.load(Duration::ZERO, false);
        } else {
            self.clock.paused.store(paused, Release);
            if matches!(self.state, State::Paused | State::Playing) {
                self.state = if paused {
                    State::Paused
                } else {
                    State::Playing
                };
            }
        }
    }
    pub fn is_paused(&self) -> bool {
        self.clock.paused.load(Acquire)
    }
    pub fn stop(&mut self) {
        self.queue = Queue::new(vec![]);
        self.load(Duration::ZERO, true);
    }
    fn send(&mut self, command: Command) {
        if self.tx.as_ref().unwrap().send(command).is_err() {
            self.fail("decoder stopped".into());
        }
    }
    fn fail(&mut self, error: String) {
        self.clock.paused.store(true, Release);
        self.state = State::Failed;
        self.error = Some(error);
    }
    fn load(&mut self, offset: Duration, paused: bool) {
        let generation = self.clock.generation.fetch_add(1, AcqRel) + 1;
        self.clock.paused.store(paused, Release);
        self.offset = offset;
        self.duration = None;
        self.error = None;
        if let Some(path) = self.queue.current() {
            self.state = State::Loading;
            self.send(Command::Load(generation, path.clone(), offset));
        } else {
            self.state = State::Idle;
            self.send(Command::Stop);
        }
    }
    /// Called on the application thread, including when the window is hidden.
    pub fn update(&mut self) {
        if self.clock.failed.load(Acquire) {
            self.fail("audio output unavailable".into());
            return;
        }
        while let Ok((generation, event)) = self.rx.try_recv() {
            if generation != self.clock.generation.load(Acquire) {
                continue;
            }
            match event {
                Event::Ready(d) => {
                    self.duration = d;
                    self.state = if self.is_paused() {
                        State::Paused
                    } else {
                        State::Playing
                    };
                }
                Event::Failed(message) => self.fail(message),
                Event::Finished => {
                    if self.queue.ended() {
                        self.load(Duration::ZERO, false);
                    } else {
                        self.state = State::Ended;
                    }
                }
            }
        }
        if self.thread.as_ref().is_some_and(|t| t.is_finished()) {
            self.fail("decoder stopped".into());
        }
    }
}
impl Drop for Player {
    fn drop(&mut self) {
        self.clock.paused.store(true, Release);
        self.device.take();
        self.tx.take();
        if let Some(thread) = self.thread.take() {
            let _ = thread.join();
        }
    }
}

fn decode_worker(
    rate: u32,
    clock: Arc<Clock>,
    mut frames: rtrb::Producer<Frame>,
    commands: Receiver<Command>,
    events: Sender<(u64, Event)>,
    analyzing: Arc<AtomicBool>,
    analysis: Arc<Mutex<AnalysisSnapshot>>,
) {
    let mut active: Option<(u64, PathBuf, Renderer)> = None;
    let mut done = false;
    let mut settings = None;
    let mut block = [[0.; 2]; 512];
    let mut analyzer = Analyzer::new(rate);
    loop {
        let available = frames.slots();
        let wait = if active.is_none() {
            Duration::from_secs(60)
        } else if available == 0 || (done && available != frames.buffer().capacity()) {
            Duration::from_millis(3)
        } else {
            Duration::ZERO
        };
        match commands.recv_timeout(wait) {
            Err(RecvTimeoutError::Disconnected) => break,
            Ok(Command::Stop) => {
                active = None;
                continue;
            }
            Ok(Command::Effects(value)) => {
                settings = value.map(|v| *v);
                if let Some((_, _, r)) = &mut active {
                    r.effects(settings);
                }
                continue;
            }
            Ok(Command::Load(id, path, offset)) => {
                if clock.generation.load(Acquire) != id {
                    continue;
                }
                let old = active.take();
                let loaded = (|| -> Result<Renderer> {
                    let mut renderer = match old {
                        Some((_, old_path, mut r)) if old_path == path && !offset.is_zero() => {
                            r.seek(offset)?;
                            r
                        }
                        _ => {
                            let mut r = Renderer::open(&path, rate)?;
                            if !offset.is_zero() {
                                r.seek(offset)?;
                            }
                            r
                        }
                    };
                    renderer.effects(settings);
                    Ok(renderer)
                })();
                done = false;
                let event = match loaded {
                    Ok(r) => {
                        let duration = r.duration();
                        analyzer.reset();
                        if let Ok(mut guard) = analysis.lock() {
                            *guard = AnalysisSnapshot {
                                sample_rate: r.source_rate(),
                                ..Default::default()
                            };
                        }
                        active = Some((id, path, r));
                        Event::Ready(duration)
                    }
                    Err(e) => Event::Failed(e.to_string()),
                };
                if events.send((id, event)).is_err() {
                    break;
                }
                continue;
            }
            Err(RecvTimeoutError::Timeout) => {}
        }
        let Some((id, _, renderer)) = &mut active else {
            continue;
        };
        let generation = *id;
        if done {
            if frames.slots() == frames.buffer().capacity() {
                if events.send((generation, Event::Finished)).is_err() {
                    break;
                }
                active = None;
            }
            continue;
        }
        let n = frames.slots().min(block.len());
        if n == 0 {
            continue;
        }
        match renderer.render(&mut block[..n]) {
            Ok(written) => {
                done = written < n;
                if analyzing.load(Acquire)
                    && written > 0
                    && let Some(snap) = analyzer.push(&block[..written])
                    && let Ok(mut guard) = analysis.lock()
                {
                    *guard = snap;
                }
                for &stereo in &block[..written] {
                    // Only the consumer can change free capacity between reads.
                    if frames.push(Frame { generation, stereo }).is_err() {
                        return;
                    }
                }
            }
            Err(e) => {
                active = None;
                if events
                    .send((generation, Event::Failed(e.to_string())))
                    .is_err()
                {
                    break;
                }
            }
        }
    }
}
