//! Pure-Rust local podcast live captioning via `sherpa-onnx` C-API (Silero VAD + Qwen3-ASR):
//! dynamically loads `onnxruntime` + `sherpa-onnx-c-api` with zero compile-time C linkage,
//! matching the exact ABI struct layout of `internal/speech/sherpa.go`.
use crate::{Result, Track};
use cloudy_core::lyrics::{Line, Timeline};
use std::{
    ffi::{CStr, CString, c_char, c_void},
    path::{Path, PathBuf},
    sync::OnceLock,
    time::Duration,
};

pub const SAMPLE_RATE: u32 = 16000;
const MAX_SPEECH_SEC: f32 = 20.0;
pub const MODEL_NAME: &str = "qwen3-asr";

#[derive(Clone, Debug, PartialEq, Eq)]
pub struct CaptionSegment {
    pub start: Duration,
    pub end: Duration,
    pub text: String,
}

#[derive(Clone, Debug)]
pub enum SpeechAvailability {
    Ready {
        lib_dir: PathBuf,
        model_dir: PathBuf,
    },
    Missing {
        expected_dir: PathBuf,
        reason: String,
    },
}

/// Checks whether the local `sherpa-onnx` runtime and Qwen3-ASR model directory are present.
pub fn check_availability(data_root: &Path) -> SpeechAvailability {
    let speech_root = data_root.join("speech");
    let lib_dir = std::env::var_os("SHERPA_ONNX_DIR")
        .map(PathBuf::from)
        .unwrap_or_else(|| speech_root.join("sherpa-onnx"));
    let model_dir = speech_root.join(MODEL_NAME);
    let (api_lib, rt_lib) = lib_names();
    if !lib_dir.join(api_lib).exists() || !lib_dir.join(rt_lib).exists() {
        return SpeechAvailability::Missing {
            expected_dir: lib_dir,
            reason: format!("未找到本地语音运行库 ({api_lib})"),
        };
    }
    if !lib_dir.join("silero_vad.onnx").exists() {
        return SpeechAvailability::Missing {
            expected_dir: lib_dir,
            reason: "未找到 silero_vad.onnx 模型".into(),
        };
    }
    if !model_dir.join("encoder.int8.onnx").exists() {
        return SpeechAvailability::Missing {
            expected_dir: model_dir,
            reason: "未找到本地 Qwen3-ASR 语音模型".into(),
        };
    }
    SpeechAvailability::Ready { lib_dir, model_dir }
}

fn lib_names() -> (&'static str, &'static str) {
    #[cfg(target_os = "windows")]
    {
        ("sherpa-onnx-c-api.dll", "onnxruntime.dll")
    }
    #[cfg(target_os = "macos")]
    {
        ("libsherpa-onnx-c-api.dylib", "libonnxruntime.dylib")
    }
    #[cfg(all(not(target_os = "windows"), not(target_os = "macos")))]
    {
        ("libsherpa-onnx-c-api.so", "libonnxruntime.so")
    }
}

/// Converts speech segments into a synchronized Cloudy `Timeline` for display on the lyrics stage.
pub fn segments_to_timeline(segments: &[CaptionSegment]) -> Timeline {
    let lines = segments
        .iter()
        .filter(|s| !s.text.trim().is_empty())
        .map(|s| Line {
            start: s.start.as_nanos().min(i64::MAX as u128) as i64,
            end: s.end.as_nanos().min(i64::MAX as u128) as i64,
            text: s.text.trim().to_owned(),
            translation: String::new(),
            roman: String::new(),
            words: Vec::new(),
            timed: false,
        })
        .collect();
    Timeline(lines)
}

/// Linear stereo-to-16 kHz-mono resampler for feeding `sherpa-onnx` VAD/ASR.
pub struct Mono16kResampler {
    step: f64,
    pos: f64,
    prev: f32,
    has_prev: bool,
}

impl Mono16kResampler {
    pub fn new(src_rate: u32) -> Self {
        Self {
            step: f64::from(src_rate.max(1)) / f64::from(SAMPLE_RATE),
            pos: 0.0,
            prev: 0.0,
            has_prev: false,
        }
    }

