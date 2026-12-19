//! Full Now Playing overlay: cover-extracted atmospheric backdrop, Apple Music
//! staggered spring lyrics with smooth offscreen depth-of-field blur & left-anchor
//! focus scaling, Flow mode, real-time 48-band stereo FFT Analysis, and Queue tab.
use crate::{
    art::{CoverPalette, SIDE},
    canvas::{Canvas, Text, rect},
    model::{Action, Modal, Model, NpTab, SliderKind},
    theme::{CORNER_MD, CORNER_SM, Color, WHITE},
    view::{draw_progress_bar, format_clock, is_active},
};
use cloudy_core::lyrics::Line;
use cloudy_playback::{Result, State, queue::Mode};
use cloudy_storage::settings::{BackdropStyle, MotionLevel};

pub fn draw_now_playing(c: &mut Canvas, m: &mut Model) -> Result<()> {
    let w = c.width;
    let h = c.height;
    let bass = m.analysis.bass_energy;
    let motion = m.motion_enabled();
    let style = if m.settings.power_saver {
        BackdropStyle::Static
    } else {
        m.settings.backdrop
    };
    draw_backdrop(c, style, m.cover_palette, m.backdrop_phase, bass, motion)?;

    draw_top_strip(c, m, w)?;

    match m.np_tab {
        NpTab::Lyrics => draw_lyrics_split(c, m, w, h)?,
        NpTab::Flow => draw_flow_stage(c, m, w, h)?,
        NpTab::Analysis => draw_analysis_pane(c, m, w, h)?,
        NpTab::Queue => draw_np_queue(c, m, w, h)?,
    }
    Ok(())
}

/// Renders all 5 Cloudy dynamic backdrop modes (`Silk`, `Smoke`, `Ripple`, `Pixel`, `Static`)
/// identically on both Windows Direct2D and Linux `tiny-skia`.
fn draw_backdrop(
    c: &Canvas,
    style: BackdropStyle,
    pal: CoverPalette,
    phase: f32,
    bass: f32,
    motion: bool,
) -> Result<()> {
    let w = c.width;
    let h = c.height;
    let t = if motion { phase } else { 0.0 };
    match style {
        BackdropStyle::Silk => {
            c.backdrop_cover(pal, phase, bass, motion)?;
        }
        BackdropStyle::Static => {
            c.backdrop_cover(pal, 0.0, 0.0, false)?;
        }
        BackdropStyle::Smoke => {
            c.backdrop_cover(pal, 0.0, 0.0, false)?;
            let plumes = [
                (0.18, 0.30, 0.56, 0.28, pal.glow_a, 0.34, 0.21f32, 0.0f32),
                (0.76, 0.24, 0.52, 0.30, pal.glow_b, 0.30, 0.17, 1.3),
                (
                    0.48,
                    0.68,
                    0.64,
                    0.32,
                    pal.accent,
                    0.22 + bass * 0.08,
                    0.14,
                    2.6,
                ),
                (0.84, 0.78, 0.48, 0.28, pal.glow_a, 0.24, 0.19, 4.1),
            ];
            for (fx, fy, rx, ry, rgb, a, sp, off) in plumes {
                let cx = w * (fx + 0.09 * (t * sp + off).sin());
                let cy = h * (fy + 0.07 * (t * sp * 0.8 + off).cos());
                c.radial_glow(cx, cy, w * rx, h * ry, rgb, a)?;
            }
            c.fill_rect(rect(0.0, 0.0, w, h), Color::rgba(0x0b0c10, 0.22));
        }
        BackdropStyle::Ripple => {
            c.backdrop_cover(pal, t * 0.4, bass, motion)?;
            let cx = w * 0.30;
            let cy = h * 0.46;
            let max_r = w.max(h) * 0.92;
            c.radial_glow(
                cx,
                cy,
                w * 0.36 * (1.0 + bass * 0.18),
                h * 0.42 * (1.0 + bass * 0.18),
                pal.accent,
                0.24,
            )?;
            for i in 0..5 {
                let prog = (t * 0.11 + i as f32 * 0.20).fract();
                let rad = 90.0 + prog * max_r;
                let alpha = (1.0 - prog).powf(1.5) * (0.20 + bass * 0.12);
                let ring_rgb = if i % 2 == 0 { pal.glow_a } else { pal.accent };
                c.pane_outline(
                    rect(cx - rad, cy - rad, rad * 2.0, rad * 2.0),
                    rad,
                    Color::rgba(ring_rgb, alpha),
                    2.2,
                );
            }
        }
        BackdropStyle::Pixel => {
            c.backdrop_cover(pal, 0.0, 0.0, false)?;
            let cols = 16usize;
            let rows = 10usize;
            let cw = w / cols as f32;
            let ch = h / rows as f32;
            let gap = 5.0;
            let swatches = [pal.glow_a, pal.glow_b, pal.accent, pal.top];
            for r in 0..rows {
                for col in 0..cols {
                    let wave = ((col as f32 * 0.55 + t * 0.75).sin()
                        * (r as f32 * 0.62 - t * 0.55).cos()
                        + 1.0)
                        * 0.5;
                    let alpha = 0.04 + wave * (0.14 + bass * 0.08);
                    let rgb = swatches[(r * 3 + col) % swatches.len()];
                    c.pane(
                        rect(
                            col as f32 * cw + gap * 0.5,
                            r as f32 * ch + gap * 0.5,
                            (cw - gap).max(4.0),
                            (ch - gap).max(4.0),
                        ),
                        8.0,
                        rgb,
                        alpha,
                    );
                }
            }
            c.fill_rect(rect(0.0, 0.0, w, h), Color::rgba(0x0b0b0e, 0.24));
        }
    }
    Ok(())
}

