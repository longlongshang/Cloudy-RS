//! Pure-Rust AutoMix engine: musical edge analysis (envelope, onset BPM, chroma key),
//! Cloudy/Folia transition style selection (`PlainBlend`, `BeatCut`, `BassSwap`, `TailRide`),
//! beat-phase alignment, and real-time equal-power / bass-swap stereo crossfading.
use crate::{Result, Track};
use cloudy_core::spectrum::magnitudes_1024;
use std::{
    f64::consts::{FRAC_PI_2, PI, SQRT_2},
    path::Path,
    time::Duration,
};

const ENV_STEP: Duration = Duration::from_millis(50);
const SILENT_DB: f64 = -60.0;
const LEAST_BODY_DB: f64 = -45.0;
const EDGE_SPAN: Duration = Duration::from_secs(4);
const SLOPE_SPAN: Duration = Duration::from_secs(8);
const HOT_DB: f64 = 4.0;
const HOT_RISE: Duration = Duration::from_millis(150);
const END_WINDOW: Duration = Duration::from_secs(30);
const START_WINDOW: Duration = Duration::from_secs(20);

const FADE_OUT_SLOPE: f64 = -1.5;
const INTRO_LEAD: Duration = Duration::from_millis(300);
const STEP_CEILING: f64 = 12.0;
const STEP_SCALE: f64 = 0.4;
const HOT_START_SCALE: f64 = 0.6;
const LEAST_SCALE: f64 = 0.25;
const LEAST_KEY_CONF: f64 = 0.25;
const LEAST_BEAT_CONF: f64 = 0.30;

const SAME_DEV: f64 = 0.001;
const LOCKED_DEV: f64 = 0.015;
const NEAR_DEV: f64 = 0.0594;
const STRETCH_DEV: f64 = 0.12;
const DRIFT_DEV: f64 = 0.25;

const PHRASE_BEATS: u32 = 32;
const DEFAULT_OVERLAP: Duration = Duration::from_secs(5);
const MOST_MIX: Duration = Duration::from_secs(25);
const LEAST_MIX: Duration = Duration::from_millis(800);
const CUT_FADE: Duration = Duration::from_millis(40);
const MAX_TAIL: Duration = Duration::from_secs(10);
const ENTRY_MARGIN: Duration = Duration::from_millis(100);

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum MixStyle {
    PlainBlend,
    BeatCut,
    BassSwap,
    TailRide,
}

impl MixStyle {
    pub fn label(self) -> &'static str {
        match self {
            Self::PlainBlend => "平滑淡入",
            Self::BeatCut => "节拍切入",
            Self::BassSwap => "低频交接",
            Self::TailRide => "尾音衔接",
        }
    }
}

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum KeyRel {
    Unknown,
    Compatible,
    Adjacent,
    Neutral,
    Clashing,
}

impl KeyRel {
    fn scale(self) -> f64 {
        match self {
            Self::Unknown | Self::Compatible => 1.0,
            Self::Adjacent => 0.85,
            Self::Neutral => 0.70,
            Self::Clashing => 0.40,
        }
    }
}

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum TempoRel {
    Unknown,
    Locked,
    Near,
    Stretchable,
    Drifting,
    Far,
}

impl TempoRel {
    fn scale(self) -> f64 {
        match self {
            Self::Unknown => 1.0,
            Self::Locked => 1.3,
            Self::Near => 1.2,
            Self::Stretchable => 1.1,
            Self::Drifting => 0.6,
            Self::Far => 0.5,
        }
    }
}

#[derive(Clone, Copy, Debug, PartialEq)]
pub struct TempoMatch {
    pub rel: TempoRel,
    pub stretch: f64,
    pub ratio: f64,
}

#[derive(Clone, Debug, Default)]
pub struct EdgeProfile {
    pub bpm: f64,
    pub confidence: f64,
    pub beats: Vec<Duration>,
    pub key: i8, // 0..11 (C..B), -1 unknown
    pub major: bool,
    pub key_conf: f64,
    pub tone: [f64; 3], // low / mid / high energy shares
}

impl EdgeProfile {
    pub fn tempo(&self) -> f64 {
        if self.confidence < LEAST_BEAT_CONF {
            0.0
        } else {
            self.bpm
        }
    }