    pub fn push_stereo(&mut self, interleaved: &[f32], out: &mut Vec<f32>) {
        out.clear();
        let frames = interleaved.len() / 2;
        if frames == 0 {
            return;
        }
        let sample = |idx: isize| -> f32 {
            if idx < 0 {
                self.prev
            } else {
                let i = (idx as usize).min(frames - 1) * 2;
                0.5 * (interleaved[i] + interleaved[i + 1])
            }
        };
        while self.pos < frames as f64 {
            let base = self.pos.floor() as isize;
            let frac = (self.pos - base as f64) as f32;
            let a = if base == 0 && !self.has_prev {
                sample(0)
            } else {
                sample(base)
            };
            let b = sample(base + 1);
            out.push(a + (b - a) * frac);
            self.pos += self.step;
        }
        self.pos -= frames as f64;
        self.prev = sample(frames as isize - 1);
        self.has_prev = true;
    }
}

// --- Exact `sherpa-onnx` C-API structs matching `internal/speech/sherpa.go` ---

#[repr(C)]
#[derive(Default)]
struct CFeatureConfig {
    sample_rate: i32,
    feature_dim: i32,
}

#[repr(C)]
#[derive(Default)]
struct CTransducer {
    encoder: *const c_char,
    decoder: *const c_char,
    joiner: *const c_char,
}

#[repr(C)]
#[derive(Default)]
struct COne {
    model: *const c_char,
}

#[repr(C)]
#[derive(Default)]
struct CWhisper {
    encoder: *const c_char,
    decoder: *const c_char,
    language: *const c_char,
    task: *const c_char,
    tail_paddings: i32,
    token_timestamps: i32,
    segment_timestamps: i32,
}

#[repr(C)]
#[derive(Default)]
struct CCanary {
    encoder: *const c_char,
    decoder: *const c_char,
    src_lang: *const c_char,
    tgt_lang: *const c_char,
    use_pnc: i32,
}

#[repr(C)]
#[derive(Default)]
struct CCohere {
    encoder: *const c_char,
    decoder: *const c_char,
    language: *const c_char,
    use_punct: i32,
    use_itn: i32,
}

#[repr(C)]
#[derive(Default)]
struct CFireRedAsr {
    encoder: *const c_char,
    decoder: *const c_char,
}

#[repr(C)]
#[derive(Default)]
struct CMoonshine {
    preprocessor: *const c_char,
    encoder: *const c_char,
    uncached: *const c_char,
    cached: *const c_char,
    merged: *const c_char,
}

#[repr(C)]
#[derive(Default)]
struct CLm {
    model: *const c_char,
    scale: f32,
}

#[repr(C)]
#[derive(Default)]
struct CSenseVoice {
    model: *const c_char,
    language: *const c_char,
    use_itn: i32,
}

#[repr(C)]
#[derive(Default)]
struct CFunAsrNano {
    encoder_adaptor: *const c_char,
    llm: *const c_char,
    embedding: *const c_char,
    tokenizer: *const c_char,
    system_prompt: *const c_char,
    user_prompt: *const c_char,
    max_new_tokens: i32,
    temperature: f32,
    top_p: f32,
    seed: i32,
    language: *const c_char,
    itn: i32,
    hotwords: *const c_char,
}

#[repr(C)]
#[derive(Default)]
struct CQwen3Asr {
    conv_frontend: *const c_char,
    encoder: *const c_char,
    decoder: *const c_char,
    tokenizer: *const c_char,
    max_total_len: i32,
    max_new_tokens: i32,
    temperature: f32,
    top_p: f32,
    seed: i32,
    hotwords: *const c_char,
}

