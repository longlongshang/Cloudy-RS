use super::{
    Renderer, Result, Settings,
    analysis::{AnalysisSnapshot, Analyzer},
    automix::{Crossfader, TransitionPlan},
    output::{Clock, Frame, Output},
    queue::{Mode, Queue},
    stream::Stream,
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
    Load(u64, PathBuf, Duration, Option<Stream>),
    StageNext(u64, PathBuf, Box<TransitionPlan>),
    CancelNext,
    Effects(Option<Box<Settings>>),
    ReplayGain(f64, f64, bool),
    Speed(f64),
    FadeMs(u32),
    Stop,
}
enum Event {
    Ready(Option<Duration>),
    Transitioned {
        duration: Option<Duration>,
        entry_in: Duration,
        prev_frames: f64,
    },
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
    stream: Option<Stream>,
    rate: u32,
    clock: Arc<Clock>,
    tx: Option<Sender<Command>>,
    rx: Receiver<(u64, Event)>,
    thread: Option<JoinHandle<()>>,
    device: Option<cpal::Stream>,
    state: State,
    offset: Duration,
    elapsed_origin: f64,
    duration: Option<Duration>,
    transitioned: bool,
    error: Option<String>,
    analyzing: Arc<AtomicBool>,
    analysis: Arc<Mutex<AnalysisSnapshot>>,
}

impl Player {
    /// Open the default device only when the user requests audible playback.
    pub fn open() -> Result<Self> {
        Self::open_device(None)
    }

    /// Open a named audio output device (or fall back to system default if None / missing).
    pub fn open_device(preferred: Option<&str>) -> Result<Self> {
        let (device, config) = Output::named_device(preferred)?;
        let (mut p, out) = Self::offline(config.sample_rate().0)?;
        p.device = Some(out.start(device, config)?);
        Ok(p)
    }