    fn grid_near(&self, t: Duration) -> Option<BeatGrid> {
        let bpm = self.tempo();
        if bpm <= 0.0 || self.beats.is_empty() {
            return None;
        }
        let best = *self
            .beats
            .iter()
            .min_by_key(|&&b| b.abs_diff(t))
            .unwrap_or(&self.beats[0]);
        let period = Duration::from_secs_f64(60.0 / bpm);
        Some(BeatGrid {
            offset: best,
            period,
        })
    }
}

#[derive(Clone, Copy, Debug)]
pub struct BeatGrid {
    pub offset: Duration,
    pub period: Duration,
}

impl BeatGrid {
    pub fn snap(self, t: Duration, tol: Duration) -> Duration {
        if self.period.is_zero() {
            return t;
        }
        let p = self.period.as_secs_f64();
        let off = self.offset.as_secs_f64();
        let n = ((t.as_secs_f64() - off) / p).round();
        let line = off + n * p;
        if line > 0.0 {
            let cand = Duration::from_secs_f64(line);
            if cand.abs_diff(t) <= tol {
                return cand;
            }
        }
        t
    }

    pub fn phase(self, t: Duration) -> Duration {
        if self.period.is_zero() {
            return Duration::ZERO;
        }
        let p = self.period.as_secs_f64();
        let rem = (self.offset.as_secs_f64() - t.as_secs_f64()).rem_euclid(p);
        Duration::from_secs_f64(rem)
    }
}

#[derive(Clone, Debug)]
pub struct SongEnd {
    pub quiet: Duration,
    pub end: Duration,
    pub length: Duration,
    pub level: f64,
    pub hot: bool,
    pub slope: f64,
    pub edge: EdgeProfile,
}

#[derive(Clone, Debug)]
pub struct SongStart {
    pub lead: Duration,
    pub rise: Duration,
    pub level: f64,
    pub hot: bool,
    pub edge: EdgeProfile,
}

#[derive(Clone, Debug)]
pub struct TransitionPlan {
    pub start_out: Duration,
    pub entry_in: Duration,
    pub overlap: Duration,
    pub style: MixStyle,
    pub key_rel: KeyRel,
    pub tempo_rel: TempoRel,
    pub stretch: f64,
    pub why: String,
}

/// Folds half/double-time ratios into `[1/sqrt(2), sqrt(2)]`.
pub fn fold_ratio(mut r: f64) -> f64 {
    if !r.is_finite() || r <= 0.0 {
        return 1.0;
    }
    while r > SQRT_2 {
        r *= 0.5;
    }
    while r < 1.0 / SQRT_2 {
        r *= 2.0;
    }
    r
}

pub fn match_tempo(from: f64, to: f64) -> TempoMatch {
    if !from.is_finite() || from <= 0.0 || !to.is_finite() || to <= 0.0 {
        return TempoMatch {
            rel: TempoRel::Unknown,
            stretch: 1.0,
            ratio: 1.0,
        };
    }
    let r = fold_ratio(to / from);
    let d = (r - 1.0).abs();
    if d < LOCKED_DEV {
        TempoMatch {
            rel: TempoRel::Locked,
            stretch: if d >= SAME_DEV { r } else { 1.0 },
            ratio: r,
        }
    } else if d <= NEAR_DEV {
        TempoMatch {
            rel: TempoRel::Near,
            stretch: r,
            ratio: r,
        }
    } else if d <= STRETCH_DEV {
        TempoMatch {
            rel: TempoRel::Stretchable,
            stretch: r,
            ratio: r,
        }
    } else if d <= DRIFT_DEV {
        TempoMatch {
            rel: TempoRel::Drifting,
            stretch: 1.0,
            ratio: r,
        }
    } else {
        TempoMatch {
            rel: TempoRel::Far,
            stretch: 1.0,
            ratio: r,
        }
    }
}

pub fn key_relation(a: &EdgeProfile, b: &EdgeProfile) -> KeyRel {
    if a.key < 0 || b.key < 0 || a.key_conf < LEAST_KEY_CONF || b.key_conf < LEAST_KEY_CONF {
        return KeyRel::Unknown;
    }
    let i = (b.key - a.key).rem_euclid(12);
    if a.major == b.major && matches!(i, 0 | 5 | 7) {
        KeyRel::Compatible
    } else if a.major == b.major && matches!(i, 2 | 10) {
        KeyRel::Adjacent
    } else if (a.major && !b.major && i == 9) || (!a.major && b.major && i == 3) {
        KeyRel::Compatible
    } else if a.major != b.major && i == 0 {
        KeyRel::Adjacent
    } else if matches!(i, 1 | 6 | 11) {
        KeyRel::Clashing
    } else {
        KeyRel::Neutral
    }
}