fn draw_top_strip(c: &mut Canvas, m: &mut Model, w: f32) -> Result<()> {
    // Left close chevron (⌄)
    let close_r = rect(24.0, 18.0, 36.0, 36.0);
    m.hits.push(close_r, Action::CloseNowPlaying);
    if is_active(m, Action::CloseNowPlaying) {
        c.pane(close_r, 18.0, WHITE, 0.14);
    }
    c.stroke((35.0, 33.0), (42.0, 40.0), 2.0, 0.78);
    c.stroke((42.0, 40.0), (49.0, 33.0), 2.0, 0.78);

    // Centered mode segmented control (30px tall, 999 radius per docs/ui.md)
    let tabs = [
        (NpTab::Lyrics, "歌词"),
        (NpTab::Flow, "律动"),
        (NpTab::Analysis, "分析"),
        (NpTab::Queue, "队列"),
    ];
    let seg_w = 248.0;
    let seg_x = (w - seg_w) * 0.5;
    let seg_y = 21.0;
    c.pane(rect(seg_x, seg_y, seg_w, 30.0), 15.0, WHITE, 0.10);
    let item_w = (seg_w - 6.0) / tabs.len() as f32;
    for (i, (tab, label)) in tabs.into_iter().enumerate() {
        let ir = rect(seg_x + 3.0 + i as f32 * item_w, seg_y + 3.0, item_w, 24.0);
        let action = Action::SetNpTab(tab);
        m.hits.push(ir, action);
        if m.np_tab == tab {
            c.pane(ir, 12.0, WHITE, 0.22);
        } else if is_active(m, action) {
            c.pane(ir, 12.0, WHITE, 0.08);
        }
        let t = c.layout_weight(label, 12.5, 600, 200.0)?;
        c.text(
            &t,
            ir.left + (item_w - t.width) * 0.5,
            ir.top + 12.0,
            if m.np_tab == tab { 0.98 } else { 0.65 },
        );
    }

    // Right quick tool buttons (responsive so they never collide with centered tabs)
    let next_backdrop = {
        let all = BackdropStyle::ALL;
        let idx = all
            .iter()
            .position(|&s| s == m.settings.backdrop)
            .unwrap_or(0);
        all[(idx + 1) % all.len()]
    };
    let mut tools: Vec<(Action, &str, bool)> = vec![
        (
            Action::ToggleFullscreen,
            if m.fullscreen { "退出" } else { "全屏" },
            m.fullscreen,
        ),
        (
            Action::OpenModal(Modal::Settings(crate::model::SettingsTab::Playback)),
            "设置",
            false,
        ),
        (
            Action::OpenModal(Modal::Effects),
            "音效",
            m.settings.effects.enabled,
        ),
        (
            Action::ToggleDesktopLyrics,
            "桌面词",
            m.settings.desktop_lyrics,
        ),
        (Action::ToggleRoman, "音", m.settings.lyric_roman),
        (Action::ToggleTrans, "译", m.settings.lyric_trans),
    ];
    if w >= 1000.0 {
        tools.insert(1, (Action::ToggleMiniMode, "迷", m.mini_mode));
        tools.insert(
            4,
            (
                Action::SetBackdrop(next_backdrop),
                m.settings.backdrop.label(),
                m.settings.backdrop != BackdropStyle::Silk,
            ),
        );
    }

    let min_x = seg_x + seg_w + 14.0;
    let mut rx = w - 24.0;
    for (action, label, active) in tools {
        let t = c.layout_weight(label, 12.0, 600, 120.0)?;
        let bw = (t.width + 18.0).max(30.0);
        if rx - bw < min_x {
            break;
        }
        rx -= bw;
        let br = rect(rx, 21.0, bw, 30.0);
        m.hits.push(br, action);
        if active {
            c.pane(br, 15.0, WHITE, 0.22);
        } else if is_active(m, action) {
            c.pane(br, 15.0, WHITE, 0.11);
        }
        c.text(
            &t,
            br.left + (bw - t.width) * 0.5,
            br.top + 15.0,
            if active { 0.98 } else { 0.68 },
        );
        rx -= 6.0;
    }
    Ok(())
}

