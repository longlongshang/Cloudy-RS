//! Win32 system media session. WinRT callbacks enqueue requests and never borrow the UI.
use crate::{
    art::SIDE,
    model::{Action, Model},
};
use cloudy_playback::State;
use std::{
    sync::{
        Arc,
        atomic::{AtomicU64, Ordering},
        mpsc::{Receiver, sync_channel},
    },
    time::Duration,
};
use windows::{
    Foundation::{EventRegistrationToken, TimeSpan, TypedEventHandler},
    Media::{
        MediaPlaybackStatus as Status, MediaPlaybackType, PlaybackPositionChangeRequestedEventArgs,
        SystemMediaTransportControls as Session, SystemMediaTransportControlsButton as Button,
        SystemMediaTransportControlsButtonPressedEventArgs,
        SystemMediaTransportControlsTimelineProperties as Timeline,
    },
    Storage::Streams::{IRandomAccessStream, RandomAccessStreamReference},
    Win32::{
        Foundation::HWND,
        System::WinRT::{
            BSOS_DEFAULT, CreateRandomAccessStreamOverStream, ISystemMediaTransportControlsInterop,
        },
        UI::Shell::SHCreateMemStream,
    },
    core::{Result, factory},
};

enum Command {
    Button(Button),
    Seek(u64, TimeSpan),
}

impl Command {
    fn apply(self, m: &mut Model) -> bool {
        if m.current_track().is_none() {
            return false;
        }
        match self {
            Self::Button(Button::Play) if !m.wants_playback() => m.activate(Action::Play),
            Self::Button(Button::Pause) if m.wants_playback() => m.activate(Action::Play),
            Self::Button(Button::Next) => m.activate(Action::Next),
            Self::Button(Button::Previous) => m.activate(Action::Previous),
            Self::Seek(track, at) if track == m.load_gen && m.drag_progress.is_none() => {
                m.seek_to(Duration::from_nanos(
                    (at.Duration.max(0) as u64).saturating_mul(100),
                ));
            }
            _ => return false,
        }
        true
    }
}

fn ticks(d: Duration) -> TimeSpan {
    TimeSpan {
        Duration: (d.as_nanos() / 100).min(i64::MAX as u128) as i64,
    }
}

// The decoded artwork is already BGRA. A top-down bitmap can be shared with the shell
// without another file on disk or an extra request to the artwork server.
pub(super) fn thumbnail(pixels: &[u8]) -> Option<RandomAccessStreamReference> {
    if pixels.len() != (SIDE * SIDE * 4) as usize {
        return None;
    }
    let len = pixels.len() as u32;
    let mut bytes = Vec::with_capacity(54 + pixels.len());
    bytes.extend_from_slice(b"BM");
    for value in [
        54 + len,
        0,
        54,
        40,
        SIDE,
        (-(SIDE as i32)) as u32,
        (32 << 16) | 1,
        0,
        len,
        0,
        0,
        0,
        0,
    ] {
        bytes.extend_from_slice(&value.to_le_bytes());
    }
    bytes.extend_from_slice(pixels);
    let input = unsafe { SHCreateMemStream(Some(&bytes)) }?;
    let stream: IRandomAccessStream =
        unsafe { CreateRandomAccessStreamOverStream(&input, BSOS_DEFAULT) }.ok()?;
    RandomAccessStreamReference::CreateFromStream(&stream).ok()
}

#[derive(Default)]
struct Track {
    generation: u64,
    key: u64,
    name: String,
    artist: String,
    album: String,
}

pub struct Controls {
    session: Session,
    buttons: EventRegistrationToken,
    seeks: Option<EventRegistrationToken>,
    queue: Receiver<Command>,
    generation: Arc<AtomicU64>,
    active: Option<Track>,
    status: Option<Status>,
    position: Duration,
    duration: Duration,
    rate: f32,
}

impl Controls {
    pub fn new(hwnd: HWND) -> Result<Self> {
        let factory = factory::<Session, ISystemMediaTransportControlsInterop>()?;
        let session: Session = unsafe { factory.GetForWindow(hwnd) }?;
        session.SetIsEnabled(false)?;
        session.SetIsPlayEnabled(true)?;
        session.SetIsPauseEnabled(true)?;
        session.SetIsPreviousEnabled(true)?;
        session.SetIsNextEnabled(true)?;
        let (tx, queue) = sync_channel(64);
        let presses = tx.clone();
        let buttons = session.ButtonPressed(&TypedEventHandler::<
            Session,
            SystemMediaTransportControlsButtonPressedEventArgs,
        >::new(move |_, args| {
            if let Some(a) = args {
                let _ = presses.try_send(Command::Button(a.Button()?));
            }
            Ok(())
        }))?;
        let generation = Arc::new(AtomicU64::new(0));
        let track = Arc::clone(&generation);
        let seeks = session
            .PlaybackPositionChangeRequested(&TypedEventHandler::<
                Session,
                PlaybackPositionChangeRequestedEventArgs,
            >::new(move |_, args| {
                if let Some(a) = args {
                    let _ = tx.try_send(Command::Seek(
                        track.load(Ordering::Acquire),
                        a.RequestedPlaybackPosition()?,
                    ));
                }
                Ok(())
            }))
            .ok();
        Ok(Self {
            session,
            buttons,
            seeks,
            queue,
            generation,
            active: None,
            status: None,
            position: Duration::ZERO,
            duration: Duration::ZERO,
            rate: 0.,
        })
    }