pub fn quantise(d: Duration, beat: Duration, most: Duration) -> Duration {
    if beat.is_zero() {
        return d.min(most);
    }
    let unit = |beats: i32| -> i32 {
        if beats >= 16 {
            16
        } else if beats >= 4 {
            4
        } else {
            1
        }
    };
    let want = d.as_secs_f64() / beat.as_secs_f64();
    let mut u = unit(want as i32);
    let mut beats = ((want / f64::from(u)).round() as i32 * u).max(1);
    while beat.mul_f64(f64::from(beats)) > most && beats > 1 {
        let next_u = unit(beats - u);
        if next_u < u {
            u = next_u;
        }
        beats = (beats - u).max(1);
    }
    beat.mul_f64(f64::from(beats.max(1)))
}

pub fn align_entry(
    earliest: Duration,
    in_grid: Option<BeatGrid>,
    phase: Option<Duration>,
) -> Duration {
    let (Some(g), Some(ph)) = (in_grid, phase) else {
        return earliest;
    };
    if g.period.is_zero() {
        return earliest;
    }
    let p = g.period.as_secs_f64();
    let off = g.offset.as_secs_f64();
    let n = ((earliest.as_secs_f64() - off) / p).ceil().max(0.0);
    let mut entry = off + n * p - ph.as_secs_f64();
    while entry < earliest.as_secs_f64() - 0.001 {
        entry += p;
    }
    Duration::from_secs_f64(entry.max(earliest.as_secs_f64()))
}

/// Computes a musical transition plan from measured song edges.
pub fn plan_transition(end: &SongEnd, start: Option<&SongStart>) -> TransitionPlan {
    let known = start.is_some();
    let in_edge = start.map(|s| &s.edge);
    let key_rel = in_edge.map_or(KeyRel::Unknown, |ie| key_relation(&end.edge, ie));
    let tempo = match_tempo(end.edge.tempo(), in_edge.map_or(0.0, EdgeProfile::tempo));

    let energy = if let Some(s) = start
        && end.level.is_finite()
        && s.level.is_finite()
    {
        let step = (end.level - s.level).abs().min(STEP_CEILING);
        1.0 + step / STEP_CEILING * STEP_SCALE
    } else {
        1.0
    };

    let beats_ok = end.edge.tempo() > 0.0;
    let (style, extra, why) = if let Some(s) = start
        && s.hot
        && beats_ok
        && matches!(
            tempo.rel,
            TempoRel::Locked | TempoRel::Near | TempoRel::Stretchable
        )
        && !s.edge.beats.is_empty()
        && s.edge.beats[0] <= s.lead + Duration::from_secs(1)
    {
        (
            MixStyle::BassSwap,
            1.0,
            "节奏匹配且开篇有稳定鼓点，使用低频交接过渡".to_owned(),
        )
    } else if let Some(s) = start
        && s.hot
        && beats_ok
    {
        (
            MixStyle::BeatCut,
            1.0,
            "下首直接满电平切入，对齐节拍快速衔接".to_owned(),
        )
    } else if let Some(s) = start
        && s.hot
    {
        (
            MixStyle::BassSwap,
            HOT_START_SCALE,
            "下首直接进入主段，缩短重叠长度".to_owned(),
        )
    } else if tempo.rel == TempoRel::Far && beats_ok {
        (
            MixStyle::BeatCut,
            1.0,
            format!(
                "两首速度相差 {:.0}%，在节拍点干脆切换",
                (tempo.ratio - 1.0).abs() * 100.0
            ),
        )
    } else if end.slope <= FADE_OUT_SLOPE {
        (
            MixStyle::BassSwap,
            1.0,
            "当前曲目自然淡出，平滑叠加".to_owned(),
        )
    } else if !end.hot && start.is_some_and(|s| s.lead > INTRO_LEAD || !s.hot) {
        (
            MixStyle::TailRide,
            1.0,
            "尾音渐弱，下首前奏顺势升起".to_owned(),
        )
    } else if !known {
        (MixStyle::PlainBlend, 1.0, "标准等响交叉淡入淡出".to_owned())
    } else {
        (MixStyle::BassSwap, 1.0, "低频交接平滑混音".to_owned())
    };

    let style_scale = match style {
        MixStyle::TailRide => 1.4,
        _ => 1.0,
    };
    let mut scale = key_rel.scale() * style_scale * extra * tempo.rel.scale();
    if style != MixStyle::BeatCut {
        scale *= energy;
    }
    scale = scale.max(LEAST_SCALE);

    let beat = if end.edge.tempo() > 0.0 {
        Duration::from_secs_f64(60.0 / end.edge.tempo())
    } else {
        Duration::ZERO
    };

    let mut overlap = if style == MixStyle::BeatCut {
        CUT_FADE
    } else {
        let base = if !beat.is_zero() {
            beat.mul_f64(f64::from(PHRASE_BEATS) * scale)
        } else {
            DEFAULT_OVERLAP.mul_f64(scale)
        };
        quantise(base.clamp(LEAST_MIX, MOST_MIX), beat, MOST_MIX)
    };

    let tail = end.end.saturating_sub(end.quiet);
    let anchor = if tail <= MAX_TAIL && style == MixStyle::TailRide {
        end.quiet
    } else {
        end.end
    };

    let max_overlap = end.end.saturating_sub(Duration::from_secs(2)).min(MOST_MIX);
    if style != MixStyle::BeatCut {
        overlap = overlap.min(max_overlap).max(LEAST_MIX.min(max_overlap));
    }

    let mut start_out = anchor.saturating_sub(overlap);
    let out_grid = end.edge.grid_near(start_out);
    if let Some(g) = out_grid {
        let tol = (g.period / 2).min(Duration::from_millis(400));
        start_out = g.snap(start_out, tol);
    }

    let earliest_in = start
        .map(|s| s.lead.saturating_sub(ENTRY_MARGIN))
        .unwrap_or(Duration::ZERO);
    let in_grid = start.and_then(|s| s.edge.grid_near(earliest_in));
    let phase = out_grid.map(|g| g.phase(start_out));
    let entry_in = align_entry(earliest_in, in_grid, phase);

    // Ensure overlap does not exceed remaining outgoing duration.
    let remain = end.end.saturating_sub(start_out);
    if overlap > remain && remain > CUT_FADE {
        overlap = remain;
    }

    TransitionPlan {
        start_out,
        entry_in,
        overlap,
        style,
        key_rel,
        tempo_rel: tempo.rel,
        stretch: tempo.stretch,
        why,
    }
}