fn draw_lyrics_split(c: &mut Canvas, m: &mut Model, w: f32, h: f32) -> Result<()> {
    let scale = (h / 700.0).clamp(0.68, 1.22);
    let left_x = (w * 0.078).clamp(36.0, 140.0);
    let col_w = (288.0 * scale).max(w * 0.24).min(w * 0.34).min(460.0);
    let cover_size = (h - 455.0 * scale).min(col_w).max(120.0);
    let top_y = ((h - cover_size - 240.0 * scale) * 0.5).max(74.0);
    let seek_y = top_y + cover_size + 132.0 * scale;
    let ctrl_y = seek_y + 68.0 * scale;
    let vol_y = ctrl_y + 56.0 * scale;
    let lyric_x = left_x + col_w + (w * 0.072).clamp(36.0, 130.0);

    draw_left_column(
        c, m, left_x, col_w, cover_size, top_y, seek_y, ctrl_y, vol_y, scale,
    )?;
    draw_apple_lyrics(c, m, lyric_x, h, scale)?;
    Ok(())
}

#[allow(clippy::too_many_arguments)]
fn draw_left_column(
    c: &mut Canvas,
    m: &mut Model,
    x: f32,
    width: f32,
    cover_size: f32,
    top_y: f32,
    seek_y: f32,
    ctrl_y: f32,
    vol_y: f32,
    scale: f32,
) -> Result<()> {
    let mid = x + width * 0.5;
    let cover_r = rect(mid - cover_size * 0.5, top_y, cover_size, cover_size);
    c.shadow(cover_r, CORNER_MD, 20, 16.0, 0.36);
    c.pane(cover_r, CORNER_MD, 0x3b3d46, 0.92);
    if !c.artwork_cached(cover_r, CORNER_MD, m.cover_key, SIDE, &m.cover_pixels)? {
        // Minimal music note placeholder
        let note = c.layout_weight("♪", cover_size * 0.28, 400, 200.0)?;
        c.text(
            &note,
            mid - note.width * 0.5,
            top_y + cover_size * 0.5,
            0.22,
        );
    }

    let (title, artist, album, artist_id) = m
        .current_track()
        .map(|t| {
            (
                if t.title.is_empty() {
                    "未选择歌曲".to_owned()
                } else {
                    t.title.clone()
                },
                if t.artist.is_empty() {
                    "未知歌手".to_owned()
                } else {
                    t.artist.clone()
                },
                if t.album.is_empty() {
                    "未知专辑".to_owned()
                } else {
                    t.album.clone()
                },
                t.artist_id,
            )
        })
        .unwrap_or_else(|| ("未选择歌曲".into(), "Cloudy-RS".into(), "".into(), 0));

    // Social & download micro-actions aligned right of title row (♥, 评, ↓)
    let action_y = top_y + cover_size + 32.0 * scale;
    let liked = m.is_current_liked();
    let quick = [
        (Action::DownloadCurrent, "↓", false),
        (Action::OpenComments, "评", m.modal == Modal::Comments),
        (
            Action::ToggleLikeCurrent,
            if liked { "♥" } else { "♡" },
            liked,
        ),
    ];
    let mut qx = x + width;
    for (act, lbl, active) in quick {
        qx -= 28.0;
        let qr = rect(qx, action_y, 28.0, 28.0);
        m.hits.push(qr, act);
        if active {
            c.pane(qr, 14.0, WHITE, 0.20);
        } else if is_active(m, act) {
            c.pane(qr, 14.0, WHITE, 0.12);
        }
        let qt = c.layout_weight(lbl, 13.5, 600, 28.0)?;
        c.text_colored(
            &qt,
            qr.left + (28.0 - qt.width) * 0.5,
            qr.top + 14.0,
            if act == Action::ToggleLikeCurrent && liked {
                m.palette().accent.rgb
            } else {
                WHITE
            },
            if active { 0.98 } else { 0.78 },
        );
        qx -= 4.0;
    }

    let title_w = (qx - x - 6.0).max(80.0);
    c.clip(rect(x, top_y + cover_size + 12.0, title_w, 50.0 * scale));
    let title_t = c.layout_weight(&title, 22.0 * scale, 700, 65536.0)?;
    c.text(&title_t, x, top_y + cover_size + 46.0 * scale, 0.98);
    c.pop();

    let sub = if album.is_empty() {
        artist
    } else {
        format!("{artist}  —  {album}")
    };
    let sub_y = top_y + cover_size + 78.0 * scale;
    c.clip(rect(x, sub_y - 16.0, width, 32.0));
    let sub_t = c.layout_weight(&sub, 15.0 * scale, 400, 65536.0)?;
    if artist_id > 0 {
        let art_r = rect(x, sub_y - 12.0, sub_t.width.min(width), 24.0);
        m.hits.push(art_r, Action::OpenArtist(artist_id));
        c.text(
            &sub_t,
            x,
            sub_y,
            if is_active(m, Action::OpenArtist(artist_id)) {
                0.96
            } else {
                0.66
            },
        );
    } else {
        c.text(&sub_t, x, sub_y, 0.64);
    }
    c.pop();

    // Progress bar + elapsed / quality badge / remaining
    let pos = m.time();
    let duration = m.duration().unwrap_or_default();
    let progress = if duration.is_zero() {
        0.0
    } else {
        pos.as_secs_f32() / duration.as_secs_f32()
    };
    let seek_hit = rect(x, seek_y - 12.0, width, 24.0);
    m.hits.push(seek_hit, Action::Slider(SliderKind::Progress));
    draw_progress_bar(
        c,
        x,
        seek_y,
        width,
        progress,
        is_active(m, Action::Slider(SliderKind::Progress)),
        WHITE,
        0.95,
        0.20,
    );

    c.label(&format_clock(pos), x, seek_y + 19.0, 11.0, false, 0.65)?;
    let rem_text = format!("-{}", format_clock(duration.saturating_sub(pos)));
    let rem = c.layout(&rem_text, 11.0, false)?;
    c.text(&rem, x + width - rem.width, seek_y + 19.0, 0.65);

    // Quality badge centered under progress bar (matching go-dark.png!)
    let badge = if !m.quality_badge.is_empty() {
        m.quality_badge.as_str()
    } else {
        m.settings.quality.label()
    };
    let bt = c.layout_weight(badge, 10.5, 600, 120.0)?;
    let bw = bt.width + 12.0;
    let br = rect(mid - bw * 0.5, seek_y + 10.5, bw, 17.0);
    let gold = matches!(badge, "无损" | "Hi-Res" | "超清母带");
    let badge_rgb = if gold { 0xe6c373 } else { WHITE };
    c.pane_outline(br, 4.0, Color::rgba(badge_rgb, 0.68), 1.0);
    c.text_colored(&bt, br.left + 6.0, br.top + 8.5, badge_rgb, 0.88);

    // Transport buttons
    let gap = (width / 4.4).min(58.0);
    let buttons = [
        (Action::Mode, -1.6),
        (Action::Previous, -0.8),
        (Action::Play, 0.0),
        (Action::Next, 0.8),
        (Action::OpenModal(Modal::QueueDrawer), 1.6),
    ];
    for (action, slot) in buttons {
        let cx = mid + slot * gap;
        let br = rect(cx - 21.0, ctrl_y - 21.0, 42.0, 42.0);
        m.hits.push(br, action);
        let pressed = m.pressed.is_some_and(|(a, _)| a == action);
        if is_active(m, action) {
            c.pane(br, 21.0, WHITE, if pressed { 0.18 } else { 0.10 });
        }
        let k = if pressed { 0.88 } else { 1.0 };
        draw_transport_icon(c, m, action, cx, ctrl_y, k, WHITE)?;
    }

    // Volume bar
    let mute_r = rect(x, vol_y - 14.0, 28.0, 28.0);
    m.hits.push(mute_r, Action::Mute);
    let vx = x + 13.0;
    c.shape(
        &[
            (vx - 6.0, vol_y - 3.0),
            (vx - 2.5, vol_y - 3.0),
            (vx + 1.5, vol_y - 7.0),
            (vx + 1.5, vol_y + 7.0),
            (vx - 2.5, vol_y + 3.0),
            (vx - 6.0, vol_y + 3.0),
        ],
        0.72,
    )?;
    if m.volume <= 0.001 {
        c.stroke((vx + 5.0, vol_y - 3.0), (vx + 10.0, vol_y + 3.0), 1.5, 0.72);
        c.stroke((vx + 5.0, vol_y + 3.0), (vx + 10.0, vol_y - 3.0), 1.5, 0.72);
    } else {
        c.stroke((vx + 5.0, vol_y - 4.0), (vx + 7.5, vol_y), 1.5, 0.72);
        c.stroke((vx + 7.5, vol_y), (vx + 5.0, vol_y + 4.0), 1.5, 0.72);
    }
    let vol_hit = rect(x + 34.0, vol_y - 12.0, width - 34.0, 24.0);
    m.hits.push(vol_hit, Action::Slider(SliderKind::Volume));
    draw_progress_bar(
        c,
        x + 34.0,
        vol_y,
        width - 34.0,
        m.volume,
        is_active(m, Action::Slider(SliderKind::Volume)),
        WHITE,
        0.92,
        0.20,
    );
    Ok(())
}

