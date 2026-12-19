//! Uncompressed WAV / AIFF. A header is relative to the first RIFF/FORM
//! byte (after any ID3 tag). The data chunk itself need not be buffered.

pub const BIG_ENDIAN: u32 = 1;
pub const FLOAT: u32 = 2;
pub const SIGNED_8: u32 = 4;

#[derive(Default, Debug, Clone, Copy, PartialEq)]
#[repr(C)]
pub struct Format {
    pub start: u64,
    pub length: u64,
    pub rate: u32,
    pub channels: u32,
    pub bits: u32,
    pub valid: u32,
    pub flags: u32,
}

fn extended(b: &[u8]) -> Option<u32> {
    let exp = u16::from_be_bytes(b[..2].try_into().ok()?);
    let mant = u64::from_be_bytes(b[2..10].try_into().ok()?);
    if exp & 0x8000 != 0 {
        return None;
    }
    let rate = (mant as f64 * 2.0_f64.powi(exp as i32 - 16383 - 63)).round();
    (1.0..=768000.0).contains(&rate).then_some(rate as u32)
}

impl Format {
    fn supported(&self) -> bool {
        (1..=32).contains(&self.channels)
            && (1..=768000).contains(&self.rate)
            && if self.flags & FLOAT != 0 {
                matches!(self.bits, 32 | 64)
            } else {
                matches!(self.bits, 8 | 16 | 24 | 32)
            }
    }

    pub fn stride(&self) -> usize {
        self.channels as usize * (self.bits as usize / 8)
    }

    fn wave(b: &[u8]) -> Option<Self> {
        let u16_at = |i| u16::from_le_bytes([b[i], b[i + 1]]) as u32;
        let mut tag = u16_at(0);
        let mut f = Self {
            channels: u16_at(2),
            rate: u32::from_le_bytes(b[4..8].try_into().ok()?),
            bits: u16_at(14),
            valid: u16_at(14),
            ..Self::default()
        };
        if tag == 0xfffe {
            if b.len() < 40 {
                return None;
            }
            let valid = u16_at(18);
            if (1..=f.bits).contains(&valid) {
                f.valid = valid;
            }
            tag = u16_at(24);
        }
        f.flags = match tag {
            1 => 0,
            3 => FLOAT,
            _ => return None,
        };
        (f.supported() && f.stride() == u16_at(12) as usize).then_some(f)
    }

    fn aiff(b: &[u8], compressed: bool) -> Option<Self> {
        let valid = u16::from_be_bytes([b[6], b[7]]) as u32;
        let mut f = Self {
            channels: u16::from_be_bytes([b[0], b[1]]) as u32,
            rate: extended(&b[8..18])?,
            bits: valid.next_multiple_of(8),
            valid,
            flags: BIG_ENDIAN | SIGNED_8,
            ..Self::default()
        };
        if compressed && b.len() >= 22 {
            match &b[18..22] {
                b"NONE" | b"twos" => (),
                b"sowt" => f.flags = SIGNED_8,
                b"fl32" | b"FL32" | b"fl64" | b"FL64" => {
                    f.flags |= FLOAT;
                    f.bits = if b[20] == b'3' { 32 } else { 64 };
                    f.valid = f.bits;
                }
                _ => return None,
            }
        }
        f.supported().then_some(f)
    }

    /// Returns None when the header is incomplete or unsupported. total=0
    /// means the server has not supplied the stream length.
    pub fn parse(data: &[u8], total: u64) -> Option<Self> {
        let head = data.get(..12)?;
        let kind = &head[8..];
        let aiff = match &head[..4] {
            b"RIFF" | b"RF64" | b"BW64" if kind == b"WAVE" => false,
            b"FORM" if matches!(kind, b"AIFF" | b"AIFC") => true,
            _ => return None,
        };
        let mut at = 12usize;
        let mut fmt: Option<Self> = None;
        let mut big = 0;
        loop {
            let chunk = data.get(at..)?.get(..8)?;
            let size = chunk[4..].try_into().ok()?;
            let n = if aiff {
                u32::from_be_bytes(size)
            } else {
                u32::from_le_bytes(size)
            } as usize;
            let body = at + 8;
            let b = &data[body..];
            match (&chunk[..4], aiff) {
                (b"ds64", false) if n >= 16 => {
                    big = u64::from_le_bytes(b.get(8..16)?.try_into().ok()?)
                }
                (b"fmt ", false) if (16..=1024).contains(&n) => {
                    fmt = Some(Self::wave(b.get(..n)?)?)
                }
                (b"COMM", true) if (18..=1024).contains(&n) => {
                    fmt = Some(Self::aiff(b.get(..n)?, kind == b"AIFC")?)
                }
                (b"COMM", true) | (b"fmt ", false) => return None,
                (b"SSND", true) | (b"data", false) => {
                    let mut f = fmt?;
                    let skip = if aiff {
                        if n < 8 {
                            return None;
                        }
                        8 + u32::from_be_bytes(b.get(..4)?.try_into().ok()?) as u64
                    } else {
                        0
                    };
                    f.start = body as u64 + skip;
                    let len = if n == u32::MAX as usize && big > 0 {
                        big
                    } else {
                        n as u64
                    };
                    f.length = len.saturating_sub(skip);
                    if total > 0 {
                        let available = total.checked_sub(f.start)?;
                        if f.length == 0 || f.length > available {
                            f.length = available;
                        }
                    }
                    return Some(f);
                }
                _ => (),
            }
            at = body.checked_add(n)?.checked_add(n & 1)?;
        }
    }