/// Analyzes two audio files on disk and produces a ready-to-execute `TransitionPlan`.
pub fn plan_files(out_path: &Path, in_path: &Path) -> Option<TransitionPlan> {
    let end = measure_end_file(out_path).ok()?;
    let start = measure_start_file(in_path).ok();
    Some(plan_transition(&end, start.as_ref()))
}

fn measure_end_file(path: &Path) -> Result<SongEnd> {
    let mut track = Track::open(path)?;
    let rate = track.rate.max(1);
    let total = track.duration().ok_or("unknown track duration")?;
    if total < Duration::from_secs(12) {
        return Err("track too short for automix".into());
    }
    let from = total.saturating_sub(END_WINDOW);
    if !from.is_zero() {
        let frame = (from.as_secs_f64() * f64::from(rate)).round() as u64;
        track.seek(frame)?;
    }
    let (env, mono, frames) = read_window(&mut track, END_WINDOW + Duration::from_secs(2))?;
    let actual_end = from + Duration::from_secs_f64(frames as f64 / f64::from(rate));
    let mut end = end_of(&env, from, actual_end).ok_or("silent end")?;
    end.edge = analyze_edge(&mono, rate, from);
    Ok(end)
}

fn measure_start_file(path: &Path) -> Result<SongStart> {
    let mut track = Track::open(path)?;
    let rate = track.rate.max(1);
    let (env, mono, _) = read_window(&mut track, START_WINDOW)?;
    let mut start = start_of(&env).ok_or("silent start")?;
    start.edge = analyze_edge(&mono, rate, Duration::ZERO);
    Ok(start)
}