pub fn draw_transport_icon(
    c: &mut Canvas,
    m: &Model,
    action: Action,
    cx: f32,
    cy: f32,
    k: f32,
    color: u32,
) -> Result<()> {
    match action {
        Action::Mode => match m.queue_mode {
            Mode::Order => {
                for dy in [-5.0, 0.0, 5.0] {
                    c.stroke_colored(
                        (cx - 7.5, cy + dy),
                        (cx + if dy < 0.0 { 6.0 } else { 2.0 }, cy + dy),
                        1.6,
                        color,
                        0.72,
                    );
                }
                c.stroke_colored((cx + 6.0, cy), (cx + 6.0, cy + 7.0), 1.6, color, 0.72);
                c.stroke_colored((cx + 3.5, cy + 4.5), (cx + 6.0, cy + 7.0), 1.6, color, 0.72);
                c.stroke_colored((cx + 6.0, cy + 7.0), (cx + 8.5, cy + 4.5), 1.6, color, 0.72);
            }
            mode => {
                let sym = match mode {
                    Mode::Loop => "↻",
                    Mode::One => "①",
                    _ => "⇄",
                };
                let t = c.layout_weight(sym, 16.5, 600, 60.0)?;
                c.text_colored(&t, cx - t.width * 0.5, cy, color, 0.85);
            }
        },
        Action::Play => {
            if m.player.is_paused()
                || matches!(m.player.state(), State::Idle | State::Ended | State::Failed)
            {
                c.shape_colored(
                    &[
                        (cx - 7.0 * k, cy - 12.0 * k),
                        (cx + 12.0 * k, cy),
                        (cx - 7.0 * k, cy + 12.0 * k),
                    ],
                    color,
                    0.98,
                )?;
            } else {
                for dx in [-7.5, 2.0] {
                    c.pane(
                        rect(cx + dx * k, cy - 11.0 * k, 5.5 * k, 22.0 * k),
                        2.0,
                        color,
                        0.98,
                    );
                }
            }
        }
        Action::Previous | Action::Next => {
            let sign = if action == Action::Previous { -k } else { k };
            for d in [-9.5, 0.0] {
                c.shape_colored(
                    &[
                        (cx + sign * d, cy - 7.5 * k),
                        (cx + sign * (d + 10.5), cy),
                        (cx + sign * d, cy + 7.5 * k),
                    ],
                    color,
                    0.95,
                )?;
            }
        }
        Action::OpenModal(Modal::QueueDrawer) => {
            for dy in [-5.0, 0.0, 5.0] {
                c.stroke_colored((cx - 7.5, cy + dy), (cx + 7.5, cy + dy), 1.6, color, 0.75);
            }
        }
        _ => {}
    }
    Ok(())
}

