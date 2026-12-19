//! Tags and embedded art read outside the audio callback.
use crate::Result;
use std::{fs::File, path::Path};
use symphonia::core::{
    io::MediaSourceStream,
    meta::{MetadataRevision, StandardTagKey},
    probe::Hint,
};

#[derive(Clone, Debug, Default)]
pub struct Metadata {
    pub title: String,
    pub artist: String,
    pub album: String,
    pub lyrics: String,
    pub cover: Vec<u8>,
    pub duration_ms: u64,
    pub sample_rate: u32,
    pub bits_per_sample: u32,
}

impl Metadata {
    pub fn read(path: &Path) -> Result<Self> {
        let mut hint = Hint::new();
        if let Some(ext) = path.extension().and_then(|s| s.to_str()) {
            hint.with_extension(ext);
        }
        let file = MediaSourceStream::new(Box::new(File::open(path)?), Default::default());
        let mut probed = symphonia::default::get_probe().format(
            &hint,
            file,
            &Default::default(),
            &Default::default(),
        )?;
        let mut result = Self::default();
        if let Some(track) = probed.format.default_track() {
            let params = &track.codec_params;
            if let Some(rate) = params.sample_rate {
                result.sample_rate = rate;
                if let Some(frames) = params.n_frames {
                    result.duration_ms = frames.saturating_mul(1000) / u64::from(rate.max(1));
                }
            }
            if let Some(bits) = params.bits_per_sample {
                result.bits_per_sample = bits;
            }
        }
        if let Some(mut meta) = probed.metadata.get() {
            while let Some(revision) = meta.current() {
                result.merge(revision);
                if meta.pop().is_none() {
                    break;
                }
            }
        }
        if let Some(revision) = probed.format.metadata().current() {
            result.merge(revision);
        }
        Ok(result)
    }

    /// Infer a Cloudy-style quality badge for a local file based on extension and stream parameters.
    pub fn quality_label(&self, path: &Path) -> &'static str {
        let ext = path
            .extension()
            .and_then(|s| s.to_str())
            .map(str::to_ascii_lowercase)
            .unwrap_or_default();
        let lossless_ext = matches!(ext.as_str(), "flac" | "wav" | "aif" | "aiff" | "alac");
        if self.sample_rate > 48_000 || (self.bits_per_sample >= 24 && self.sample_rate >= 48_000) {
            "Hi-Res"
        } else if lossless_ext || self.bits_per_sample >= 16 {
            if lossless_ext || (ext == "m4a" && self.bits_per_sample >= 16) {
                "无损"
            } else {
                "标准"
            }
        } else {
            "标准"
        }
    }
    fn merge(&mut self, m: &MetadataRevision) {
        for tag in m.tags() {
            let dst = match tag.std_key {
                Some(StandardTagKey::TrackTitle) => &mut self.title,
                Some(StandardTagKey::Artist) => &mut self.artist,
                Some(StandardTagKey::Album) => &mut self.album,
                Some(StandardTagKey::Lyrics) => &mut self.lyrics,
                _ => continue,
            };
            if dst.is_empty() {
                *dst = tag.value.to_string().trim().to_owned();
            }
        }
        if self.cover.is_empty()
            && let Some(art) = m.visuals().iter().find(|v| v.data.len() <= 16 << 20)
        {
            self.cover = art.data.to_vec();
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    // The MP4 metadata shown in the native player must agree with the existing local library.
    #[test]
    fn chinese_mp4_tags() -> Result<()> {
        let m = Metadata::read(
            &Path::new(env!("CARGO_MANIFEST_DIR")).join("../../internal/local/testdata/tagged.m4a"),
        )?;
        assert_eq!(m.title, "雨夜");
        assert_eq!(m.album, "测试专辑");
        assert_eq!(m.artist, "Cloudy Test");
        Ok(())
    }
}