#[repr(C)]
#[derive(Default)]
struct COfflineModelConfig {
    transducer: CTransducer,
    paraformer: COne,
    nemo_ctc: COne,
    whisper: CWhisper,
    tdnn: COne,
    tokens: *const c_char,
    num_threads: i32,
    debug: i32,
    provider: *const c_char,
    model_type: *const c_char,
    modeling_unit: *const c_char,
    bpe_vocab: *const c_char,
    telespeech_ctc: *const c_char,
    sense_voice: CSenseVoice,
    moonshine: CMoonshine,
    fire_red_asr: CFireRedAsr,
    dolphin: COne,
    zipformer_ctc: COne,
    canary: CCanary,
    wenet_ctc: COne,
    omnilingual: COne,
    medasr: COne,
    funasr_nano: CFunAsrNano,
    fire_red_asr_ctc: COne,
    qwen3_asr: CQwen3Asr,
    cohere: CCohere,
}

#[repr(C)]
#[derive(Default)]
struct CHomophoneReplacer {
    dict_dir: *const c_char,
    lexicon: *const c_char,
    rule_fsts: *const c_char,
}

#[repr(C)]
#[derive(Default)]
struct CCtcFstDecoder {
    graph: *const c_char,
    max_active: i32,
}

#[repr(C)]
#[derive(Default)]
struct COfflineRecognizerConfig {
    feat: CFeatureConfig,
    model: COfflineModelConfig,
    lm: CLm,
    decoding_method: *const c_char,
    max_active_paths: i32,
    hotwords_file: *const c_char,
    hotwords_score: f32,
    rule_fsts: *const c_char,
    rule_fars: *const c_char,
    blank_penalty: f32,
    hr: CHomophoneReplacer,
    ctc_fst: CCtcFstDecoder,
}

#[repr(C)]
struct COfflineResult {
    text: *const c_char,
}

#[repr(C)]
#[derive(Default)]
struct CSileroVad {
    model: *const c_char,
    threshold: f32,
    min_silence: f32,
    min_speech: f32,
    window_size: i32,
    max_speech: f32,
}

#[repr(C)]
#[derive(Default)]
struct CVadModelConfig {
    silero: CSileroVad,
    sample_rate: i32,
    num_threads: i32,
    provider: *const c_char,
    debug: i32,
    ten_vad: CSileroVad,
}

#[repr(C)]
struct CSpeechSegment {
    start: i64,
    samples: *const f32,
    n: i32,
}

struct SherpaApi {
    create_recognizer: unsafe extern "C" fn(*const COfflineRecognizerConfig) -> *mut c_void,
    destroy_recognizer: unsafe extern "C" fn(*mut c_void),
    create_stream: unsafe extern "C" fn(*mut c_void) -> *mut c_void,
    destroy_stream: unsafe extern "C" fn(*mut c_void),
    accept_waveform: unsafe extern "C" fn(*mut c_void, i32, *const f32, i32),
    decode: unsafe extern "C" fn(*mut c_void, *mut c_void),
    result: unsafe extern "C" fn(*mut c_void) -> *const COfflineResult,
    destroy_result: unsafe extern "C" fn(*const COfflineResult),
    create_vad: unsafe extern "C" fn(*const CVadModelConfig, f32) -> *mut c_void,
    destroy_vad: unsafe extern "C" fn(*mut c_void),
    vad_accept: unsafe extern "C" fn(*mut c_void, *const f32, i32),
    vad_empty: unsafe extern "C" fn(*mut c_void) -> i32,
    vad_front: unsafe extern "C" fn(*mut c_void) -> *const CSpeechSegment,
    vad_pop: unsafe extern "C" fn(*mut c_void),
    vad_flush: unsafe extern "C" fn(*mut c_void),
    vad_reset: unsafe extern "C" fn(*mut c_void),
    destroy_seg: unsafe extern "C" fn(*const CSpeechSegment),
}

// SAFETY: loaded C function pointers live for process lifetime and are immutable.
unsafe impl Sync for SherpaApi {}
unsafe impl Send for SherpaApi {}

static API: OnceLock<std::result::Result<SherpaApi, String>> = OnceLock::new();

#[cfg(windows)]
mod dynlib {
    use std::{ffi::c_void, os::windows::ffi::OsStrExt, path::Path};

