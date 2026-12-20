//! The audio callback consumes pre-rendered stereo frames without locking,
//! allocating, running a codec or waiting for the application thread.
use super::Result;
use cpal::{
    FromSample, Sample, SizedSample,
    traits::{DeviceTrait, HostTrait, StreamTrait},
};
use rtrb::{Consumer, Producer, RingBuffer};
use std::sync::{
    Arc,
    atomic::{AtomicBool, AtomicU32, AtomicU64, Ordering::*},
};

#[derive(Clone, Copy)]
pub(crate) struct Frame {
    pub generation: u64,
    pub stereo: [f32; 2],
    /// Source-time advance in device-frame units at the instant of rendering.
    pub advance: f64,
}

#[derive(Default)]
pub(crate) struct Clock {
    pub generation: AtomicU64,
    pub paused: AtomicBool,
    gain: AtomicU32,
    pub failed: AtomicBool,
    audible: AtomicU64,
    played: AtomicU64,
}
impl Clock {
    pub fn volume(&self, v: f32) {
        if v.is_finite() {
            self.gain.store(v.clamp(0., 1.).to_bits(), Relaxed);
        }
    }
    pub fn elapsed(&self) -> f64 {
        if self.audible.load(Acquire) == self.generation.load(Acquire) {
            f64::from_bits(self.played.load(Relaxed))
        } else {
            0.
        }
    }
}

pub struct Output {
    frames: Consumer<Frame>,
    clock: Arc<Clock>,
    generation: u64,
    played: f64,
}
impl Output {
    pub(crate) fn pair(rate: u32) -> (Producer<Frame>, Self) {
        let (producer, frames) = RingBuffer::new((rate / 10) as usize);
        let clock = Arc::<Clock>::default();
        clock.volume(1.);
        (
            producer,
            Self {
                frames,
                clock,
                generation: 0,
                played: 0.,
            },
        )
    }
    pub(crate) fn clock(&self) -> Arc<Clock> {
        self.clock.clone()
    }

    /// Pull frames into an interleaved device buffer, padding underruns with silence.
    pub fn write<T: Sample + FromSample<f32>>(&mut self, buf: &mut [T], channels: usize) -> usize {
        buf.fill(T::EQUILIBRIUM);
        if channels == 0 {
            return 0;
        }
        let generation = self.clock.generation.load(Acquire);
        if self.generation != generation {
            self.generation = generation;
            self.played = 0.;
        }
        if self.clock.paused.load(Acquire) {
            return 0;
        }
        let gain = f32::from_bits(self.clock.gain.load(Relaxed));
        let mut written = 0;
        let mut left = self.frames.slots();
        for out in buf.chunks_exact_mut(channels) {
            while left > 0 {
                let Ok(f) = self.frames.peek() else { break };
                if f.generation > generation {
                    left = 0;
                    break;
                }
                let Ok(f) = self.frames.pop() else { break };
                left -= 1;
                if f.generation != generation {
                    continue;
                }
                let [l, r] = f.stereo.map(|x| {
                    if x.is_finite() {
                        (x * gain).clamp(-1., 1.)
                    } else {
                        0.
                    }
                });
                if channels == 1 {
                    out[0] = T::from_sample((l + r) * 0.5);
                } else {
                    out[0] = T::from_sample(l);
                    out[1] = T::from_sample(r);
                }
                self.played += f.advance;
                written += 1;
                break;
            }
            if left == 0 {
                break;
            }
        }
        self.clock.played.store(self.played.to_bits(), Relaxed);
        self.clock.audible.store(generation, Release);
        written
    }

    pub fn list_devices() -> Vec<String> {
        let host = cpal::default_host();
        let Ok(devices) = host.output_devices() else {
            return Vec::new();
        };
        let mut names: Vec<String> = devices.filter_map(|d| d.name().ok()).collect();
        names.dedup();
        names
    }

    pub(crate) fn named_device(
        preferred: Option<&str>,
    ) -> Result<(cpal::Device, cpal::SupportedStreamConfig)> {
        let host = cpal::default_host();
        if let Some(target) = preferred.map(str::trim).filter(|s| !s.is_empty())
            && let Ok(devices) = host.output_devices()
        {
            for dev in devices {
                if dev.name().ok().as_deref() == Some(target)
                    && let Ok(cfg) = dev.default_output_config()
                {
                    return Ok((dev, cfg));
                }
            }
        }
        Self::default_device()
    }

    pub(crate) fn default_device() -> Result<(cpal::Device, cpal::SupportedStreamConfig)> {
        let device = cpal::default_host()
            .default_output_device()
            .ok_or("no audio output device")?;
        let config = device.default_output_config()?;
        Ok((device, config))
    }
    pub(crate) fn start(
        self,
        device: cpal::Device,
        config: cpal::SupportedStreamConfig,
    ) -> Result<cpal::Stream> {
        use cpal::SampleFormat::*;
        match config.sample_format() {
            F32 => self.stream::<f32>(device, config),
            F64 => self.stream::<f64>(device, config),
            I16 => self.stream::<i16>(device, config),
            U16 => self.stream::<u16>(device, config),
            I32 => self.stream::<i32>(device, config),
            _ => Err("unsupported output format".into()),
        }
    }
    fn stream<T: SizedSample + FromSample<f32>>(
        mut self,
        device: cpal::Device,
        config: cpal::SupportedStreamConfig,
    ) -> Result<cpal::Stream> {
        let channels = config.channels() as usize;
        let clock = self.clock();
        let stream = device.build_output_stream(
            &config.into(),
            move |out: &mut [T], _| {
                self.write(out, channels);
            },
            move |_| clock.failed.store(true, Release),
            None,
        )?;
        stream.play()?;
        Ok(stream)
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    // Seeking while paused must never play a buffered frame from the previous position.
    #[test]
    fn paused_seek_and_underrun() {
        let (mut tx, mut out) = Output::pair(48000);
        let clock = out.clock();
        clock.volume(0.5);
        clock.paused.store(true, Release);
        assert!(
            tx.push(Frame {
                generation: 0,
                advance: 2.,
                stereo: [1., 1.]
            })
            .is_ok()
        );
        let mut data = [1.; 8];
        assert_eq!(out.write(&mut data, 2), 0);
        assert_eq!(data, [0.; 8]);
        clock.generation.store(1, Release);
        assert!(
            tx.push(Frame {
                generation: 1,
                advance: 1.,
                stereo: [-0.5, 0.25]
            })
            .is_ok()
        );
        clock.paused.store(false, Release);
        assert_eq!(out.write(&mut data, 4), 1);
        assert_eq!(data, [-0.25, 0.125, 0., 0., 0., 0., 0., 0.]);
        assert_eq!(out.write(&mut data, 2), 0);
        assert_eq!(clock.elapsed(), 1.);
    }

    // A speed change takes effect at its first rendered frame, preserving the timing of buffered audio.
    #[test]
    fn buffered_speed_transition() {
        let (mut tx, mut out) = Output::pair(48000);
        for advance in [1., 1., 2., 0.5] {
            assert!(
                tx.push(Frame {
                    generation: 0,
                    stereo: [0.; 2],
                    advance
                })
                .is_ok()
            );
        }
        out.write(&mut [0f32; 4], 2);
        assert_eq!(out.clock.elapsed(), 2.);
        out.write(&mut [0f32; 4], 2);
        assert_eq!(out.clock.elapsed(), 4.5);
    }
}