    /// Write interleaved stereo, duplicating mono or taking the front pair.
    pub fn decode(&self, src: &[u8], dst: &mut [f32]) -> bool {
        if !self.supported()
            || !dst.len().is_multiple_of(2)
            || (dst.len() / 2).checked_mul(self.stride()) != Some(src.len())
        {
            return false;
        }
        let big = self.flags & BIG_ENDIAN != 0;
        let channels = self.channels as usize;
        macro_rules! read {
            ($ty:ty,$convert:expr) => {{
                let convert = $convert;
                if big {
                    decode(src, dst, channels, |b| convert(<$ty>::from_be_bytes(b)))
                } else {
                    decode(src, dst, channels, |b| convert(<$ty>::from_le_bytes(b)))
                }
            }};
        }
        match (self.bits, self.flags & FLOAT != 0) {
            (8, _) if self.flags & SIGNED_8 != 0 => read!(i8, |x: i8| x as f32 / 128.0),
            (8, _) => read!(u8, |x: u8| (x as f32 - 128.0) / 128.0),
            (16, _) => read!(i16, |x: i16| x as f32 / 32768.0),
            (24, _) => decode(src, dst, channels, |[a, b, c]| {
                let x = if big {
                    i32::from_be_bytes([a, b, c, 0])
                } else {
                    i32::from_le_bytes([0, a, b, c])
                };
                x as f32 / 2147483648.0
            }),
            (32, false) => read!(i32, |x: i32| x as f32 / 2147483648.0),
            (32, true) => read!(f32, |x| x),
            (64, true) => read!(f64, |x: f64| x as f32),
            _ => return false,
        }
        true
    }
}

fn decode<const N: usize>(src: &[u8], dst: &mut [f32], ch: usize, sample: impl Fn([u8; N]) -> f32) {
    if ch == 2 {
        for (v, b) in dst.iter_mut().zip(src.as_chunks::<N>().0) {
            *v = sample(*b);
        }
    } else {
        for (out, frame) in dst
            .as_chunks_mut::<2>()
            .0
            .iter_mut()
            .zip(src.chunks_exact(ch * N))
        {
            out[0] = sample(frame[..N].try_into().unwrap());
            out[1] = if ch == 1 {
                out[0]
            } else {
                sample(frame[N..2 * N].try_into().unwrap())
            };
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    // RF64 carries the data size separately. A truncated file ends at its physical end.
    #[test]
    fn rf64_length_and_truncation() {
        let mut data = b"RF64\xff\xff\xff\xffWAVEds64\x10\0\0\0".to_vec();
        data.extend(0u64.to_le_bytes());
        data.extend((1u64 << 34).to_le_bytes());
        data.extend(
            b"fmt \x10\0\0\0\x01\0\x02\0\x80\xbb\0\0\0\0\0\0\x04\0\x10\0data\xff\xff\xff\xff",
        );
        for n in 0..data.len() {
            assert!(Format::parse(&data[..n], 0).is_none());
        }
        assert_eq!(Format::parse(&data, 0).unwrap().length, 1 << 34);
        assert_eq!(
            Format::parse(&data, data.len() as u64 + 16).unwrap().length,
            16
        );
    }

    // Twenty-four-bit signed mono extends the sign and fills both output channels.
    #[test]
    fn signed_mono_and_bad_shape() {
        let f = Format {
            bits: 24,
            channels: 1,
            rate: 44100,
            ..Format::default()
        };
        let mut out = [1.0; 4];
        assert!(!f.decode(&[0; 3], &mut out));
        assert_eq!(out, [1.0; 4]);
        assert!(f.decode(&[0, 0, 128, 0, 0, 64], &mut out));
        assert_eq!(out, [-1.0, -1.0, 0.5, 0.5]);
    }
}