fn highlight_width(layout: &Text, line: &Line, at: i64) -> f32 {
    if !line.timed {
        return layout.width;
    }
    let mut offset = 0;
    for word in &line.words {
        let next = offset + word.text.encode_utf16().count();
        if at < word.end {
            let t = ((at - word.start) as f64 / (word.end - word.start).max(1) as f64)
                .clamp(0.0, 1.0) as f32;
            let left = layout.offset(offset);
            return left + (layout.offset(next) - left) * t;
        }
        offset = next;
    }
    layout.width
}

fn draw_apple_lyrics(c: &mut Canvas, m: &mut Model, lx: f32, h: f32, scale: f32) -> Result<()> {
    let width = (c.width - lx - 48.0).max(120.0);
    let center_y = h * 0.44;
    let step = 76.0 * scale * m.settings.lyric_scale.clamp(0.8, 1.3);

    if m.lyrics.0.is_empty() {
        let msg = if m.loading_online || !m.lyrics_loaded {
            "正在加载歌词…"
        } else {
            "纯音乐，请欣赏"
        };
        c.label(msg, lx, center_y, 24.0, true, 0.46)?;
        return Ok(());
    }

    let active = m.active_lyric();
    let at_ns = m.ns();
    let row_start = (m.focus - (center_y / step) - 1.5).max(0.0) as usize;
    let shown = (h / step).ceil() as usize + 4;
    let do_blur = m.settings.lyric_blur
        && !m.settings.power_saver
        && m.settings.motion != MotionLevel::Off
        && m.follow
        && m.settings.lyric_blur_level > 0.01;

    // Interlude 3-dot animation during long instrumental breaks (> 5s before next line)
    if let Some(next_idx) = active.map(|i| i + 1).or(Some(0))
        && let Some(next_line) = m.lyrics.0.get(next_idx)
    {
        let prev_end = active
            .and_then(|i| m.lyrics.0.get(i))
            .map(|l| l.end.max(l.start + 2_500_000_000))
            .unwrap_or(0);
        let gap_ns = next_line.start - prev_end;
        if gap_ns > 5_000_000_000 && at_ns > prev_end && at_ns < next_line.start {
            let frac = ((at_ns - prev_end) as f32 / gap_ns as f32).clamp(0.0, 1.0);
            let dot_y = center_y - step * 0.65;
            for d in 0..3 {
                let lit = ((frac * 3.0 - d as f32).clamp(0.0, 1.0)) * 0.72 + 0.22;
                c.pane(rect(lx + d as f32 * 18.0, dot_y, 9.0, 9.0), 4.5, WHITE, lit);
            }
        }
    }

    let end_idx = (row_start + shown).min(m.lyrics.0.len());
    for i in row_start..end_idx {
        let line = m.lyrics.0[i].clone();
        if line.text.is_empty() {
            continue;
        }
        let row_focus = m.row_focus.get(i).copied().unwrap_or(m.focus);
        let delta = i as f32 - row_focus;
        let y = center_y + step * delta;
        let edge_fade = (((y - 90.0).min(h - 24.0 - y)) / (h * 0.22)).clamp(0.0, 1.0);
        if edge_fade <= 0.01 {
            continue;
        }

        let current = Some(i) == active;
        let hot = m.hover == Some(Action::Lyric(i));
        let row_r = rect(lx - 14.0, y - step * 0.48, width + 24.0, step * 0.96);
        m.hits.push(row_r, Action::Lyric(i));

        let mut font = (30.0 * scale * m.settings.lyric_scale.clamp(0.8, 1.3)).min(42.0);
        let mut run = c.layout_weight(&line.text, font, 800, 65536.0)?;
        let avail_w = width * 0.94;
        if run.width > avail_w {
            font = (font * avail_w / run.width).max(16.0);
            run = c.layout_weight(&line.text, font, 800, 65536.0)?;
        }

        let show_tr = m.settings.lyric_trans && !line.translation.is_empty();
        let show_rom = m.settings.lyric_roman && !line.roman.is_empty();
        let sub_lines = show_tr as u32 + show_rom as u32;
        let ty = y - sub_lines as f32 * 10.0;

        if hot {
            c.pane(row_r, CORNER_MD, WHITE, 0.08 * edge_fade);
        }

        // Apple Music left-anchored focus scaling (1.06x on active line)
        let focus_scale: f32 = if current && m.motion_enabled() {
            1.06
        } else {
            1.0
        };
        if (focus_scale - 1.0).abs() > 0.001 {
            c.push_scale(lx, ty, focus_scale, focus_scale);
        }

        let dist = active
            .map(|a| (i as f32 - a as f32).abs())
            .unwrap_or(delta.abs());
        let base_alpha = if hot {
            0.78
        } else if m.lyrics.plain() {
            0.75
        } else if current {
            0.38
        } else {
            0.30 * (1.0 - 0.50 * ((dist - 1.0) / 4.0).clamp(0.0, 1.0))
        };

        let blur_px = if !current && !hot && do_blur && dist >= 0.9 {
            (0.95 * dist * 2.0 * m.settings.lyric_blur_level).min(5.2)
        } else {
            0.0
        };

        if blur_px > 0.35 {
            c.draw_blurred_text(&run, lx, ty, WHITE, base_alpha * edge_fade, blur_px)?;
        } else {
            c.text(&run, lx, ty, base_alpha * edge_fade);
        }

        if current {
            let filled = highlight_width(&run, &line, at_ns);
            // Soft active karaoke glow matching Cloudy's NpLight
            if m.settings.lyric_glow && m.settings.motion == MotionLevel::Full && filled > 4.0 {
                c.radial_glow(
                    lx + (filled - 12.0).max(0.0),
                    ty,
                    58.0,
                    26.0,
                    WHITE,
                    0.18 * edge_fade,
                )?;
            }
            c.clip(rect(
                lx - 4.0,
                ty - run.height * 0.62,
                filled + 5.0,
                run.height * 1.24,
            ));
            c.text(&run, lx, ty, 0.99 * edge_fade);
            c.pop();
        }

        let mut sy = ty + font * 0.96;
        if show_tr {
            let tr_t = c.layout_weight(&line.translation, 16.0 * scale, 600, 65536.0)?;
            let tr_alpha = if current { 0.78 } else { 0.34 } * edge_fade;
            if blur_px > 0.5 {
                c.draw_blurred_text(&tr_t, lx, sy, WHITE, tr_alpha, blur_px * 0.75)?;
            } else {
                c.text(&tr_t, lx, sy, tr_alpha);
            }
            sy += 21.0 * scale;
        }
        if show_rom {
            let rom_t = c.layout_weight(&line.roman, 14.5 * scale, 500, 65536.0)?;
            let rom_alpha = if current { 0.68 } else { 0.28 } * edge_fade;
            if blur_px > 0.5 {
                c.draw_blurred_text(&rom_t, lx, sy, WHITE, rom_alpha, blur_px * 0.75)?;
            } else {
                c.text(&rom_t, lx, sy, rom_alpha);
            }
        }

        if (focus_scale - 1.0).abs() > 0.001 {
            c.pop_transform();
        }
    }
    Ok(())
}