fn read_window(track: &mut Track, max_dur: Duration) -> Result<(Vec<f64>, Vec<f32>, u64)> {
    let rate = track.rate.max(1);
    let step_frames = ((ENV_STEP.as_secs_f64() * f64::from(rate)).round() as usize).max(1);
    let limit_frames = (max_dur.as_secs_f64() * f64::from(rate)) as u64;
    let mut env = Vec::new();
    let mut mono = Vec::with_capacity((limit_frames.min(rate as u64 * 32)) as usize);
    let mut frames = 0u64;
    let mut sum_sq = 0.0f64;
    let mut step_n = 0usize;
    let mut interleaved = Vec::new();

    while frames < limit_frames && track.read(&mut interleaved)? {
        for &[l, r] in interleaved.as_chunks::<2>().0 {
            if frames >= limit_frames {
                break;
            }
            let lf = f64::from(l);
            let rf = f64::from(r);
            sum_sq += 0.5 * (lf * lf + rf * rf);
            mono.push(0.5 * (l + r));
            frames += 1;
            step_n += 1;
            if step_n >= step_frames {
                env.push(10.0 * (sum_sq / step_n as f64 + 1e-12).log10());
                sum_sq = 0.0;
                step_n = 0;
            }
        }
    }
    if step_n > 0 {
        env.push(10.0 * (sum_sq / step_n as f64 + 1e-12).log10());
    }
    Ok((env, mono, frames))
}

fn env_body(env: &[f64]) -> f64 {
    if env.is_empty() {
        return f64::NEG_INFINITY;
    }
    let mut s = env.to_vec();
    s.sort_by(|a, b| a.total_cmp(b));
    s[(s.len() - 1) * 85 / 100]
}

fn env_mean(env: &[f64], from: isize, to: isize) -> f64 {
    let a = from.max(0) as usize;
    let b = to.max(0).min(env.len() as isize) as usize;
    if a >= b {
        return f64::NEG_INFINITY;
    }
    let mut sum = 0.0;
    for &db in &env[a..b] {
        sum += 10.0f64.powf(db / 10.0);
    }
    10.0 * (sum / (b - a) as f64 + 1e-12).log10()
}

fn env_slope(env: &[f64], from: isize, to: isize) -> f64 {
    let a = from.max(0) as usize;
    let b = to.max(0).min(env.len() as isize) as usize;
    if b.saturating_sub(a) < 4 {
        return 0.0;
    }
    let n = (b - a) as f64;
    let dt = ENV_STEP.as_secs_f64();
    let (mut sx, mut sy, mut sxx, mut sxy) = (0.0, 0.0, 0.0, 0.0);
    for (i, &y) in env[a..b].iter().enumerate() {
        let x = i as f64 * dt;
        sx += x;
        sy += y;
        sxx += x * x;
        sxy += x * y;
    }
    let denom = n * sxx - sx * sx;
    if denom.abs() < 1e-9 {
        0.0
    } else {
        (n * sxy - sx * sy) / denom
    }
}

fn end_of(env: &[f64], start: Duration, length: Duration) -> Option<SongEnd> {
    let body = env_body(env);
    if body < LEAST_BODY_DB {
        return None;
    }
    let end_idx = env.iter().rposition(|&v| v > SILENT_DB)?;
    let end_rel = ENV_STEP * (end_idx as u32 + 1);
    let quiet_idx = env
        .iter()
        .rposition(|&v| v > body - 20.0)
        .unwrap_or(end_idx);
    let quiet_rel = ENV_STEP * (quiet_idx as u32 + 1);
    let sound = (start + end_rel).min(length);
    let quiet = (start + quiet_rel).min(sound);

    let span = (EDGE_SPAN.as_millis() / ENV_STEP.as_millis()) as isize;
    let slope_span = (SLOPE_SPAN.as_millis() / ENV_STEP.as_millis()) as isize;
    let q = quiet_idx as isize + 1;
    let e = end_idx as isize + 1;
    let level = env_mean(env, q - span, q);
    let hot = level >= body - HOT_DB;
    let slope = env_slope(env, e - slope_span, e);
    Some(SongEnd {
        quiet,
        end: sound,
        length,
        level,
        hot,
        slope,
        edge: EdgeProfile::default(),
    })
}

fn start_of(env: &[f64]) -> Option<SongStart> {
    let body = env_body(env);
    if body < LEAST_BODY_DB {
        return None;
    }
    let lead_idx = env.iter().position(|&v| v > SILENT_DB)?;
    let up_idx = env
        .iter()
        .position(|&v| v > body - 10.0)
        .unwrap_or(lead_idx);
    let lead = ENV_STEP * lead_idx as u32;
    let up = ENV_STEP * up_idx as u32;
    let rise = up.saturating_sub(lead);
    let span = (EDGE_SPAN.as_millis() / ENV_STEP.as_millis()) as isize;
    let one_sec = (1000 / ENV_STEP.as_millis()) as isize;
    let l = lead_idx as isize;
    let level = env_mean(env, l, l + span);
    let hot = rise <= HOT_RISE && env_mean(env, l, l + one_sec) >= body - HOT_DB;
    Some(SongStart {
        lead,
        rise,
        level,
        hot,
        edge: EdgeProfile::default(),
    })
}