    /// Enumerate available system audio output devices.
    pub fn list_devices() -> Vec<String> {
        Output::list_devices()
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
                stream: None,
                rate,
                clock,
                tx: Some(tx),
                rx,
                thread: Some(thread),
                device: None,
                state: State::Idle,
                offset: Duration::ZERO,
                elapsed_origin: 0.0,
                duration: None,
                transitioned: false,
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
        let played = (self.clock.elapsed() - self.elapsed_origin).max(0.0);
        self.offset + Duration::from_secs_f64(played / self.rate as f64)
    }
    /// Stage the next track for seamless beat-aligned AutoMix crossfade inside the decode thread.
    pub fn stage_next(&mut self, path: PathBuf, plan: TransitionPlan) {
        let gen_id = self.clock.generation.load(Acquire);
        self.send(Command::StageNext(gen_id, path, Box::new(plan)));
    }
    /// Cancel any pending AutoMix transition (for example on manual seek or queue edit).
    pub fn cancel_next(&mut self) {
        self.send(Command::CancelNext);
    }
    /// Returns true once when a staged AutoMix transition has handed over to the next track.
    pub fn take_transitioned(&mut self) -> bool {
        std::mem::take(&mut self.transitioned)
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
    pub fn set_replay_gain(&mut self, gain_db: f64, peak: f64, enabled: bool) {
        self.send(Command::ReplayGain(gain_db, peak, enabled));
    }
    pub fn set_speed(&mut self, speed: f32) {
        if !speed.is_finite() {
            return;
        }
        let clamped = f64::from(speed.clamp(0.5, 2.0));
        self.send(Command::Speed(clamped));
    }
    pub fn set_fade_ms(&mut self, fade_ms: u32) {
        self.send(Command::FadeMs(fade_ms.min(8000)));
    }
    pub fn set_analyzing(&self, enabled: bool) {
        self.analyzing.store(enabled, Release);
    }
    pub fn analysis(&self) -> AnalysisSnapshot {
        self.analysis.lock().map(|g| g.clone()).unwrap_or_default()
    }
    pub fn play(&mut self, tracks: Vec<PathBuf>, row: usize) {
        self.play_at(tracks, row, Duration::ZERO, false);
    }
    /// Open directly at the restored point and pause before the first frame reaches the device.
    pub fn play_at(&mut self, tracks: Vec<PathBuf>, row: usize, offset: Duration, paused: bool) {
        self.stream = None;
        let mode = self.queue.mode();
        self.queue = Queue::new(tracks);
        self.queue.jump(row);
        self.queue.set_mode(mode);
        self.load(offset, paused);
    }
    pub fn play_stream(&mut self, stream: Stream, offset: Duration, paused: bool) {
        self.queue = Queue::new(vec![stream.path().to_owned()]);
        self.stream = Some(stream);
        self.load(offset, paused);
    }
    pub fn current_stream(&self) -> Option<Stream> {
        self.stream
            .as_ref()
            .filter(|s| self.queue.current().is_some_and(|p| p == s.path()))
            .cloned()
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
        self.stream = None;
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
        self.elapsed_origin = 0.0;
        self.duration = None;
        self.transitioned = false;
        self.error = None;
        if let Some(path) = self.queue.current() {
            self.state = State::Loading;
            self.send(Command::Load(
                generation,
                path.clone(),
                offset,
                self.current_stream(),
            ));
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
                Event::Transitioned {
                    duration,
                    entry_in,
                    prev_frames,
                } => {
                    self.duration = duration;
                    self.offset = entry_in;
                    self.elapsed_origin = prev_frames;
                    self.transitioned = true;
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
        // Wake a decoder waiting for a stalled network read before joining it.
        self.clock.generation.fetch_add(1, AcqRel);
        self.clock.paused.store(true, Release);
        self.device.take();
        self.tx.take();
        if let Some(thread) = self.thread.take() {
            let _ = thread.join();
        }
    }
}

struct StagedMix {
    path: PathBuf,
    plan: TransitionPlan,
    next: Option<Renderer>,
    xfade: Option<Crossfader>,
    next_started_at: f64,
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
    // (generation, path, renderer, source_time_frames, emitted_clock_frames)
    let mut active: Option<(u64, PathBuf, Renderer, f64, f64)> = None;
    let mut staged: Option<StagedMix> = None;
    let mut from_stream = false;
    let mut done = false;
    let mut settings = None;
    let mut replay_gain = (0.0f64, 0.0f64, false);
    let mut speed = 1.0f64;
    let mut fade_ms = 0u32;
    let mut block = [[0.; 2]; 512];
    let mut next_block = [[0.; 2]; 512];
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
                staged = None;
                continue;
            }
            Ok(Command::StageNext(id, path, plan)) => {
                if active.as_ref().is_some_and(|a| a.0 == id) {
                    staged = Some(StagedMix {
                        path,
                        plan: *plan,
                        next: None,
                        xfade: None,
                        next_started_at: 0.0,
                    });
                }
                continue;
            }
            Ok(Command::CancelNext) => {
                staged = None;
                continue;
            }
            Ok(Command::Effects(value)) => {
                settings = value.map(|v| *v);
                if let Some((_, _, r, _, _)) = &mut active {
                    r.effects(settings);
                }
                if let Some(st) = &mut staged
                    && let Some(nr) = &mut st.next
                {
                    nr.effects(settings);
                }
                continue;
            }
            Ok(Command::ReplayGain(db, peak, on)) => {
                replay_gain = (db, peak, on);
                if let Some((_, _, r, _, _)) = &mut active {
                    r.set_replay_gain(db, peak, on);
                }
                continue;
            }
            Ok(Command::Speed(s)) => {
                speed = s;
                if let Some((_, _, r, _, _)) = &mut active {
                    r.set_speed(s);
                }
                if let Some(st) = &mut staged
                    && let Some(nr) = &mut st.next
                {
                    nr.set_speed(s);
                }
                continue;
            }
            Ok(Command::FadeMs(ms)) => {
                fade_ms = ms;
                continue;
            }
            Ok(Command::Load(id, path, offset, stream)) => {
                if clock.generation.load(Acquire) != id {
                    continue;
                }
                staged = None;
                let old = active.take();
                let reuse_file = !from_stream;
                from_stream = stream.is_some();
                let loaded = (|| -> Result<Renderer> {
                    let mut renderer = match (stream, old) {
                        (None, Some((_, old_path, mut r, _, _)))
                            if reuse_file && old_path == path && !offset.is_zero() =>
                        {
                            r.seek(offset)?;
                            r
                        }
                        (stream, _) => {
                            let mut r = match stream {
                                Some(s) => Renderer::from_track(
                                    crate::Track::from_source(&path, s.reader(clock.clone(), id))?,
                                    rate,
                                )?,
                                None => Renderer::open(&path, rate)?,
                            };
                            if !offset.is_zero() {
                                r.seek(offset)?;
                            }
                            r
                        }
                    };
                    renderer.effects(settings);
                    renderer.set_replay_gain(replay_gain.0, replay_gain.1, replay_gain.2);
                    renderer.set_speed(speed);
                    if fade_ms > 0 && offset.is_zero() {
                        renderer.set_fade_in(u64::from(rate) * u64::from(fade_ms) / 1000);
                    }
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
                        let start_frames = offset.as_secs_f64() * f64::from(rate);
                        active = Some((id, path, r, start_frames, 0.0));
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
        let Some((id, active_path, renderer, src_frames, emitted_frames)) = &mut active else {
            continue;
        };
        let generation = *id;
        if done && staged.as_ref().is_none_or(|s| s.xfade.is_none()) {
            if frames.slots() == frames.buffer().capacity() {
                if events.send((generation, Event::Finished)).is_err() {
                    break;
                }
                active = None;
                staged = None;
            }
            continue;
        }
        let n = frames.slots().min(block.len());
        if n == 0 {
            continue;
        }

        // Start staged AutoMix crossfade once the outgoing track reaches `plan.start_out`
        if let Some(st) = &mut staged
            && st.xfade.is_none()
        {
            let trigger_frames = st.plan.start_out.as_secs_f64() * f64::from(rate);
            if *src_frames >= trigger_frames {
                match Renderer::open(&st.path, rate) {
                    Ok(mut nr) => {
                        if !st.plan.entry_in.is_zero() {
                            let _ = nr.seek(st.plan.entry_in);
                        }
                        nr.effects(settings);
                        nr.set_speed(speed);
                        st.next_started_at = *emitted_frames;
                        st.xfade = Some(Crossfader::new(rate, st.plan.overlap, st.plan.style));
                        st.next = Some(nr);
                    }
                    Err(_) => {
                        staged = None;
                    }
                }
            }
        }

        // Crossfade path vs normal single-track render path
        if let Some(st) = &mut staged
            && let (Some(nr), Some(xf)) = (&mut st.next, &mut st.xfade)
        {
            let out_n = if done {
                0
            } else {
                match renderer.render(&mut block[..n]) {
                    Ok(w) => {
                        if w < n {
                            done = true;
                        }
                        w
                    }
                    Err(_) => {
                        done = true;
                        0
                    }
                }
            };
            let in_n = match nr.render(&mut next_block[..n]) {
                Ok(w) => w,
                Err(_) => {
                    staged = None;
                    continue;
                }
            };
            let count = out_n.max(in_n);
            let advance = nr.advance();
            for i in 0..count {
                let o = if i < out_n { block[i] } else { [0.0, 0.0] };
                let ni = if i < in_n { next_block[i] } else { [0.0, 0.0] };
                let mixed = if xf.done() { ni } else { xf.mix(o, ni) };
                block[i] = mixed;
            }
            if analyzing.load(Acquire)
                && count > 0
                && let Some(snap) = analyzer.push(&block[..count])
                && let Ok(mut guard) = analysis.lock()
            {
                *guard = snap;
            }
            for &stereo in &block[..count] {
                if frames
                    .push(Frame {
                        generation,
                        stereo,
                        advance,
                    })
                    .is_err()
                {
                    return;
                }
            }
            *src_frames += count as f64 * advance;
            *emitted_frames += count as f64 * advance;

            if (xf.done() || in_n < n)
                && let Some(finished_mix) = staged.take()
                && let Some(promoted) = finished_mix.next
            {
                let next_dur = promoted.duration();
                let next_src = finished_mix.plan.entry_in.as_secs_f64() * f64::from(rate)
                    + (*emitted_frames - finished_mix.next_started_at).max(0.0);
                *active_path = finished_mix.path;
                *renderer = promoted;
                *src_frames = next_src;
                done = in_n < n;
                from_stream = false;
                if events
                    .send((
                        generation,
                        Event::Transitioned {
                            duration: next_dur,
                            entry_in: finished_mix.plan.entry_in,
                            prev_frames: finished_mix.next_started_at,
                        },
                    ))
                    .is_err()
                {
                    break;
                }
            }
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
                let advance = renderer.advance();
                for &stereo in &block[..written] {
                    // Only the consumer can change free capacity between reads.
                    if frames
                        .push(Frame {
                            generation,
                            stereo,
                            advance,
                        })
                        .is_err()
                    {
                        return;
                    }
                }
                *src_frames += written as f64 * advance;
                *emitted_frames += written as f64 * advance;
            }
            Err(e) => {
                active = None;
                staged = None;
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