/// 律动 (Flow) stage: full-window centered large karaoke typography.
fn draw_flow_stage(c: &mut Canvas, m: &mut Model, w: f32, h: f32) -> Result<()> {
    let center_y = h * 0.45;
    if m.lyrics.0.is_empty() {
        let t = c.layout_weight("纯音乐，请欣赏", 28.0, 700, 400.0)?;
        c.text(&t, (w - t.width) * 0.5, center_y, 0.5);
    } else {
        let active = m.active_lyric().unwrap_or(0);
        let at_ns = m.ns();
        for offset in -1i32..=1 {
            let idx = active as i32 + offset;
            if idx < 0 || idx as usize >= m.lyrics.0.len() {
                continue;
            }
            let line = m.lyrics.0[idx as usize].clone();
            let is_cur = offset == 0;
            let size = if is_cur { 44.0 } else { 24.0 };
            let mut run = c.layout_weight(&line.text, size, 800, 65536.0)?;
            if run.width > w - 120.0 {
                let s = (size * (w - 120.0) / run.width).max(18.0);
                run = c.layout_weight(&line.text, s, 800, 65536.0)?;
            }
            let x = (w - run.width) * 0.5;
            let y = center_y + offset as f32 * 96.0;
            if is_cur {
                c.text(&run, x, y, 0.32);
                let filled = highlight_width(&run, &line, at_ns);
                c.clip(rect(
                    x - 4.0,
                    y - run.height * 0.65,
                    filled + 5.0,
                    run.height * 1.3,
                ));
                c.text(&run, x, y, 0.98);
                c.pop();
                if m.settings.lyric_trans && !line.translation.is_empty() {
                    let tr = c.layout_weight(&line.translation, 19.0, 600, 65536.0)?;
                    c.text(&tr, (w - tr.width) * 0.5, y + 42.0, 0.76);
                }
            } else {
                c.draw_blurred_text(&run, x, y, WHITE, 0.24, 2.2)?;
            }
        }
    }

    // Minimal foot controls in Flow mode
    let bar_w = (w * 0.46).clamp(320.0, 560.0);
    let bx = (w - bar_w) * 0.5;
    let by = h - 72.0;
    let pos = m.time();
    let dur = m.duration().unwrap_or_default();
    let prog = if dur.is_zero() {
        0.0
    } else {
        pos.as_secs_f32() / dur.as_secs_f32()
    };
    m.hits.push(
        rect(bx, by - 10.0, bar_w, 20.0),
        Action::Slider(SliderKind::Progress),
    );
    draw_progress_bar(
        c,
        bx,
        by,
        bar_w,
        prog,
        is_active(m, Action::Slider(SliderKind::Progress)),
        WHITE,
        0.92,
        0.22,
    );
    let title = m
        .current_track()
        .map(|t| format!("{}  —  {}", t.title, t.artist))
        .unwrap_or_default();
    let tt = c.layout_weight(&title, 13.0, 600, 500.0)?;
    c.text(&tt, (w - tt.width) * 0.5, by + 24.0, 0.72);
    Ok(())
}