    unsafe extern "system" {
        fn LoadLibraryW(name: *const u16) -> *mut c_void;
        fn GetProcAddress(module: *mut c_void, name: *const u8) -> *mut c_void;
    }

    pub fn open(path: &Path) -> Result<*mut c_void, String> {
        let mut wide: Vec<u16> = path.as_os_str().encode_wide().collect();
        wide.push(0);
        let h = unsafe { LoadLibraryW(wide.as_ptr()) };
        if h.is_null() {
            Err(format!("无法加载动态库 {}", path.display()))
        } else {
            Ok(h)
        }
    }

    pub fn sym(handle: *mut c_void, name: &str) -> Result<*mut c_void, String> {
        let mut bytes = Vec::with_capacity(name.len() + 1);
        bytes.extend_from_slice(name.as_bytes());
        bytes.push(0);
        let p = unsafe { GetProcAddress(handle, bytes.as_ptr()) };
        if p.is_null() {
            Err(format!("缺少导出符号 {name}"))
        } else {
            Ok(p)
        }
    }
}

#[cfg(unix)]
mod dynlib {
    use std::{
        ffi::{CString, c_char, c_int, c_void},
        os::unix::ffi::OsStrExt,
        path::Path,
    };

    const RTLD_NOW: c_int = 2;
    const RTLD_GLOBAL: c_int = 0x100;

    unsafe extern "C" {
        fn dlopen(filename: *const c_char, flag: c_int) -> *mut c_void;
        fn dlsym(handle: *mut c_void, symbol: *const c_char) -> *mut c_void;
    }

    pub fn open(path: &Path) -> Result<*mut c_void, String> {
        let c = CString::new(path.as_os_str().as_bytes()).map_err(|e| e.to_string())?;
        let h = unsafe { dlopen(c.as_ptr(), RTLD_NOW | RTLD_GLOBAL) };
        if h.is_null() {
            Err(format!("无法加载动态库 {}", path.display()))
        } else {
            Ok(h)
        }
    }

    pub fn sym(handle: *mut c_void, name: &str) -> Result<*mut c_void, String> {
        let c = CString::new(name).map_err(|e| e.to_string())?;
        let p = unsafe { dlsym(handle, c.as_ptr()) };
        if p.is_null() {
            Err(format!("缺少导出符号 {name}"))
        } else {
            Ok(p)
        }
    }
}

fn load_api(lib_dir: &Path) -> std::result::Result<&'static SherpaApi, String> {
    API.get_or_init(|| {
        let (api_name, rt_name) = lib_names();
        let _rt = dynlib::open(&lib_dir.join(rt_name))?;
        let h = dynlib::open(&lib_dir.join(api_name))?;
        unsafe {
            macro_rules! load_fn {
                ($sym:literal) => {{
                    #[allow(clippy::missing_transmute_annotations)]
                    std::mem::transmute(dynlib::sym(h, $sym)?)
                }};
            }
            Ok(SherpaApi {
                create_recognizer: load_fn!("SherpaOnnxCreateOfflineRecognizer"),
                destroy_recognizer: load_fn!("SherpaOnnxDestroyOfflineRecognizer"),
                create_stream: load_fn!("SherpaOnnxCreateOfflineStream"),
                destroy_stream: load_fn!("SherpaOnnxDestroyOfflineStream"),
                accept_waveform: load_fn!("SherpaOnnxAcceptWaveformOffline"),
                decode: load_fn!("SherpaOnnxDecodeOfflineStream"),
                result: load_fn!("SherpaOnnxGetOfflineStreamResult"),
                destroy_result: load_fn!("SherpaOnnxDestroyOfflineRecognizerResult"),
                create_vad: load_fn!("SherpaOnnxCreateVoiceActivityDetector"),
                destroy_vad: load_fn!("SherpaOnnxDestroyVoiceActivityDetector"),
                vad_accept: load_fn!("SherpaOnnxVoiceActivityDetectorAcceptWaveform"),
                vad_empty: load_fn!("SherpaOnnxVoiceActivityDetectorEmpty"),
                vad_front: load_fn!("SherpaOnnxVoiceActivityDetectorFront"),
                vad_pop: load_fn!("SherpaOnnxVoiceActivityDetectorPop"),
                vad_flush: load_fn!("SherpaOnnxVoiceActivityDetectorFlush"),
                vad_reset: load_fn!("SherpaOnnxVoiceActivityDetectorReset"),
                destroy_seg: load_fn!("SherpaOnnxDestroySpeechSegment"),
            })
        }
    })
    .as_ref()
    .map_err(Clone::clone)
}

