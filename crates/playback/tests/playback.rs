use cloudy_playback::{Player, Renderer, Result, State};
use std::{
    path::{Path, PathBuf},
    time::Duration,
};

fn sample(name: &str) -> PathBuf {
    Path::new(env!("CARGO_MANIFEST_DIR"))
        .join("../../tests/fixtures/player")
        .join(name)
}

// Progressive playback must deliver the same samples before the final chunk and across EOF.
#[test]
fn progressive_matches_file() -> Result<()> {
    let source = sample("seek.flac");
    let bytes = std::fs::read(&source)?;
    let path = std::env::temp_dir().join(format!("cloudy-progressive-{}.flac", fastrand::u64(..)));
    let mut download = cloudy_playback::stream::Download::new(&path, Some(bytes.len() as u64))?;
    let (mut player, mut output) = Player::offline(48000)?;
    player.play_stream(download.stream().unwrap(), Duration::ZERO, false);
    let split = bytes.len() * 3 / 4;
    download.append(&bytes[..split])?;
    let mut reference = Renderer::open(&source, 48000)?;
    let mut audio = [0.; 1024];
    let mut expected = [[0.; 2]; 512];
    let mut frames = 0;
    let mut pending = Some(download);
    while player.state() != State::Ended {
        player.update();
        assert_ne!(player.state(), State::Failed, "{:?}", player.error());
        let n = output.write(&mut audio, 2);
        if n == 0 {
            std::thread::yield_now();
            continue;
        }
        assert_eq!(reference.render(&mut expected[..n])?, n);
        assert_eq!(&audio[..n * 2], expected[..n].as_flattened());
        frames += n;
        if let Some(mut download) = pending.take() {
            assert!(!path.exists());
            download.append(&bytes[split..])?;
            download.finish()?;
        }
    }
    assert_eq!(frames, 240000);
    assert_eq!(std::fs::read(&path)?, bytes);
    std::fs::remove_file(path)?;
    Ok(())
}

// A song change must preempt a stalled stream even if its writer never publishes another byte.
#[test]
fn stalled_stream_can_be_replaced() -> Result<()> {
    let path = std::env::temp_dir().join(format!("cloudy-stalled-{}.flac", fastrand::u64(..)));
    let download = cloudy_playback::stream::Download::new(&path, Some(512000))?;
    let (mut player, mut output) = Player::offline(48000)?;
    player.play_stream(download.stream().unwrap(), Duration::ZERO, false);
    player.play(vec![sample("seek.flac")], 0);
    let mut audio = [0.; 1024];
    loop {
        player.update();
        assert_ne!(player.state(), State::Failed, "{:?}", player.error());
        if output.write(&mut audio, 2) > 0 {
            break;
        }
        std::thread::yield_now();
    }
    assert!(player.current_stream().is_none());
    assert!(player.position() > Duration::ZERO);
    drop(download);
    assert!(!path.exists());
    Ok(())
}

// A newer seek supersedes a failed load and any delayed frames from the earlier song.
#[test]
fn paused_skip_then_seek() -> Result<()> {
    let (mut player, mut output) = Player::offline(48000)?;
    let path = sample("seek.flac");
    player.play(
        vec![sample("missing.flac"), sample("sine.m4a"), path.clone()],
        0,
    );
    player.step(false);
    player.jump(2);
    player.pause(true);
    let pos = Duration::from_millis(450);
    player.seek(Duration::from_millis(750));
    player.seek(pos);
    let mut expected = [[0.; 2]; 512];
    let mut reference = Renderer::open(&path, 48000)?;
    reference.seek(pos)?;
    reference.render(&mut expected)?;
    while player.state() == State::Loading {
        player.update();
        std::thread::yield_now();
    }
    assert_eq!(player.state(), State::Paused, "{:?}", player.error());
    let mut audio = [0.; 1024];
    assert_eq!(output.write(&mut audio, 2), 0);
    assert_eq!(player.position(), pos);
    player.pause(false);
    let mut n = 0;
    while n < 512 {
        player.update();
        assert_eq!(player.state(), State::Playing, "{:?}", player.error());
        n += output.write(&mut audio[2 * n..], 2);
        std::thread::yield_now();
    }
    assert!(audio == expected.as_flattened());
    assert_eq!(
        player.position(),
        pos + Duration::from_secs_f64(512. / 48000.)
    );
    player.pause(true);
    let paused = player.position();
    player.set_speed(2.);
    assert_eq!(player.position(), paused);
    player.stop();
    assert_eq!(output.write(&mut audio, 2), 0);
    assert_eq!(player.position(), Duration::ZERO);
    Ok(())
}

// Natural advancement waits for the callback to drain the previous track, including its last partial block.
#[test]
fn plays_every_frame_once() -> Result<()> {
    let (mut player, mut output) = Player::offline(44100)?;
    let paths = vec![sample("sine-alac.m4a"), sample("sine.m4a")];
    let mut expected = 0;
    for path in &paths {
        let mut r = Renderer::open(path, 44100)?;
        let mut block = [[0.; 2]; 1024];
        loop {
            let n = r.render(&mut block)?;
            expected += n;
            if n == 0 {
                break;
            }
        }
    }
    player.play(paths, 0);
    let mut n = 0;
    let mut buf = [0.; 454];
    while player.state() != State::Ended {
        player.update();
        assert!(player.error().is_none(), "{:?}", player.error());
        let read = output.write(&mut buf, 2);
        n += read;
        if read == 0 {
            std::thread::yield_now();
        }
    }
    assert_eq!(player.queue().cursor(), Some(1));
    assert_eq!(n, expected);
    Ok(())
}

// Staging a next track crossfades smoothly inside the decode worker and promotes without audio drop.
#[test]
fn automix_crossfades_into_next_track() -> Result<()> {
    use cloudy_playback::{
        TransitionPlan,
        automix::{KeyRel, MixStyle, TempoRel},
    };
    let (mut player, mut output) = Player::offline(48000)?;
    let first = sample("seek.flac");
    let second = sample("sine.m4a");
    player.play(vec![first], 0);

    let mut staged = false;
    let mut transitioned = false;
    let mut buf = [0.0f32; 512];
    let mut total_samples = 0usize;
    let deadline = std::time::Instant::now() + Duration::from_secs(5);
    while std::time::Instant::now() < deadline && player.state() != State::Ended {
        player.update();
        assert!(player.error().is_none(), "{:?}", player.error());
        if !staged && player.state() == State::Playing {
            staged = true;
            player.stage_next(
                second.clone(),
                TransitionPlan {
                    start_out: Duration::from_millis(400),
                    entry_in: Duration::ZERO,
                    overlap: Duration::from_millis(250),
                    style: MixStyle::BassSwap,
                    key_rel: KeyRel::Compatible,
                    tempo_rel: TempoRel::Locked,
                    stretch: 1.0,
                    why: "test".into(),
                },
            );
        }
        if player.take_transitioned() {
            transitioned = true;
            break;
        }
        let n = output.write(&mut buf, 2);
        total_samples += n;
        if n == 0 {
            std::thread::sleep(Duration::from_millis(1));
        }
    }
    assert!(staged, "initial track never entered Playing");
    assert!(transitioned, "AutoMix transition never fired");
    assert!(total_samples > 48000 / 2, "too few samples rendered");
    Ok(())
}