/// 分析 (Analysis) tab: real-time 48-band stereo FFT spectrum + loudness & peak meters.
fn draw_analysis_pane(c: &mut Canvas, m: &mut Model, w: f32, h: f32) -> Result<()> {
    let pad = 48.0;
    let card_r = rect(pad, 78.0, w - pad * 2.0, h - 130.0);
    c.pane(card_r, 20.0, 0x0f1014, 0.52);
    c.pane_outline(card_r, 20.0, Color::rgba(WHITE, 0.10), 1.0);

    let snap = &m.analysis;
    let title = m
        .current_track()
        .map(|t| {
            format!(
                "{}  ·  {} Hz  ·  {}",
                t.title,
                snap.sample_rate,
                if m.quality_badge.is_empty() {
                    "PCM"
                } else {
                    &m.quality_badge
                }
            )
        })
        .unwrap_or_else(|| "实时音频分析".into());
    c.label_color(
        &title,
        pad + 26.0,
        112.0,
        17.0,
        700,
        Color::rgba(WHITE, 0.94),
    )?;

    // Metrics strip (Left RMS, Right RMS, Peak, Bass)
    let metrics = [
        ("左声道响度", format!("{:.1} dBFS", snap.rms_db_left)),
        ("右声道响度", format!("{:.1} dBFS", snap.rms_db_right)),
        ("瞬时峰值", format!("{:.2}", snap.peak)),
        ("低频能量", format!("{:.0}%", snap.bass_energy * 100.0)),
    ];
    let mw = (card_r.right - card_r.left - 52.0 - 36.0) / 4.0;
    for (i, (name, val)) in metrics.into_iter().enumerate() {
        let mr = rect(pad + 26.0 + i as f32 * (mw + 12.0), 140.0, mw, 64.0);
        c.pane(mr, CORNER_MD, WHITE, 0.07);
        c.label_color(
            name,
            mr.left + 14.0,
            mr.top + 20.0,
            12.0,
            500,
            Color::rgba(WHITE, 0.58),
        )?;
        c.label_color(
            &val,
            mr.left + 14.0,
            mr.top + 44.0,
            18.0,
            700,
            Color::rgba(WHITE, 0.95),
        )?;
    }

    // 48-band stereo FFT spectrum chart
    let spec_top = 228.0;
    let spec_h = (card_r.bottom - spec_top - 42.0).max(120.0);
    let spec_w = card_r.right - card_r.left - 52.0;
    let spec_x = pad + 26.0;
    c.pane(
        rect(spec_x, spec_top, spec_w, spec_h),
        CORNER_MD,
        0x000000,
        0.28,
    );

    let bands = snap.left.len();
    let gap = 4.0;
    let bw = ((spec_w - 24.0 - gap * (bands as f32 - 1.0)) / bands as f32).max(2.0);
    let mid_y = spec_top + spec_h * 0.5;
    c.stroke(
        (spec_x + 10.0, mid_y),
        (spec_x + spec_w - 10.0, mid_y),
        1.0,
        0.14,
    );

    let accent = m.cover_palette.accent;
    for i in 0..bands {
        let bx = spec_x + 12.0 + i as f32 * (bw + gap);
        let lh = (snap.left[i] * (spec_h * 0.44)).max(2.0);
        let rh = (snap.right[i] * (spec_h * 0.44)).max(2.0);
        c.pane(rect(bx, mid_y - lh, bw, lh), bw * 0.45, WHITE, 0.86);
        c.pane(rect(bx, mid_y + 1.0, bw, rh), bw * 0.45, accent, 0.78);
    }

    for (i, freq) in ["32 Hz", "125 Hz", "500 Hz", "2 kHz", "8 kHz", "16 kHz"]
        .into_iter()
        .enumerate()
    {
        let fx = spec_x + 12.0 + (spec_w - 64.0) * (i as f32 / 5.0);
        c.label_color(
            freq,
            fx,
            spec_top + spec_h + 18.0,
            11.0,
            500,
            Color::rgba(WHITE, 0.52),
        )?;
    }
    Ok(())
}

