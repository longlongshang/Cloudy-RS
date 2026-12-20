//! A device-free end-to-end check and a command-line client for local files.
use cloudy_playback::{Player, Result, State, queue::Mode};
use std::{
    io::{self, BufRead},
    path::PathBuf,
    sync::mpsc,
    thread,
    time::Duration,
};

fn main() -> Result<()> {
    let mut args = std::env::args_os().skip(1);
    let action = args.next();
    let paths: Vec<PathBuf> = args.map(PathBuf::from).collect();
    match action.as_deref().and_then(|s| s.to_str()) {
        Some("--check") if !paths.is_empty() => check(paths),
        Some("--play") if !paths.is_empty() => play(paths),
        Some("--help") | None => {
            println!("cloudy-playback --check FILE...\ncloudy-playback --play FILE...");
            Ok(())
        }
        Some("--version") | Some("-V") => {
            println!("cloudy-playback {}", env!("CARGO_PKG_VERSION"));
            Ok(())
        }
        _ => Err("use --check FILE... or --play FILE...".into()),
    }
}

fn check(paths: Vec<PathBuf>) -> Result<()> {
    let (mut player, mut out) = Player::offline(48000)?;
    player.play(paths, 0);
    let mut buf = [0.; 1024];
    let mut peak = 0f32;
    let mut frames = 0;
    let mut row = None;
    loop {
        player.update();
        if let Some(e) = player.error() {
            return Err(e.to_owned().into());
        }
        if player.queue().cursor() != row {
            row = player.queue().cursor();
            println!(
                "{} frames so far, checking {}",
                frames,
                player.queue().current().unwrap().display()
            );
        }
        if player.state() == State::Ended {
            break;
        }
        let n = out.write(&mut buf, 2);
        if n == 0 {
            thread::sleep(Duration::from_millis(1));
            continue;
        }
        frames += n;
        for x in &buf[..n * 2] {
            peak = peak.max(f32::abs(*x));
        }
    }
    println!(
        "{} tracks, {frames} stereo frames at 48000 Hz, peak {peak:.5}",
        player.queue().items().len()
    );
    if frames == 0 {
        return Err("no audio decoded".into());
    }
    Ok(())
}

fn play(paths: Vec<PathBuf>) -> Result<()> {
    let mut player = Player::open()?;
    player.set_volume(0.5);
    player.play(paths, 0);
    let (tx, rx) = mpsc::channel();
    thread::spawn(move || {
        for line in io::stdin()
            .lock()
            .lines()
            .map_while(std::result::Result::ok)
        {
            if tx.send(line).is_err() {
                break;
            }
        }
    });
    println!("p 暂停或继续 / n 下一首 / b 上一首 / s 秒数 / v 音量 0-100 / m 切换模式 / q 退出");
    let mut row = None;
    loop {
        player.update();
        if let Some(e) = player.error() {
            return Err(e.to_owned().into());
        }
        if player.state() == State::Ended {
            return Ok(());
        }
        if row != player.queue().cursor() {
            row = player.queue().cursor();
            println!("{}", player.queue().current().unwrap().display());
        }
        if let Ok(line) = rx.try_recv() {
            let mut cmd = line.split_whitespace();
            match cmd.next() {
                Some("q") => break,
                Some("n") => player.step(false),
                Some("b") => player.step(true),
                Some("p") => player.pause(!player.is_paused()),
                Some("s") => {
                    if let Some(d) = cmd
                        .next()
                        .and_then(|s| s.parse().ok())
                        .and_then(|x| Duration::try_from_secs_f64(x).ok())
                    {
                        player.seek(d);
                    }
                }
                Some("v") => {
                    if let Some(v) = cmd.next().and_then(|s| s.parse::<f32>().ok()) {
                        player.set_volume(v / 100.);
                    }
                }
                Some("m") => {
                    player.set_mode(match player.queue().mode() {
                        Mode::Order => Mode::Loop,
                        Mode::Loop => Mode::One,
                        Mode::One => Mode::Shuffle,
                        Mode::Shuffle => Mode::Order,
                    });
                    println!("{:?}", player.queue().mode());
                }
                _ => println!("{:.2}s", player.position().as_secs_f64()),
            }
        }
        thread::sleep(Duration::from_millis(10));
    }
    Ok(())
}