/// Estimates tempo (BPM), beat timestamps, musical key (Krumhansl-Schmuckler chroma),
/// and 3-band spectral tone from a mono audio window using `cloudy_core::spectrum`.
fn analyze_edge(mono: &[f32], rate: u32, window_start: Duration) -> EdgeProfile {
    const N: usize = 1024;
    const HOP: usize = 512;
    if mono.len() < N * 4 || rate == 0 {
        return EdgeProfile {
            key: -1,
            ..Default::default()
        };
    }

    let mut prev_mag = [0.0f32; N / 2];
    let mut mags = [0.0f32; N / 2];
    let mut onsets = Vec::with_capacity(mono.len() / HOP);
    let mut chroma = [0.0f64; 12];
    let mut tone = [0.0f64; 3];
    let mut buf = [0.0f32; N];
    let hz_per_bin = f64::from(rate) / N as f64;

    let mut pos = 0usize;
    while pos + N <= mono.len() {
        buf.copy_from_slice(&mono[pos..pos + N]);
        magnitudes_1024(&buf, &mut mags);
        let mut flux = 0.0f64;
        for k in 1..(N / 2) {
            let mag = mags[k];
            let diff = (mag - prev_mag[k]).max(0.0);
            prev_mag[k] = mag;
            flux += f64::from(diff);

            let freq = k as f64 * hz_per_bin;
            let pwr = f64::from(mag * mag);
            if freq < 250.0 {
                tone[0] += pwr;
            } else if freq < 2500.0 {
                tone[1] += pwr;
            } else {
                tone[2] += pwr;
            }
            if (65.0..=2100.0).contains(&freq) {
                let midi = 69.0 + 12.0 * (freq / 440.0).log2();
                let pc = (midi.round() as i32).rem_euclid(12) as usize;
                chroma[pc] += f64::from(mag);
            }
        }
        onsets.push(flux);
        pos += HOP;
    }

    // Normalize 3-band tone
    let tone_sum = tone[0] + tone[1] + tone[2];
    if tone_sum > 0.0 {
        for v in &mut tone {
            *v /= tone_sum;
        }
    }

    // Estimate key via Krumhansl-Schmuckler major/minor profiles
    let (key, major, key_conf) = estimate_key(&chroma);

    // Estimate BPM via onset autocorrelation across 60..200 BPM
    let hop_sec = HOP as f64 / f64::from(rate);
    let (bpm, confidence, beats) = estimate_beats(&onsets, hop_sec, window_start);

    EdgeProfile {
        bpm,
        confidence,
        beats,
        key,
        major,
        key_conf,
        tone,
    }
}

fn estimate_key(chroma: &[f64; 12]) -> (i8, bool, f64) {
    const MAJOR: [f64; 12] = [
        6.35, 2.23, 3.48, 2.33, 4.38, 4.09, 2.52, 5.19, 2.39, 3.66, 2.29, 2.88,
    ];
    const MINOR: [f64; 12] = [
        6.33, 2.68, 3.52, 5.38, 2.60, 3.53, 2.54, 4.75, 3.98, 2.69, 3.34, 3.17,
    ];
    let total: f64 = chroma.iter().sum();
    if total <= 1e-6 {
        return (-1, true, 0.0);
    }
    let corr = |prof: &[f64; 12], shift: usize| -> f64 {
        let mut num = 0.0;
        let mut da = 0.0;
        let mut db = 0.0;
        let ma = total / 12.0;
        let mb = prof.iter().sum::<f64>() / 12.0;
        for i in 0..12 {
            let a = chroma[(i + shift) % 12] - ma;
            let b = prof[i] - mb;
            num += a * b;
            da += a * a;
            db += b * b;
        }
        let denom = (da * db).sqrt();
        if denom > 1e-9 { num / denom } else { 0.0 }
    };

    let mut best = (-1i8, true, -1.0f64);
    let mut second = -1.0f64;
    for k in 0..12 {
        for (is_maj, prof) in [(true, &MAJOR), (false, &MINOR)] {
            let r = corr(prof, k);
            if r > best.2 {
                second = best.2;
                best = (k as i8, is_maj, r);
            } else if r > second {
                second = r;
            }
        }
    }
    let conf = (best.2 * 0.65 + (best.2 - second).max(0.0) * 1.5).clamp(0.0, 1.0);
    (best.0, best.1, conf)
}

