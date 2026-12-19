use cloudy_playback::{Player, Renderer, Result, State};
use std::{
    path::{Path, PathBuf},
    time::Duration,
};

fn sample(name: &str) -> PathBuf {
    Path::new(env!("CARGO_MANIFEST_DIR"))
        .join("../../internal/player/testdata")
        .join(name)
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
