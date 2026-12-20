//! File access and decoding run on the producer thread. The output device
//! never owns a file, decoder, effects processor or dynamically allocated block.
use crate::Result;
use cloudy_core::audio::pcm::Format;
use std::{
    fs::File,
    io::{ErrorKind, Read, Seek, SeekFrom},
    path::Path,
    time::Duration,
};
use symphonia::core::{
    audio::SampleBuffer,
    codecs::{CODEC_TYPE_NULL, Decoder, DecoderOptions},
    errors::Error,
    formats::{FormatOptions, FormatReader, SeekMode, SeekTo},
    io::{MediaSource, MediaSourceStream},
    meta::MetadataOptions,
    probe::Hint,
    units::TimeBase,
};

const BLOCK: usize = 1024;
pub struct Track {
    source: Source,
    pub rate: u32,
    pub frames: Option<u64>,
}

enum Source {
    Pcm {
        file: Box<dyn MediaSource>,
        fmt: Format,
        left: u64,
        raw: Vec<u8>,
    },
    Codec(Box<Codec>),
}
struct Codec {
    reader: Box<dyn FormatReader>,
    decoder: Box<dyn Decoder>,
    id: u32,
    base: TimeBase,
    start: u64,
    skip_to: u64,
    scratch: Option<SampleBuffer<f32>>,
}

fn frames_at(ts: u64, base: TimeBase, rate: u32) -> u64 {
    ((ts as u128 * base.numer as u128 * rate as u128) / base.denom as u128).min(u64::MAX as u128)
        as u64
}

impl Track {
    pub fn open(path: impl AsRef<Path>) -> Result<Self> {
        let path = path.as_ref();
        Self::from_source(path, Box::new(File::open(path)?))
    }

    pub(crate) fn from_source(path: &Path, mut file: Box<dyn MediaSource>) -> Result<Self> {
        let size = file.byte_len().ok_or("unknown audio size")?;
        let mut head = vec![0; size.min(65536) as usize];
        file.read_exact(&mut head)?;
        if let Some(fmt) = Format::parse(&head, size) {
            file.seek(SeekFrom::Start(fmt.start))?;
            let frames = fmt.length / fmt.stride() as u64;
            return Ok(Self {
                frames: Some(frames),
                rate: fmt.rate,
                source: Source::Pcm {
                    file,
                    fmt,
                    left: frames,
                    raw: vec![0; BLOCK * fmt.stride()],
                },
            });
        }
        file.rewind()?;
        let mut hint = Hint::new();
        if let Some(ext) = path.extension().and_then(|s| s.to_str()) {
            hint.with_extension(ext);
        }
        let source = MediaSourceStream::new(file, Default::default());
        let reader = symphonia::default::get_probe()
            .format(
                &hint,
                source,
                &FormatOptions {
                    enable_gapless: true,
                    ..Default::default()
                },
                &MetadataOptions::default(),
            )?
            .format;
        let track = reader
            .tracks()
            .iter()
            .find(|t| {
                t.codec_params.codec != CODEC_TYPE_NULL && t.codec_params.sample_rate.is_some()
            })
            .ok_or("no audio track")?;
        let p = &track.codec_params;
        let rate = p
            .sample_rate
            .filter(|r| (1..=768000).contains(r))
            .ok_or("invalid sample rate")?;
        let base = p.time_base.unwrap_or(TimeBase::new(1, rate));
        if base.numer == 0 || base.denom == 0 {
            return Err("invalid time base".into());
        }
        let decoder = symphonia::default::get_codecs().make(p, &DecoderOptions::default())?;
        Ok(Self {
            frames: p.n_frames.map(|n| frames_at(n, base, rate)),
            rate,
            source: Source::Codec(Box::new(Codec {
                id: track.id,
                start: p.start_ts,
                base,
                reader,
                decoder,
                skip_to: 0,
                scratch: None,
            })),
        })
    }
    pub fn duration(&self) -> Option<Duration> {
        self.frames
            .and_then(|n| Duration::try_from_secs_f64(n as f64 / self.rate as f64).ok())
    }
    /// Seek in source frames. Decode a short lead-in to rebuild codec history.
    pub fn seek(&mut self, frame: u64) -> Result<()> {
        if self.frames.is_some_and(|n| frame > n) {
            return Err("seek outside track".into());
        }
        match &mut self.source {
            Source::Pcm {
                file, fmt, left, ..
            } => {
                file.seek(SeekFrom::Start(fmt.start + frame * fmt.stride() as u64))?;
                *left = self.frames.unwrap() - frame;
            }
            Source::Codec(c) => {
                let preroll = frame.saturating_sub(self.rate as u64 / 5);
                let ts = (preroll as u128 * c.base.denom as u128)
                    / (self.rate as u128 * c.base.numer as u128);
                let ts = c.start.checked_add(ts.try_into()?).ok_or("invalid seek")?;
                c.reader
                    .seek(SeekMode::Accurate, SeekTo::TimeStamp { ts, track_id: c.id })?;
                c.decoder.reset();
                c.skip_to = frame;
            }
        }
        Ok(())
    }
    /// Reuse the caller's interleaved stereo buffer, returning false at EOF.
    pub fn read(&mut self, out: &mut Vec<f32>) -> Result<bool> {
        out.clear();
        match &mut self.source {
            Source::Pcm {
                file,
                fmt,
                left,
                raw,
            } => {
                if *left == 0 {
                    return Ok(false);
                }
                let n = (*left).min(BLOCK as u64) as usize;
                let data = &mut raw[..n * fmt.stride()];
                file.read_exact(data)?;
                out.resize(n * 2, 0.);
                if !fmt.decode(data, out) {
                    return Err("unsupported PCM".into());
                }
                *left -= n as u64;
                Ok(true)
            }
            Source::Codec(c) => c.read(self.rate, out),
        }
    }
}

