//! Cross-platform live audio capture via CPAL for Song Recognition (听歌识曲):
//! supports system loopback (Windows WASAPI output loopback / Linux monitor input)
//! and default microphone input, downmixing to mono `f32` PCM with peak metering.
use crate::Result;
use cpal::{
    SampleFormat, SizedSample, Stream, StreamConfig,
    traits::{DeviceTrait, HostTrait, StreamTrait},
};
use std::sync::{
    Arc, Mutex,
    atomic::{AtomicBool, Ordering},
};

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum CaptureSource {
    System,
    Microphone,
}

#[derive(Default)]
pub struct CaptureBuffer {
    pub pcm: Vec<f32>,
    pub rate: u32,
    pub level: f32,
}

/// Active live audio capture session; dropping it cleanly stops and releases the audio device.
pub struct LiveCapture {
    _stream: Stream,
    pub buffer: Arc<Mutex<CaptureBuffer>>,
    pub rate: u32,
    pub failed: Arc<AtomicBool>,
}

impl LiveCapture {
    /// Opens a live audio stream for the chosen source (`System` loopback or `Microphone`).
    pub fn start(source: CaptureSource) -> Result<Self> {
        let host = cpal::default_host();
        let (device, config, sample_format) = match source {
            CaptureSource::System => {
                // On Windows WASAPI, opening the default output device with `build_input_stream`
                // captures system loopback natively. On Linux PipeWire/PulseAudio, look for a
                // monitor input device first, then fall back to default input.
                #[cfg(windows)]
                {
                    let dev = host
                        .default_output_device()
                        .ok_or("未找到默认音频输出设备")?;
                    let supported = dev.default_output_config()?;
                    let fmt = supported.sample_format();
                    (dev, supported.config(), fmt)
                }
                #[cfg(not(windows))]
                {
                    let monitor = host.input_devices().ok().and_then(|mut devs| {
                        devs.find(|d| {
                            d.name()
                                .map(|n| n.to_ascii_lowercase().contains("monitor"))
                                .unwrap_or(false)
                        })
                    });
                    let dev = monitor
                        .or_else(|| host.default_input_device())
                        .ok_or("未找到可用的系统音频或录音设备")?;
                    let supported = dev.default_input_config()?;
                    let fmt = supported.sample_format();
                    (dev, supported.config(), fmt)
                }
            }
            CaptureSource::Microphone => {
                let dev = host
                    .default_input_device()
                    .ok_or("未找到默认麦克风录音设备")?;
                let supported = dev.default_input_config()?;
                let fmt = supported.sample_format();
                (dev, supported.config(), fmt)
            }
        };

        let rate = config.sample_rate.0.max(8000);
        let channels = config.channels.max(1) as usize;
        let buffer = Arc::new(Mutex::new(CaptureBuffer {
            pcm: Vec::with_capacity(rate as usize * 16),
            rate,
            level: 0.0,
        }));
        let failed = Arc::new(AtomicBool::new(false));
        let stream = match sample_format {
            SampleFormat::F32 => {
                build_input::<f32>(&device, &config, channels, buffer.clone(), failed.clone())?
            }
            SampleFormat::I16 => {
                build_input::<i16>(&device, &config, channels, buffer.clone(), failed.clone())?
            }
            SampleFormat::U16 => {
                build_input::<u16>(&device, &config, channels, buffer.clone(), failed.clone())?
            }
            SampleFormat::I32 => {
                build_input::<i32>(&device, &config, channels, buffer.clone(), failed.clone())?
            }
            _ => return Err("不支持的音频采集格式".into()),
        };
        stream.play()?;
        Ok(Self {
            _stream: stream,
            buffer,
            rate,
            failed,
        })
    }

    pub fn snapshot(&self) -> (Vec<f32>, u32, f32) {
        let g = self.buffer.lock().unwrap_or_else(|e| e.into_inner());
        (g.pcm.clone(), g.rate, g.level)
    }

    pub fn stats(&self) -> (f32, f32) {
        let g = self.buffer.lock().unwrap_or_else(|e| e.into_inner());
        let secs = if g.rate > 0 {
            g.pcm.len() as f32 / g.rate as f32
        } else {
            0.0
        };
        (secs, g.level)
    }
}

fn build_input<T>(
    device: &cpal::Device,
    config: &StreamConfig,
    channels: usize,
    buffer: Arc<Mutex<CaptureBuffer>>,
    failed: Arc<AtomicBool>,
) -> Result<Stream>
where
    T: SizedSample,
    f32: cpal::FromSample<T>,
{
    let err_flag = failed;
    let stream = device.build_input_stream(
        config,
        move |data: &[T], _| {
            let mut peak = 0.0f32;
            let mut mono = Vec::with_capacity(data.len() / channels + 1);
            for frame in data.chunks_exact(channels) {
                let mut sum = 0.0f32;
                for &s in frame {
                    sum += cpal::Sample::to_sample::<f32>(s);
                }
                let v = sum / channels as f32;
                peak = peak.max(v.abs());
                mono.push(v);
            }
            if let Ok(mut g) = buffer.lock() {
                g.level = peak.clamp(0.0, 1.0);
                // Skip leading digital silence before first audible sample
                if g.pcm.is_empty() {
                    if let Some(pos) = mono.iter().position(|&v| v.abs() > 0.0005) {
                        g.pcm.extend_from_slice(&mono[pos..]);
                    }
                } else {
                    let cap = g.rate as usize * 18;
                    if g.pcm.len() < cap {
                        let take = (cap - g.pcm.len()).min(mono.len());
                        g.pcm.extend_from_slice(&mono[..take]);
                    }
                }
            }
        },
        move |_| {
            err_flag.store(true, Ordering::Release);
        },
        None,
    )?;
    Ok(stream)
}