/// 队列 tab inside Now Playing.
fn draw_np_queue(c: &mut Canvas, m: &mut Model, w: f32, h: f32) -> Result<()> {
    let q_w = (w * 0.62).clamp(420.0, 740.0);
    let x = (w - q_w) * 0.5;
    let header_y = 84.0;
    c.label_color(
        &format!("播放队列（{} 首）", m.queue_tracks.len()),
        x,
        header_y + 16.0,
        20.0,
        700,
        Color::rgba(WHITE, 0.95),
    )?;
    let clear_r = rect(x + q_w - 84.0, header_y, 84.0, 32.0);
    m.hits.push(clear_r, Action::ClearQueue);
    c.pane(
        clear_r,
        16.0,
        WHITE,
        if is_active(m, Action::ClearQueue) {
            0.18
        } else {
            0.10
        },
    );
    let ct = c.layout_weight("清空队列", 12.5, 600, 100.0)?;
    c.text(
        &ct,
        clear_r.left + (84.0 - ct.width) * 0.5,
        clear_r.top + 16.0,
        0.88,
    );

    let list_top = header_y + 48.0;
    let list_h = (h - list_top - 24.0).max(100.0);
    c.clip(rect(x, list_top, q_w, list_h));
    let row_h = 54.0;
    for (i, tr) in m.queue_tracks.clone().iter().enumerate() {
        let ry = list_top + i as f32 * row_h - m.scroll_y;
        if ry + row_h < list_top || ry > list_top + list_h {
            continue;
        }
        let rr = rect(x, ry, q_w, row_h - 4.0);
        let action = Action::PlayQueueIndex(i);
        m.hits.push(rr, action);
        let playing = i == m.queue_index;
        if playing {
            c.pane(rr, CORNER_MD, WHITE, 0.16);
        } else if is_active(m, action) {
            c.pane(rr, CORNER_MD, WHITE, 0.08);
        }
        let num = if playing {
            "▶".to_owned()
        } else {
            format!("{}", i + 1)
        };
        c.label_color(
            &num,
            rr.left + 16.0,
            ry + 25.0,
            13.0,
            600,
            Color::rgba(WHITE, if playing { 0.98 } else { 0.45 }),
        )?;
        c.label_color(
            &tr.title,
            rr.left + 48.0,
            ry + 18.0,
            14.0,
            600,
            Color::rgba(WHITE, 0.95),
        )?;
        c.label_color(
            &tr.artist,
            rr.left + 48.0,
            ry + 36.0,
            12.0,
            400,
            Color::rgba(WHITE, 0.56),
        )?;

        let rem_r = rect(rr.right - 36.0, ry + 11.0, 28.0, 28.0);
        m.hits.push(rem_r, Action::RemoveQueueIndex(i));
        if is_active(m, Action::RemoveQueueIndex(i)) {
            c.pane(rem_r, CORNER_SM, WHITE, 0.16);
        }
        c.label_color(
            "×",
            rem_r.left + 9.0,
            rem_r.top + 14.0,
            15.0,
            600,
            Color::rgba(WHITE, 0.65),
        )?;
    }
    c.pop();
    Ok(())
}
