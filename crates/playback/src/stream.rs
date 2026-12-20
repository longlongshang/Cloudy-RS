//! A growing cache file shared by an HTTP writer and a seekable decoder.
//! Only the decoder can wait for bytes. The output callback never enters this module.
use crate::output::Clock;
use std::{
    fs::{self, File},
    io::{self, Read, Seek, SeekFrom, Write},
    path::{Path, PathBuf},
    sync::{Arc, Condvar, Mutex, atomic::Ordering},
    time::Duration,
};
use symphonia::core::io::MediaSource;

#[derive(Default)]
struct Progress {
    available: u64,
    complete: bool,
    failed: bool,
}

struct Shared {
    target: PathBuf,
    length: Option<u64>,
    file: Mutex<File>,
    state: Mutex<Progress>,
    wake: Condvar,
}

#[derive(Clone)]
pub struct Stream(Arc<Shared>);

pub struct Download {
    out: File,
    temp: PathBuf,
    stream: Stream,
    written: u64,
    committed: bool,
}

impl Download {
    /// Keep incomplete data in the destination directory so publication is a single rename.
    pub fn new(target: &Path, length: Option<u64>) -> io::Result<Self> {
        let temp = target.with_file_name(format!(".cloudy-{:016x}.part", fastrand::u64(..)));
        let out = File::create_new(&temp)?;
        let file = match File::open(&temp) {
            Ok(f) => f,
            Err(e) => {
                let _ = fs::remove_file(&temp);
                return Err(e);
            }
        };
        let stream = Stream(Arc::new(Shared {
            target: target.to_owned(),
            length,
            file: Mutex::new(file),
            state: Mutex::new(Progress::default()),
            wake: Condvar::new(),
        }));
        Ok(Self {
            out,
            temp,
            stream,
            written: 0,
            committed: false,
        })
    }

    /// Unknown lengths are published as ordinary files after EOF.
    pub fn stream(&self) -> Option<Stream> {
        self.stream.0.length.map(|_| self.stream.clone())
    }

    pub fn append(&mut self, bytes: &[u8]) -> io::Result<()> {
        let end = self
            .written
            .checked_add(bytes.len() as u64)
            .ok_or(io::ErrorKind::InvalidData)?;
        if self.stream.0.length.is_some_and(|length| end > length) {
            return Err(io::Error::new(
                io::ErrorKind::InvalidData,
                "audio exceeds announced length",
            ));
        }
        self.out.write_all(bytes)?;
        self.written = end;
        self.stream.0.state.lock().unwrap().available = end;
        self.stream.0.wake.notify_all();
        Ok(())
    }

    pub fn finish(mut self) -> io::Result<()> {
        if self.written == 0
            || self
                .stream
                .0
                .length
                .is_some_and(|length| self.written != length)
        {
            return Err(io::Error::new(
                io::ErrorKind::UnexpectedEof,
                "incomplete audio download",
            ));
        }
        self.out.sync_all()?;
        fs::rename(&self.temp, &self.stream.0.target)?;
        self.committed = true;
        self.stream.0.state.lock().unwrap().complete = true;
        self.stream.0.wake.notify_all();
        Ok(())
    }
}

impl Drop for Download {
    fn drop(&mut self) {
        if !self.committed {
            self.stream.0.state.lock().unwrap().failed = true;
            self.stream.0.wake.notify_all();
            let _ = fs::remove_file(&self.temp);
        }
    }
}

impl Stream {
    pub fn path(&self) -> &Path {
        &self.0.target
    }
    pub(crate) fn reader(&self, clock: Arc<Clock>, generation: u64) -> Box<dyn MediaSource> {
        Box::new(Reader {
            stream: self.clone(),
            clock,
            generation,
            position: 0,
            length: self.0.length.unwrap(),
        })
    }
}

struct Reader {
    stream: Stream,
    clock: Arc<Clock>,
    generation: u64,
    position: u64,
    length: u64,
}