impl Codec {
    fn read(&mut self, rate: u32, out: &mut Vec<f32>) -> Result<bool> {
        loop {
            let packet = match self.reader.next_packet() {
                Err(Error::IoError(e)) if e.kind() == ErrorKind::UnexpectedEof => return Ok(false),
                other => other?,
            };
            if packet.track_id() != self.id {
                continue;
            }
            let start = frames_at(packet.ts.saturating_sub(self.start), self.base, rate);
            let skip = self.skip_to.saturating_sub(start);
            let audio = self.decoder.decode(&packet)?;
            let spec = *audio.spec();
            let channels = spec.channels.count();
            if spec.rate != rate || channels == 0 {
                return Err("audio format changed".into());
            }
            if skip >= audio.frames() as u64 {
                continue;
            }
            self.skip_to = 0;
            let capacity = audio.capacity() * channels;
            if self
                .scratch
                .as_ref()
                .is_none_or(|s| s.capacity() < capacity)
            {
                self.scratch = Some(SampleBuffer::new(audio.capacity() as u64, spec));
            }
            let scratch = self.scratch.as_mut().unwrap();
            scratch.copy_interleaved_ref(audio);
            let block = &scratch.samples()[skip as usize * channels..];
            if channels == 2 {
                out.extend_from_slice(block);
            } else {
                for frame in block.chunks_exact(channels) {
                    out.extend_from_slice(&[frame[0], frame[1.min(channels - 1)]]);
                }
            }
            return Ok(true);
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    // Compare seeking across packet boundaries against the exact same song decoded linearly.
    #[test]
    fn seek_matches_linear_playback() -> Result<()> {
        for name in [
            "seek.flac",
            "seek.mp3",
            "sine-alac.m4a",
            "sine.m4a",
            "vbr.mp3",
        ] {
            let path = Path::new(env!("CARGO_MANIFEST_DIR"))
                .join("../../tests/fixtures/player")
                .join(name);
            let mut track = Track::open(path)?;
            let mut block = vec![];
            let mut all = vec![];
            while track.read(&mut block)? {
                all.extend_from_slice(&block);
            }
            assert!(
                all.len() > 10000 && all.iter().any(|s| s.abs() > 0.001),
                "{name}"
            );
            for frame in [all.len() / 4 + 123, 200, all.len() / 3] {
                track.seek(frame as u64)?;
                assert!(track.read(&mut block)?);
                let mut got = block.clone();
                while got.len() < 8192 && track.read(&mut block)? {
                    got.extend_from_slice(&block);
                }
                let expected = &all[2 * frame..2 * frame + got.len()];
                let err = expected
                    .iter()
                    .zip(&got)
                    .map(|(a, b)| (a - b).abs())
                    .fold(0.0_f32, f32::max);
                assert!(err < 0.002, "{name} seek to {frame}, max error {err}");
            }
        }
        Ok(())
    }
}
