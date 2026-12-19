//! Pure-Rust cross-platform Discord Rich Presence IPC client (Windows named pipe
//! `\\.\pipe\discord-ipc-N`, Linux/Unix domain socket `$XDG_RUNTIME_DIR/discord-ipc-N`).
//! Runs lazily on a background thread and never blocks UI rendering.
use std::{
    io::{self, Read, Write},
    sync::mpsc::{self, Sender},
    thread,
    time::{Duration, SystemTime, UNIX_EPOCH},
};

const CLOUDY_DISCORD_APP_ID: &str = "1494012060454289499";

#[derive(Clone, Debug, PartialEq, Eq)]
pub struct Presence {
    pub title: String,
    pub artist: String,
    pub album: String,
    pub cover_url: String,
    pub start_epoch_ms: Option<u64>,
    pub end_epoch_ms: Option<u64>,
}

pub struct DiscordRpc {
    tx: Option<Sender<Option<Presence>>>,
    last: Option<Presence>,
}

impl DiscordRpc {
    pub fn new() -> Self {
        Self {
            tx: None,
            last: None,
        }
    }

    pub fn update(&mut self, enabled: bool, presence: Option<Presence>) {
        let desired = if enabled { presence } else { None };
        if desired == self.last {
            return;
        }
        self.last.clone_from(&desired);
        if desired.is_none() && self.tx.is_none() {
            return;
        }
        let tx = self.tx.get_or_insert_with(|| {
            let (tx, rx) = mpsc::channel::<Option<Presence>>();
            let _ = thread::Builder::new()
                .name("cloudy-discord".into())
                .spawn(move || worker(rx));
            tx
        });
        let _ = tx.send(desired);
    }
}

fn worker(rx: mpsc::Receiver<Option<Presence>>) {
    let mut sock: Option<IpcStream> = None;
    let mut seq = 1u64;
    while let Ok(mut latest) = rx.recv() {
        // Coalesce rapid track switches
        while let Ok(newer) = rx.try_recv() {
            latest = newer;
        }
        if sock.is_none() && latest.is_some() {
            sock = connect_and_handshake();
        }
        if let Some(conn) = sock.as_mut() {
            let payload = build_activity_json(latest.as_ref(), seq);
            seq += 1;
            if write_frame(conn, 1, payload.as_bytes()).is_err() || read_frame(conn).is_err() {
                sock = None;
            }
        }
        thread::sleep(Duration::from_millis(800));
    }
}