pub struct Recognizer {
    api: &'static SherpaApi,
    rec: *mut c_void,
    vad: *mut c_void,
}

impl Recognizer {
    pub fn open(data_root: &Path) -> Result<Self> {
        let SpeechAvailability::Ready { lib_dir, model_dir } = check_availability(data_root) else {
            return Err(
                "本地语音字幕模型尚未安装，请将 sherpa-onnx 与 qwen3-asr 放入数据目录 speech/ 下"
                    .into(),
            );
        };
        let api = load_api(&lib_dir)?;
        let mut keep = Vec::<CString>::new();
        let mut cstr = |s: &str| -> *const c_char {
            if s.is_empty() {
                return std::ptr::null();
            }
            let c = CString::new(s).unwrap_or_default();
            let ptr = c.as_ptr();
            keep.push(c);
            ptr
        };

        let threads = (std::thread::available_parallelism()
            .map(|n| n.get())
            .unwrap_or(4)
            / 2)
        .clamp(1, 4) as i32;

        let mut cfg = COfflineRecognizerConfig {
            feat: CFeatureConfig {
                sample_rate: SAMPLE_RATE as i32,
                feature_dim: 80,
            },
            decoding_method: cstr("greedy_search"),
            ..Default::default()
        };
        cfg.model.num_threads = threads;
        cfg.model.provider = cstr("cpu");
        cfg.model.qwen3_asr = CQwen3Asr {
            conv_frontend: cstr(&model_dir.join("conv_frontend.onnx").to_string_lossy()),
            encoder: cstr(&model_dir.join("encoder.int8.onnx").to_string_lossy()),
            decoder: cstr(&model_dir.join("decoder.int8.onnx").to_string_lossy()),
            tokenizer: cstr(&model_dir.join("tokenizer").to_string_lossy()),
            max_total_len: 768,
            max_new_tokens: 256,
            temperature: 1e-6,
            top_p: 0.8,
            seed: 42,
            hotwords: std::ptr::null(),
        };
        let rec = unsafe { (api.create_recognizer)(&cfg) };
        if rec.is_null() {
            return Err("Qwen3-ASR 语音模型加载失败".into());
        }
        let vad_cfg = CVadModelConfig {
            silero: CSileroVad {
                model: cstr(&lib_dir.join("silero_vad.onnx").to_string_lossy()),
                threshold: 0.5,
                min_silence: 0.5,
                min_speech: 0.25,
                window_size: 512,
                max_speech: MAX_SPEECH_SEC,
            },
            sample_rate: SAMPLE_RATE as i32,
            num_threads: 1,
            provider: cstr("cpu"),
            debug: 0,
            ten_vad: CSileroVad::default(),
        };
        let vad = unsafe { (api.create_vad)(&vad_cfg, 2.0 * MAX_SPEECH_SEC) };
        drop(keep);
        if vad.is_null() {
            unsafe { (api.destroy_recognizer)(rec) };
            return Err("Silero VAD 语音活动检测模型加载失败".into());
        }
        Ok(Self { api, rec, vad })
    }