impl Read for Reader {
    fn read(&mut self, buf: &mut [u8]) -> io::Result<usize> {
        if buf.is_empty() {
            return Ok(0);
        }
        let shared = &self.stream.0;
        let mut state = shared.state.lock().unwrap();
        let n = loop {
            if self.clock.generation.load(Ordering::Acquire) != self.generation {
                return Err(io::ErrorKind::ConnectionAborted.into());
            }
            if state.failed {
                // Symphonia treats UnexpectedEof as a clean end of track.
                return Err(io::Error::new(
                    io::ErrorKind::ConnectionReset,
                    "audio download interrupted",
                ));
            }
            if self.position < state.available {
                break (state.available - self.position).min(buf.len() as u64) as usize;
            }
            if state.complete || self.position > self.length {
                return Ok(0);
            }
            state = shared
                .wake
                .wait_timeout(state, Duration::from_millis(25))
                .unwrap()
                .0;
        };
        drop(state);
        let mut file = shared.file.lock().unwrap();
        file.seek(SeekFrom::Start(self.position))?;
        file.read_exact(&mut buf[..n])?;
        self.position += n as u64;
        Ok(n)
    }
}

impl Seek for Reader {
    fn seek(&mut self, pos: SeekFrom) -> io::Result<u64> {
        let target = match pos {
            SeekFrom::Start(value) => Some(value),
            SeekFrom::End(delta) => self.length.checked_add_signed(delta),
            SeekFrom::Current(delta) => self.position.checked_add_signed(delta),
        };
        self.position = target.ok_or(io::ErrorKind::InvalidInput)?;
        Ok(self.position)
    }
}
impl MediaSource for Reader {
    fn is_seekable(&self) -> bool {
        true
    }
    fn byte_len(&self) -> Option<u64> {
        Some(self.length)
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    // A seek into not-yet-written data must only read the new bytes after they arrive.
    #[test]
    fn growing_file() -> io::Result<()> {
        let path = std::env::temp_dir().join(format!("cloudy-stream-{}.flac", fastrand::u64(..)));
        let mut download = Download::new(&path, Some(8))?;
        let stream = download.stream().unwrap();
        let mut reader = stream.reader(Arc::default(), 0);
        download.append(b"abcd")?;
        let mut buf = [0; 8];
        assert_eq!(reader.read(&mut buf)?, 4);
        assert_eq!(&buf[..4], b"abcd");
        assert!(!path.exists());
        reader.seek(SeekFrom::End(-2))?;
        let worker = std::thread::spawn(move || {
            let mut last = [0; 2];
            reader.read_exact(&mut last)?;
            Ok::<_, io::Error>(last)
        });
        download.append(b"efgh")?;
        download.finish()?;
        assert_eq!(&worker.join().unwrap()?, b"gh");
        assert_eq!(fs::read(&path)?, b"abcdefgh");
        fs::remove_file(path)
    }

    // An interrupted download must not replace an older good file or signal normal EOF.
    #[test]
    fn failure_keeps_previous_file() -> io::Result<()> {
        let path = std::env::temp_dir().join(format!("cloudy-failure-{}.mp3", fastrand::u64(..)));
        fs::write(&path, b"previous")?;
        let mut download = Download::new(&path, Some(7))?;
        let tmp = download.temp.clone();
        let clock = Arc::new(Clock::default());
        let stream = download.stream().unwrap();
        let mut reader = stream.reader(clock.clone(), 0);
        let mut cancelled = stream.reader(clock.clone(), 1);
        download.append(b"abc")?;
        assert_eq!(
            cancelled.read(&mut [0]).unwrap_err().kind(),
            io::ErrorKind::ConnectionAborted
        );
        assert!(download.finish().is_err());
        assert_eq!(
            reader.read(&mut [0]).unwrap_err().kind(),
            io::ErrorKind::ConnectionReset
        );
        assert!(!tmp.exists());
        assert_eq!(fs::read(&path)?, b"previous");
        fs::remove_file(path)
    }
}