fn estimate_beats(
    onsets: &[f64],
    hop_sec: f64,
    window_start: Duration,
) -> (f64, f64, Vec<Duration>) {
    if onsets.len() < 32 {
        return (0.0, 0.0, Vec::new());
    }
    let mean = onsets.iter().sum::<f64>() / onsets.len() as f64;
    let centered: Vec<f64> = onsets.iter().map(|&x| (x - mean).max(0.0)).collect();
    let energy: f64 = centered.iter().map(|&x| x * x).sum();
    if energy <= 1e-9 {
        return (0.0, 0.0, Vec::new());
    }

    let min_lag = ((60.0 / 200.0) / hop_sec).round().max(4.0) as usize;
    let max_lag = (1.0 / hop_sec).round().min((centered.len() / 2) as f64) as usize;
    if min_lag >= max_lag {
        return (0.0, 0.0, Vec::new());
    }

    let mut best_lag = min_lag;
    let mut best_score = 0.0f64;
    for lag in min_lag..=max_lag {
        let mut acc = 0.0;
        for i in lag..centered.len() {
            acc += centered[i] * centered[i - lag];
        }
        // Gentle perceptual weighting centered around 120 BPM
        let bpm = 60.0 / (lag as f64 * hop_sec);
        let prior = (-(bpm / 120.0).ln().powi(2) / 0.5).exp();
        let score = (acc / energy) * (0.7 + 0.3 * prior);
        if score > best_score {
            best_score = score;
            best_lag = lag;
        }
    }

    let period_sec = best_lag as f64 * hop_sec;
    let bpm = 60.0 / period_sec;
    let conf = (best_score * 2.2).clamp(0.0, 1.0);

    // Find strongest phase alignment for the beat grid
    let mut best_phase = 0usize;
    let mut best_phase_sum = -1.0f64;
    for ph in 0..best_lag {
        let mut s = 0.0;
        let mut idx = ph;
        while idx < centered.len() {
            s += centered[idx];
            idx += best_lag;
        }
        if s > best_phase_sum {
            best_phase_sum = s;
            best_phase = ph;
        }
    }
    let mut beats = Vec::new();
    let mut idx = best_phase;
    while idx < centered.len() {
        beats.push(window_start + Duration::from_secs_f64(idx as f64 * hop_sec));
        idx += best_lag;
    }
    (bpm, conf, beats)
}

/// Real-time stereo crossfade DSP supporting equal-power blends, beat cuts,
/// and 2-band bass-swap transitions (~220 Hz crossover).
pub struct Crossfader {
    style: MixStyle,
    pos: u64,
    total: u64,
    lp_alpha: f32,
    out_lp: [f32; 2],
    in_lp: [f32; 2],
}

impl Crossfader {
    pub fn new(rate: u32, overlap: Duration, style: MixStyle) -> Self {
        let total = ((f64::from(rate.max(1)) * overlap.as_secs_f64()).round() as u64).max(1);
        // 1-pole lowpass at ~220 Hz for smooth bass-swap crossover
        let fc = 220.0;
        let lp_alpha = (1.0 - (-2.0 * PI * fc / f64::from(rate.max(1))).exp()) as f32;
        Self {
            style,
            pos: 0,
            total,
            lp_alpha,
            out_lp: [0.0; 2],
            in_lp: [0.0; 2],
        }
    }

    pub fn done(&self) -> bool {
        self.pos >= self.total
    }