    /// Transcribes an audio file incrementally, invoking `on_segment` as each utterance finishes.
    pub fn transcribe_file<F, C>(
        &mut self,
        path: &Path,
        mut should_continue: C,
        mut on_segment: F,
    ) -> Result<()>
    where
        C: FnMut() -> bool,
        F: FnMut(CaptionSegment),
    {
        let mut track = Track::open(path)?;
        unsafe { (self.api.vad_reset)(self.vad) };
        let mut resampler = Mono16kResampler::new(track.rate);
        let mut interleaved = Vec::new();
        let mut mono = Vec::new();

        let drain = |api: &SherpaApi, rec: *mut c_void, vad: *mut c_void, cb: &mut F| {
            while unsafe { (api.vad_empty)(vad) } == 0 {
                let seg_ptr = unsafe { (api.vad_front)(vad) };
                if seg_ptr.is_null() {
                    break;
                }
                let (start_i, n, text) = unsafe {
                    let seg = &*seg_ptr;
                    let text = if seg.n > 0 && !seg.samples.is_null() {
                        let stream = (api.create_stream)(rec);
                        if !stream.is_null() {
                            (api.accept_waveform)(stream, SAMPLE_RATE as i32, seg.samples, seg.n);
                            (api.decode)(rec, stream);
                            let res = (api.result)(stream);
                            let out = if !res.is_null() && !(*res).text.is_null() {
                                CStr::from_ptr((*res).text)
                                    .to_string_lossy()
                                    .trim()
                                    .to_owned()
                            } else {
                                String::new()
                            };
                            if !res.is_null() {
                                (api.destroy_result)(res);
                            }
                            (api.destroy_stream)(stream);
                            out
                        } else {
                            String::new()
                        }
                    } else {
                        String::new()
                    };
                    (seg.start.max(0) as u64, seg.n.max(0) as u64, text)
                };
                unsafe {
                    (api.destroy_seg)(seg_ptr);
                    (api.vad_pop)(vad);
                }
                if !text.is_empty() {
                    cb(CaptionSegment {
                        start: Duration::from_secs_f64(start_i as f64 / f64::from(SAMPLE_RATE)),
                        end: Duration::from_secs_f64((start_i + n) as f64 / f64::from(SAMPLE_RATE)),
                        text,
                    });
                }
            }
        };

        while should_continue() && track.read(&mut interleaved)? {
            resampler.push_stereo(&interleaved, &mut mono);
            if !mono.is_empty() {
                unsafe {
                    (self.api.vad_accept)(self.vad, mono.as_ptr(), mono.len() as i32);
                }
                drain(self.api, self.rec, self.vad, &mut on_segment);
            }
        }
        if should_continue() {
            unsafe { (self.api.vad_flush)(self.vad) };
            drain(self.api, self.rec, self.vad, &mut on_segment);
        }
        Ok(())
    }
}

impl Drop for Recognizer {
    fn drop(&mut self) {
        unsafe {
            if !self.vad.is_null() {
                (self.api.destroy_vad)(self.vad);
            }
            if !self.rec.is_null() {
                (self.api.destroy_recognizer)(self.rec);
            }
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    // 48 kHz -> 16 kHz mono resampling preserves length and tone, and caption segments map cleanly to Timeline.
    #[test]
    fn resampler_and_caption_timeline() {
        let mut rs = Mono16kResampler::new(48000);
        let mut stereo = Vec::with_capacity(4800 * 2);
        for i in 0..4800 {
            let v = (2.0 * std::f32::consts::PI * 440.0 * i as f32 / 48000.0).sin();
            stereo.push(v);
            stereo.push(v);
        }
        let mut out = Vec::new();
        rs.push_stereo(&stereo, &mut out);
        assert_eq!(out.len(), 1600);
        assert!(out.iter().all(|v| v.is_finite() && v.abs() <= 1.05));

        let tl = segments_to_timeline(&[
            CaptionSegment {
                start: Duration::from_secs(1),
                end: Duration::from_secs(4),
                text: "欢迎收听本期播客".into(),
            },
            CaptionSegment {
                start: Duration::from_secs(5),
                end: Duration::from_secs(8),
                text: "   ".into(),
            },
        ]);
        assert_eq!(tl.0.len(), 1);
        assert_eq!(tl.0[0].text, "欢迎收听本期播客");
        assert_eq!(tl.0[0].start, 1_000_000_000);
    }
}