fn build_activity_json(p: Option<&Presence>, nonce: u64) -> String {
    let pid = std::process::id();
    let Some(p) = p else {
        return format!(
            r#"{{"cmd":"SET_ACTIVITY","args":{{"pid":{pid},"activity":null}},"nonce":"{nonce}"}}"#
        );
    };
    let details = json_escape(&p.title);
    let state = json_escape(&p.artist);
    let large_text = json_escape(&p.album);
    let large_image = if p.cover_url.starts_with("https://") {
        json_escape(&p.cover_url)
    } else {
        "cloudy".to_owned()
    };
    let ts = match (p.start_epoch_ms, p.end_epoch_ms) {
        (Some(s), Some(e)) if e > s => format!(r#","timestamps":{{"start":{s},"end":{e}}}"#),
        _ => String::new(),
    };
    format!(
        r#"{{"cmd":"SET_ACTIVITY","args":{{"pid":{pid},"activity":{{"type":2,"details":"{details}","state":"{state}","assets":{{"large_image":"{large_image}","large_text":"{large_text}"}}{ts}}}}},"nonce":"{nonce}"}}"#
    )
}

pub fn now_epoch_ms() -> u64 {
    SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .map_or(0, |d| d.as_millis() as u64)
}

fn json_escape(s: &str) -> String {
    let mut out = String::with_capacity(s.len());
    for ch in s.chars().take(120) {
        match ch {
            '"' => out.push_str("\\\""),
            '\\' => out.push_str("\\\\"),
            '\n' | '\r' | '\t' => out.push(' '),
            c if c.is_control() => {}
            c => out.push(c),
        }
    }
    if out.len() < 2 {
        out.push_str("  ");
    }
    out
}

fn write_frame(w: &mut impl Write, opcode: u32, payload: &[u8]) -> io::Result<()> {
    let mut header = [0u8; 8];
    header[0..4].copy_from_slice(&opcode.to_le_bytes());
    header[4..8].copy_from_slice(&(payload.len() as u32).to_le_bytes());
    w.write_all(&header)?;
    w.write_all(payload)?;
    w.flush()
}

fn read_frame(r: &mut impl Read) -> io::Result<Vec<u8>> {
    let mut header = [0u8; 8];
    r.read_exact(&mut header)?;
    let len = u32::from_le_bytes([header[4], header[5], header[6], header[7]]) as usize;
    if len > 65536 {
        return Err(io::Error::new(
            io::ErrorKind::InvalidData,
            "frame too large",
        ));
    }
    let mut buf = vec![0u8; len];
    r.read_exact(&mut buf)?;
    Ok(buf)
}

fn connect_and_handshake() -> Option<IpcStream> {
    let mut stream = IpcStream::connect()?;
    let hs = format!(r#"{{"v":1,"client_id":"{CLOUDY_DISCORD_APP_ID}"}}"#);
    write_frame(&mut stream, 0, hs.as_bytes()).ok()?;
    let _ = read_frame(&mut stream).ok()?;
    Some(stream)
}

#[cfg(windows)]
struct IpcStream(std::fs::File);

#[cfg(windows)]
impl IpcStream {
    fn connect() -> Option<Self> {
        use std::fs::OpenOptions;
        for idx in 0..10 {
            let path = format!(r"\\.\pipe\discord-ipc-{idx}");
            if let Ok(f) = OpenOptions::new().read(true).write(true).open(path) {
                return Some(Self(f));
            }
        }
        None
    }
}

#[cfg(windows)]
impl Read for IpcStream {
    fn read(&mut self, buf: &mut [u8]) -> io::Result<usize> {
        self.0.read(buf)
    }
}

#[cfg(windows)]
impl Write for IpcStream {
    fn write(&mut self, buf: &[u8]) -> io::Result<usize> {
        self.0.write(buf)
    }
    fn flush(&mut self) -> io::Result<()> {
        self.0.flush()
    }
}

#[cfg(unix)]
struct IpcStream(std::os::unix::net::UnixStream);

#[cfg(unix)]
impl IpcStream {
    fn connect() -> Option<Self> {
        use std::os::unix::net::UnixStream;
        let bases = [
            std::env::var("XDG_RUNTIME_DIR").ok(),
            std::env::var("TMPDIR").ok(),
            Some("/tmp".into()),
        ];
        for base in bases.into_iter().flatten() {
            for idx in 0..10 {
                let p = format!("{base}/discord-ipc-{idx}");
                if let Ok(s) = UnixStream::connect(p) {
                    let _ = s.set_read_timeout(Some(Duration::from_secs(3)));
                    let _ = s.set_write_timeout(Some(Duration::from_secs(3)));
                    return Some(Self(s));
                }
            }
        }
        None
    }
}

#[cfg(unix)]
impl Read for IpcStream {
    fn read(&mut self, buf: &mut [u8]) -> io::Result<usize> {
        self.0.read(buf)
    }
}

#[cfg(unix)]
impl Write for IpcStream {
    fn write(&mut self, buf: &[u8]) -> io::Result<usize> {
        self.0.write(buf)
    }
    fn flush(&mut self) -> io::Result<()> {
        self.0.flush()
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    // Discord activity JSON safely escapes quotes and embeds listening timestamps.
    #[test]
    fn activity_json_escapes_and_formats() {
        let p = Presence {
            title: "Rain \"Night\"".into(),
            artist: "Cloudy".into(),
            album: "Album".into(),
            cover_url: "https://example.com/a.jpg".into(),
            start_epoch_ms: Some(1000),
            end_epoch_ms: Some(4000),
        };
        let s = build_activity_json(Some(&p), 7);
        assert!(s.contains(r#"Rain \"Night\""#));
        assert!(s.contains(r#""start":1000,"end":4000"#));
    }
}