    pub fn mix(&mut self, out_s: [f32; 2], in_s: [f32; 2]) -> [f32; 2] {
        let t = (self.pos as f64 / self.total as f64).clamp(0.0, 1.0);
        self.pos = self.pos.saturating_add(1);

        match self.style {
            MixStyle::BassSwap => {
                // Split low (<=220 Hz) and mid/high (>220 Hz), swapping bass cleanly across midpoint
                let mut res = [0.0f32; 2];
                let a = self.lp_alpha;
                let high_out = (t * FRAC_PI_2).cos() as f32;
                let high_in = (t * FRAC_PI_2).sin() as f32;
                // Bass swaps swiftly in the middle 40%..60% band to prevent dual-kick mud
                let bass_t = ((t - 0.35) / 0.30).clamp(0.0, 1.0);
                let low_out = (bass_t * FRAC_PI_2).cos() as f32;
                let low_in = (bass_t * FRAC_PI_2).sin() as f32;

                for ch in 0..2 {
                    self.out_lp[ch] += a * (out_s[ch] - self.out_lp[ch]);
                    self.in_lp[ch] += a * (in_s[ch] - self.in_lp[ch]);
                    let out_hi = out_s[ch] - self.out_lp[ch];
                    let in_hi = in_s[ch] - self.in_lp[ch];
                    res[ch] = (self.out_lp[ch] * low_out
                        + self.in_lp[ch] * low_in
                        + out_hi * high_out
                        + in_hi * high_in)
                        .clamp(-1.0, 1.0);
                }
                res
            }
            MixStyle::TailRide => {
                // Incoming rises early while outgoing rides its tail gently down
                let g_in = ((t * 1.25).min(1.0) * FRAC_PI_2).sin() as f32;
                let g_out = (t.powf(1.35) * FRAC_PI_2).cos() as f32;
                [
                    (out_s[0] * g_out + in_s[0] * g_in).clamp(-1.0, 1.0),
                    (out_s[1] * g_out + in_s[1] * g_in).clamp(-1.0, 1.0),
                ]
            }
            MixStyle::PlainBlend | MixStyle::BeatCut => {
                let g_out = (t * FRAC_PI_2).cos() as f32;
                let g_in = (t * FRAC_PI_2).sin() as f32;
                [
                    (out_s[0] * g_out + in_s[0] * g_in).clamp(-1.0, 1.0),
                    (out_s[1] * g_out + in_s[1] * g_in).clamp(-1.0, 1.0),
                ]
            }
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    // Key compatibility, octave-folded tempo matching, quantisation, and phase alignment match Cloudy's rules.
    #[test]
    fn key_and_tempo_relations_match_cloudy() {
        let c_maj = EdgeProfile {
            key: 0,
            major: true,
            key_conf: 0.8,
            ..Default::default()
        };
        let a_min = EdgeProfile {
            key: 9,
            major: false,
            key_conf: 0.8,
            ..Default::default()
        };
        let g_maj = EdgeProfile {
            key: 7,
            major: true,
            key_conf: 0.8,
            ..Default::default()
        };
        let fs_maj = EdgeProfile {
            key: 6,
            major: true,
            key_conf: 0.8,
            ..Default::default()
        };
        assert_eq!(key_relation(&c_maj, &a_min), KeyRel::Compatible);
        assert_eq!(key_relation(&c_maj, &g_maj), KeyRel::Compatible);
        assert_eq!(key_relation(&c_maj, &fs_maj), KeyRel::Clashing);

        // Half/double time folds into Locked.
        assert_eq!(match_tempo(120.0, 60.0).rel, TempoRel::Locked);
        assert_eq!(match_tempo(120.0, 126.0).rel, TempoRel::Near);
        assert_eq!(match_tempo(90.0, 130.0).rel, TempoRel::Far);

        let beat = Duration::from_millis(500); // 120 BPM
        assert_eq!(
            quantise(Duration::from_secs(7), beat, Duration::from_secs(20)),
            Duration::from_secs(8) // 16 beats
        );

        let g = BeatGrid {
            offset: Duration::from_millis(100),
            period: Duration::from_millis(500),
        };
        let entry = align_entry(
            Duration::from_millis(400),
            Some(g),
            Some(Duration::from_millis(200)),
        );
        assert_eq!(entry, Duration::from_millis(400));
    }

    // BassSwap and equal-power crossfades start at outgoing signal, end at incoming signal, and stay bounded.
    #[test]
    fn bass_swap_and_equal_power_crossfade() {
        for style in [
            MixStyle::PlainBlend,
            MixStyle::BassSwap,
            MixStyle::TailRide,
            MixStyle::BeatCut,
        ] {
            let mut xf = Crossfader::new(48000, Duration::from_millis(50), style);
            let mut first = [0.0f32; 2];
            let mut last = [0.0f32; 2];
            let mut i = 0usize;
            while !xf.done() {
                let s = xf.mix([0.6, 0.6], [-0.4, -0.4]);
                assert!(s[0].is_finite() && s[0].abs() <= 1.0);
                if i == 0 {
                    first = s;
                }
                last = s;
                i += 1;
            }
            assert!(
                first[0] > 0.4,
                "style {style:?} first sample was {}",
                first[0]
            );
            assert!(
                last[0] < -0.25,
                "style {style:?} last sample was {}",
                last[0]
            );
        }
    }
}