    pub fn sync(&mut self, m: &mut Model) -> bool {
        let mut changed = false;
        while let Ok(cmd) = self.queue.try_recv() {
            changed |= cmd.apply(m);
        }
        let Some(t) = m.current_track() else {
            if self.active.take().is_some() {
                self.status = None;
                self.generation.store(0, Ordering::Release);
                self.disable();
            }
            return changed;
        };
        let metadata_changed = self.active.as_ref().is_none_or(|old| {
            old.generation != m.load_gen
                || old.key != m.cover_key
                || old.name != t.title
                || old.artist != t.artist
                || old.album != t.album
        });
        if metadata_changed {
            self.generation.store(m.load_gen, Ordering::Release);
            self.active = Some(Track {
                generation: m.load_gen,
                key: m.cover_key,
                name: t.title.clone(),
                artist: t.artist.clone(),
                album: t.album.clone(),
            });
            let _ = self.session.SetIsEnabled(true);
            if let Ok(display) = self.session.DisplayUpdater() {
                let _ = display.ClearAll();
                let _ = display.SetType(MediaPlaybackType::Music);
                if let Ok(p) = display.MusicProperties() {
                    let _ = p.SetTitle(&t.title.as_str().into());
                    let _ = p.SetArtist(&t.artist.as_str().into());
                    let _ = p.SetAlbumTitle(&t.album.as_str().into());
                }
                if let Some(image) = thumbnail(&m.cover_pixels) {
                    let _ = display.SetThumbnail(&image);
                }
                let _ = display.Update();
            }
        }
        let status = if m.loading_online {
            Status::Changing
        } else {
            match m.player.state() {
                State::Loading => Status::Changing,
                State::Playing => Status::Playing,
                State::Paused => Status::Paused,
                _ => Status::Stopped,
            }
        };
        let duration = m.duration().unwrap_or_default();
        let position = m.position().min(duration);
        let status_changed = self.status != Some(status);
        if status_changed {
            let _ = self.session.SetPlaybackStatus(status);
            self.status = Some(status);
        }
        let rate_changed = self.rate != m.settings.playback_speed;
        if rate_changed {
            self.rate = m.settings.playback_speed;
            let _ = self.session.SetPlaybackRate(f64::from(self.rate));
        }
        if metadata_changed
            || status_changed
            || rate_changed
            || self.duration != duration
            || (status != Status::Playing && self.position != position)
            || self.position.abs_diff(position) >= Duration::from_secs(1)
        {
            self.position = position;
            self.duration = duration;
            let _ = self.timeline();
        }
        changed
    }

    fn timeline(&self) -> Result<()> {
        let timeline = Timeline::new()?;
        timeline.SetStartTime(ticks(Duration::ZERO))?;
        timeline.SetMinSeekTime(ticks(Duration::ZERO))?;
        timeline.SetEndTime(ticks(self.duration))?;
        timeline.SetMaxSeekTime(ticks(self.duration))?;
        timeline.SetPosition(ticks(self.position))?;
        self.session.UpdateTimelineProperties(&timeline)
    }

    fn disable(&self) {
        let _ = self.session.SetPlaybackStatus(Status::Closed);
        let _ = self.session.SetIsEnabled(false);
        if let Ok(display) = self.session.DisplayUpdater() {
            let _ = display.ClearAll();
            let _ = display.Update();
        }
    }
}

impl Drop for Controls {
    fn drop(&mut self) {
        let _ = self.session.RemoveButtonPressed(self.buttons);
        if let Some(token) = self.seeks.take() {
            let _ = self.session.RemovePlaybackPositionChangeRequested(token);
        }
        self.disable();
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use cloudy_playback::Player;
    use cloudy_storage::AppDirs;

    // Repeated play and pause requests are idempotent, and seeks cannot follow a track change.
    #[test]
    fn transport_commands() -> cloudy_playback::Result<()> {
        let root = std::env::temp_dir().join(format!("cloudy-transport-{}", fastrand::u64(..)));
        let (player, _out) = Player::offline(48000)?;
        let path = std::path::PathBuf::from(env!("CARGO_MANIFEST_DIR"))
            .join("../../tests/fixtures/player/seek.flac");
        let mut m = Model::new(
            AppDirs::from_root(root),
            player,
            vec![path.clone(), path],
            None,
            true,
            Duration::ZERO,
        );
        while !m.ready() {
            m.tick(0.)?;
            std::thread::yield_now();
        }
        assert!(Command::Button(Button::Play).apply(&mut m));
        assert!(!Command::Button(Button::Play).apply(&mut m));
        assert!(!m.player.is_paused());
        assert!(Command::Button(Button::Pause).apply(&mut m));
        assert!(!Command::Button(Button::Pause).apply(&mut m));
        assert!(m.player.is_paused());
        let current = m.load_gen;
        let position = TimeSpan {
            Duration: 17_500_000,
        };
        assert!(Command::Seek(current, position).apply(&mut m));
        assert_eq!(m.position(), Duration::from_millis(1750));
        assert!(Command::Button(Button::Next).apply(&mut m));
        assert_eq!(m.queue.cursor(), Some(1));
        assert!(!Command::Seek(current, position).apply(&mut m));
        assert_eq!(m.position(), Duration::ZERO);
        m.loading_online = true;
        assert!(Command::Seek(m.load_gen, position).apply(&mut m));
        assert_eq!(m.position(), Duration::from_millis(1750));
        assert_eq!(ticks(m.position()).Duration, position.Duration);
        Ok(())
    }
}
