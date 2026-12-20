//! Extended Cloudy-RS pages and Mini Player mode:
//! Mini Player (`360x112`), Discovery Calendar Deck, Artist Detail, Personal FM,
//! Cloud Drive, Podcasts & Episode Detail, and Persistent Download Manager.
use crate::{
    art::{SIDE, THUMB_SIDE},
    canvas::{Canvas, rect},
    model::{Action, Modal, Model, Page, SliderKind},
    theme::{CORNER_LG, CORNER_MD, CORNER_SM, Color, DANGER, Palette, WHITE},
    view::{
        PAGE_PAD, draw_online_track_rows, draw_pill_button, draw_progress_bar, draw_song_row,
        format_clock, format_ms, is_active,
    },
    view_nowplaying::draw_transport_icon,
};
use cloudy_playback::Result;
use cloudy_storage::{download::DownloadStatus, format_bytes};
use std::path::Path;

/// Shortens a filesystem path to its last two components (`.../parent/name`) per `AGENTS.md`.
pub fn short_path(p: &Path) -> String {
    let comps: Vec<String> = p
        .components()
        .map(|c| c.as_os_str().to_string_lossy().into_owned())
        .filter(|s| !s.is_empty() && s != "\\" && s != "/")
        .collect();
    if comps.len() <= 2 {
        p.to_string_lossy().into_owned()
    } else {
        format!("…/{}/{}", comps[comps.len() - 2], comps[comps.len() - 1])
    }
}

/// Compact always-on-top Mini Player (`360x112`) preserving cover, title/artist,
/// transport, seek bar, like, and restore-window controls.
pub fn draw_mini_player(c: &mut Canvas, m: &mut Model, pal: Palette) -> Result<()> {
    let w = c.width;
    let h = c.height;
    c.clear(pal.bar_bg);
    c.pane_outline(
        rect(0.5, 0.5, w - 1.0, h - 1.0),
        CORNER_MD,
        pal.hairline,
        1.0,
    );

    let cov_side = (h - 24.0).clamp(56.0, 88.0);
    let cov_r = rect(12.0, (h - cov_side) * 0.5, cov_side, cov_side);
    m.hits.push(cov_r, Action::ToggleMiniMode);
    c.pane_color(cov_r, CORNER_SM, pal.surface);
    if !c.artwork_cached(cov_r, CORNER_SM, m.cover_key, SIDE, &m.cover_pixels)? {
        let note = c.layout_weight("♪", cov_side * 0.36, 400, 48.0)?;
        c.text_colored(
            &note,
            cov_r.left + (cov_side - note.width) * 0.5,
            cov_r.top + cov_side * 0.5,
            pal.faint.rgb,
            pal.faint.alpha,
        );
    }

    let ix = cov_r.right + 12.0;
    let right_pad = 12.0;

    // Top-right mini controls: Restore & Like
    let exp_r = rect(w - right_pad - 26.0, 10.0, 26.0, 24.0);
    m.hits.push(exp_r, Action::ToggleMiniMode);
    if is_active(m, Action::ToggleMiniMode) {
        c.pane_color(exp_r, CORNER_SM, pal.hover);
    }
    let et = c.layout_weight("↗", 13.0, 600, 26.0)?;
    c.text_colored(
        &et,
        exp_r.left + (26.0 - et.width) * 0.5,
        exp_r.top + 12.0,
        pal.text.rgb,
        0.85,
    );

    let like_r = rect(exp_r.left - 30.0, 10.0, 26.0, 24.0);
    m.hits.push(like_r, Action::ToggleLikeCurrent);
    if is_active(m, Action::ToggleLikeCurrent) {
        c.pane_color(like_r, CORNER_SM, pal.hover);
    }
    let liked = m.is_current_liked();
    let ht = c.layout_weight(if liked { "♥" } else { "♡" }, 13.5, 600, 26.0)?;
    c.text_colored(
        &ht,
        like_r.left + (26.0 - ht.width) * 0.5,
        like_r.top + 12.0,
        if liked { pal.accent.rgb } else { pal.muted.rgb },
        0.95,
    );

    // Title & artist clipped safely left of top-right buttons
    let text_w = (like_r.left - ix - 8.0).max(60.0);
    let (title, artist) = m
        .current_track()
        .map(|t| {
            (
                if t.title.is_empty() {
                    "未播放"
                } else {
                    t.title.as_str()
                },
                if t.artist.is_empty() {
                    "Cloudy-RS"
                } else {
                    t.artist.as_str()
                },
            )
        })
        .unwrap_or(("Cloudy-RS", "迷你模式"));

    c.clip(rect(ix, 8.0, text_w, 38.0));
    c.label_color(title, ix, 19.0, 13.5, 700, pal.text)?;
    c.label_color(artist, ix, 36.0, 11.5, 400, pal.muted)?;
    c.pop();

    // Transport buttons + elapsed time
    let ctrl_y = h - 41.0;
    let cx = ix + (w - right_pad - ix) * 0.36;
    for (action, dx) in [
        (Action::Previous, -38.0),
        (Action::Play, 0.0),
        (Action::Next, 38.0),
    ] {
        let bx = cx + dx;
        let br = rect(bx - 15.0, ctrl_y - 15.0, 30.0, 30.0);
        m.hits.push(br, action);
        if action == Action::Play {
            c.pane_color(br, 15.0, pal.accent);
            draw_transport_icon(c, m, action, bx, ctrl_y, 0.60, WHITE)?;
        } else {
            if is_active(m, action) {
                c.pane_color(br, 15.0, pal.hover);
            }
            draw_transport_icon(c, m, action, bx, ctrl_y, 0.64, pal.text.rgb)?;
        }
    }

    let pos = m.time();
    let dur = m.duration().unwrap_or_default();
    let time_str = format!("{} / {}", format_clock(pos), format_clock(dur));
    let tt = c.layout_weight(&time_str, 10.5, 500, 110.0)?;
    c.text_colored(
        &tt,
        w - right_pad - tt.width,
        ctrl_y,
        pal.muted.rgb,
        pal.muted.alpha,
    );

    // Seek bar
    let sy = h - 14.0;
    let sw = (w - right_pad - ix).max(60.0);
    let prog = if dur.is_zero() {
        0.0
    } else {
        pos.as_secs_f32() / dur.as_secs_f32()
    };
    m.hits.push(
        rect(ix, sy - 9.0, sw, 18.0),
        Action::Slider(SliderKind::Progress),
    );
    draw_progress_bar(
        c,
        ix,
        sy,
        sw,
        prog,
        is_active(m, Action::Slider(SliderKind::Progress)),
        pal.accent.rgb,
        0.95,
        0.16,
    );
    Ok(())
}

/// Interactive 4-card Discovery Calendar Deck matching Cloudy's discovery hero strip.
pub fn draw_discovery_deck(
    c: &mut Canvas,
    m: &mut Model,
    pal: Palette,
    x: f32,
    y: f32,
    w: f32,
) -> Result<f32> {
    let deck_h = 168.0;
    let tab_w = 132.0;
    let gap = 12.0;
    let hero_w = (w - tab_w - gap).max(260.0);
    let hero_r = rect(x, y, hero_w, deck_h);

    let cards: [(&str, &str, &str, u32, Action); 4] = [
        (
            "每日推荐",
            "根据你的听歌口味每日 06:00 更新",
            "▶  播放每日推荐",
            pal.accent.rgb,
            Action::PlayAllDaily,
        ),
        (
            "私人 FM",
            "随时开启懂你的无尽心动电台",
            "▶  开启私人 FM",
            0x22a699,
            Action::Nav(Page::PersonalFm),
        ),
        (
            "播客电台",
            "有声书、科技人文与精选声音节目",
            "浏览精选播客",
            0xd97706,
            Action::Nav(Page::Podcast),
        ),
        (
            "云盘与本地",
            "网易云盘收藏与本地无损音乐库",
            "打开音乐云盘",
            0x5b6af0,
            Action::Nav(Page::Cloud),
        ),
    ];

    let idx = m.deck_index.min(3);
    let (title, sub, cta, tint, cta_action) = cards[idx];

    // Hero atmospheric card (soft radial glows kept inside rounded corner radius)
    c.pane_color(hero_r, CORNER_LG, pal.card);
    c.radial_glow(
        hero_r.left + hero_w * 0.70,
        hero_r.top + deck_h * 0.42,
        hero_w * 0.30,
        deck_h * 0.50,
        tint,
        if pal.dark { 0.32 } else { 0.16 },
    )?;
    c.radial_glow(
        hero_r.left + hero_w * 0.32,
        hero_r.top + deck_h * 0.62,
        hero_w * 0.28,
        deck_h * 0.44,
        pal.accent.rgb,
        if pal.dark { 0.16 } else { 0.08 },
    )?;
    c.pane_outline(hero_r, CORNER_LG, pal.hairline, 1.0);

    // Subtle index pill top-left
    let badge_s = match idx {
        0 => {
            if !m.daily_songs.is_empty() {
                format!("今日 {} 首", m.daily_songs.len())
            } else {
                "DAILY MIX".into()
            }
        }
        1 => "PERSONAL FM".into(),
        2 => "PODCAST".into(),
        _ => format!("本地 {} 首", m.local_lib.tracks.len()),
    };
    let bt = c.layout_weight(&badge_s, 11.0, 600, 140.0)?;
    let badge_r = rect(x + 22.0, y + 18.0, bt.width + 16.0, 22.0);
    c.pane(badge_r, 11.0, tint, 0.20);
    c.text_colored(&bt, badge_r.left + 8.0, badge_r.top + 11.0, tint, 0.96);

    c.label_color(title, x + 22.0, y + 66.0, 24.0, 800, pal.text)?;
    c.clip(rect(x + 22.0, y + 84.0, hero_w - 44.0, 24.0));
    c.label_color(sub, x + 22.0, y + 96.0, 13.0, 400, pal.muted)?;
    c.pop();

    let mut bx = x + 22.0;
    bx += draw_pill_button(c, m, pal, bx, y + 118.0, cta, cta_action, true)? + 10.0;
    if idx == 0 {
        let _ = draw_pill_button(
            c,
            m,
            pal,
            bx,
            y + 118.0,
            "查看歌单",
            Action::Nav(Page::Daily),
            false,
        )?;
    } else if idx == 3 {
        let _ = draw_pill_button(
            c,
            m,
            pal,
            bx,
            y + 118.0,
            "本地音乐",
            Action::Nav(Page::Local),
            false,
        )?;
    }

    // Right stacked bookmark tabs
    let tx = hero_r.right + gap;
    let tab_h = 37.5;
    let tab_gap = 6.0;
    for (i, (lbl, _, _, c_tint, _)) in cards.iter().enumerate() {
        let ty = y + i as f32 * (tab_h + tab_gap);
        let tr = rect(tx, ty, tab_w, tab_h);
        let action = Action::SetDeck(i);
        m.hits.push(tr, action);
        let active = i == idx;
        c.pane_color(
            tr,
            CORNER_SM,
            if active {
                Color::rgba(*c_tint, if pal.dark { 0.22 } else { 0.14 })
            } else if is_active(m, action) {
                pal.hover
            } else {
                pal.card
            },
        );
        c.pane_outline(
            tr,
            CORNER_SM,
            if active {
                Color::rgba(*c_tint, 0.55)
            } else {
                pal.hairline
            },
            1.0,
        );
        if active {
            c.pane(
                rect(tr.left + 4.0, tr.top + 8.0, 3.0, tab_h - 16.0),
                1.5,
                *c_tint,
                1.0,
            );
        }
        c.label_color(
            lbl,
            tr.left + 16.0,
            tr.top + tab_h * 0.5,
            13.0,
            if active { 700 } else { 500 },
            if active { pal.text } else { pal.muted },
        )?;
    }

    Ok(deck_h)
}

pub fn draw_artist_detail(
    c: &mut Canvas,
    m: &mut Model,
    pal: Palette,
    x: f32,
    w: f32,
    _h: f32,
) -> Result<()> {
    let mut y = 26.0 - m.scroll_y;
    let _ = draw_pill_button(c, m, pal, x + PAGE_PAD, y, "← 返回", Action::Back, false)?;
    y += 48.0;

    if m.detail_loading {
        c.label_color(
            "正在加载歌手资料…",
            x + PAGE_PAD,
            y + 20.0,
            14.0,
            400,
            pal.muted,
        )?;
        return Ok(());
    }
    let Some(ar) = m.active_artist.clone() else {
        c.label_color(
            "未找到歌手信息",
            x + PAGE_PAD,
            y + 20.0,
            14.0,
            400,
            pal.muted,
        )?;
        return Ok(());
    };

    let inner_w = (w - PAGE_PAD * 2.0).max(200.0);
    let cover_r = rect(x + PAGE_PAD, y, 136.0, 136.0);
    c.pane_color(cover_r, 68.0, pal.card);
    let mut drew_artist_art = false;
    if let Some((key, pixels)) = m.request_thumb(ar.cover()) {
        let pixels = pixels.to_vec();
        drew_artist_art = c
            .artwork_cached(cover_r, 68.0, key, THUMB_SIDE, &pixels)
            .unwrap_or(false);
    }
    if !drew_artist_art {
        draw_cover_placeholder(c, cover_r, pal);
    }
    let tx = cover_r.right + 24.0;
    let bio_w = (x + PAGE_PAD + inner_w - tx).max(160.0);
    c.label_color(&ar.name, tx, y + 22.0, 26.0, 800, pal.text)?;
    c.label_color(
        &format!(
            "{} 首单曲  ·  {} 张专辑",
            ar.music_size.max(ar.songs.len() as i32),
            ar.album_size.max(ar.albums.len() as i32)
        ),
        tx,
        y + 52.0,
        13.0,
        500,
        pal.muted,
    )?;
    if !ar.brief_desc.is_empty() {
        c.clip(rect(tx, y + 64.0, bio_w, 34.0));
        let bt = c.layout_weight(&ar.brief_desc, 12.0, 400, bio_w)?;
        c.text_colored(
            &bt,
            tx,
            y + 64.0 + bt.height * 0.5,
            pal.faint.rgb,
            pal.faint.alpha,
        );
        c.pop();
    }
    let _ = draw_pill_button(
        c,
        m,
        pal,
        tx,
        y + 102.0,
        "▶  播放热门歌曲",
        Action::PlayAllDetail,
        true,
    )?;
    y += 162.0;

    if !ar.songs.is_empty() {
        c.label_color("热门单曲", x + PAGE_PAD, y, 18.0, 700, pal.text)?;
        y += 26.0;
        let show_n = ar.songs.len().min(20);
        draw_online_track_rows(
            c,
            m,
            pal,
            x + PAGE_PAD,
            y,
            inner_w,
            &ar.songs[..show_n],
            Action::PlayDetailIndex,
        )?;
        y += show_n as f32 * 54.0 + 24.0;
    }

    if !ar.albums.is_empty() {
        c.label_color("专辑", x + PAGE_PAD, y, 18.0, 700, pal.text)?;
        y += 26.0;
        let cols = ((inner_w / 160.0).floor() as usize).clamp(3, 6);
        let gap = 16.0;
        let cw = (inner_w - gap * (cols as f32 - 1.0)) / cols as f32;
        for (i, al) in ar.albums.iter().enumerate() {
            let cx = x + PAGE_PAD + (i % cols) as f32 * (cw + gap);
            let cy = y + (i / cols) as f32 * (cw + 54.0);
            let cr = rect(cx, cy, cw, cw);
            let action = Action::OpenAlbum(al.id);
            m.hits.push(rect(cx, cy, cw, cw + 42.0), action);
            c.pane_color(cr, CORNER_MD, pal.card);
            let mut drew_al = false;
            if let Some((key, pixels)) = m.request_thumb(&al.pic_url) {
                let pixels = pixels.to_vec();
                drew_al = c
                    .artwork_cached(cr, CORNER_MD, key, THUMB_SIDE, &pixels)
                    .unwrap_or(false);
            }
            if !drew_al {
                draw_cover_placeholder(c, cr, pal);
            }
            if is_active(m, action) {
                c.pane_outline(cr, CORNER_MD, pal.accent, 2.0);
            }
            c.clip(rect(cx, cy + cw + 6.0, cw, 36.0));
            c.label_color(&al.name, cx, cy + cw + 16.0, 12.5, 600, pal.text)?;
            c.label_color(
                &format!("{} 首", al.size),
                cx,
                cy + cw + 33.0,
                11.0,
                400,
                pal.muted,
            )?;
            c.pop();
        }
    }
    Ok(())
}

pub fn draw_fm_page(
    c: &mut Canvas,
    m: &mut Model,
    pal: Palette,
    x: f32,
    w: f32,
    _h: f32,
) -> Result<()> {
    let mut y = 34.0 - m.scroll_y;
    let inner_w = (w - PAGE_PAD * 2.0).max(200.0);
    c.label_color("私人 FM", x + PAGE_PAD, y, 28.0, 800, pal.text)?;

    // Mode segmented pill aligned right of title
    let modes = [
        (0u8, "默认", "DEFAULT"),
        (1u8, "熟悉", "FAMILIAR"),
        (2u8, "探索", "EXPLORE"),
    ];
    let seg_w = 186.0;
    let sx = x + PAGE_PAD + inner_w - seg_w;
    c.pane_color(rect(sx, y - 15.0, seg_w, 30.0), 15.0, pal.surface);
    for (i, (id, lbl, key)) in modes.into_iter().enumerate() {
        let ir = rect(sx + 3.0 + i as f32 * 60.0, y - 12.0, 60.0, 24.0);
        let action = Action::SetFmMode(id);
        m.hits.push(ir, action);
        let chosen = m.fm_mode == key;
        if chosen {
            c.pane_color(ir, 12.0, pal.accent);
        } else if is_active(m, action) {
            c.pane_color(ir, 12.0, pal.hover);
        }
        let t = c.layout_weight(lbl, 12.0, 600, 60.0)?;
        c.text_colored(
            &t,
            ir.left + (60.0 - t.width) * 0.5,
            ir.top + 12.0,
            if chosen { WHITE } else { pal.text.rgb },
            0.94,
        );
    }
    y += 44.0;

    if m.fm_loading && m.fm_tracks.is_empty() {
        c.label_color(
            "正在调谐你的私人 FM 频道…",
            x + PAGE_PAD,
            y + 20.0,
            14.0,
            400,
            pal.muted,
        )?;
        return Ok(());
    }
    if m.fm_tracks.is_empty() {
        c.label_color(
            "登录后即可收听私人 FM，或点击刷新重新获取推荐曲目。",
            x + PAGE_PAD,
            y + 18.0,
            14.0,
            400,
            pal.muted,
        )?;
        let _ = draw_pill_button(
            c,
            m,
            pal,
            x + PAGE_PAD,
            y + 44.0,
            "刷新 FM",
            Action::FmNext,
            true,
        )?;
        return Ok(());
    }

    let head = m.fm_tracks[0].clone();
    let card_h = 248.0;
    let card_r = rect(x + PAGE_PAD, y, inner_w, card_h);
    c.pane_color(card_r, CORNER_LG, pal.card);
    c.pane_outline(card_r, CORNER_LG, pal.hairline, 1.0);

    let cov_r = rect(card_r.left + 24.0, card_r.top + 24.0, 200.0, 200.0);
    c.pane_color(cov_r, CORNER_MD, pal.surface);
    let mut drew_fm = false;
    if let Some((key, pixels)) = m.request_thumb(&head.album.pic_url) {
        let pixels = pixels.to_vec();
        drew_fm = c
            .artwork_cached(cov_r, CORNER_MD, key, THUMB_SIDE, &pixels)
            .unwrap_or(false);
    }
    if !drew_fm {
        draw_cover_placeholder(c, cov_r, pal);
    }

    let tx = cov_r.right + 28.0;
    let tw = (card_r.right - tx - 24.0).max(160.0);
    c.clip(rect(tx, card_r.top + 22.0, tw, 128.0));
    c.label_color(&head.name, tx, card_r.top + 42.0, 22.0, 800, pal.text)?;
    let artist_id = head.primary_artist_id();
    let artist_lbl = head.artist_names();
    if artist_id > 0 {
        let ar = rect(tx, card_r.top + 64.0, tw.min(260.0), 24.0);
        m.hits.push(ar, Action::OpenArtist(artist_id));
        c.label_color(
            &artist_lbl,
            tx,
            card_r.top + 76.0,
            14.0,
            600,
            if is_active(m, Action::OpenArtist(artist_id)) {
                pal.accent
            } else {
                pal.muted
            },
        )?;
    } else {
        c.label_color(&artist_lbl, tx, card_r.top + 76.0, 14.0, 500, pal.muted)?;
    }
    if !head.album.name.is_empty() {
        c.label_color(
            &format!("专辑：{}", head.album.name),
            tx,
            card_r.top + 104.0,
            12.5,
            400,
            pal.faint,
        )?;
    }
    c.pop();

    // FM Transport & Social controls
    let mut bx = tx;
    let by = card_r.bottom - 58.0;
    bx += draw_pill_button(c, m, pal, bx, by, "▶  播放", Action::FmPlay, true)? + 10.0;
    let liked = m.liked_ids.contains(&head.id);
    bx += draw_pill_button(
        c,
        m,
        pal,
        bx,
        by,
        if liked { "♥ 已喜欢" } else { "♡ 喜欢" },
        Action::ToggleLikeCurrent,
        false,
    )? + 10.0;
    bx += draw_pill_button(c, m, pal, bx, by, "下一首", Action::FmNext, false)? + 10.0;
    if bx + 92.0 < card_r.right - 16.0 {
        let _ = draw_pill_button(c, m, pal, bx, by, "✕ 不喜欢", Action::FmTrash, false)?;
    }

    y += card_h + 26.0;
    if m.fm_tracks.len() > 1 {
        c.label_color("接下来播放", x + PAGE_PAD, y, 16.0, 700, pal.text)?;
        y += 24.0;
        let rest = m.fm_tracks[1..].to_vec();
        for (i, tr) in rest.iter().enumerate() {
            let ry = y + i as f32 * 54.0;
            let rr = rect(x + PAGE_PAD, ry, inner_w, 50.0);
            draw_song_row(
                c,
                pal,
                rr,
                i + 2,
                &tr.name,
                &format!("{}  ·  {}", tr.artist_names(), tr.album.name),
                "",
                &format_ms(tr.duration_ms),
                false,
                false,
            )?;
        }
    }
    Ok(())
}

pub fn draw_cloud_page(
    c: &mut Canvas,
    m: &mut Model,
    pal: Palette,
    x: f32,
    w: f32,
    _h: f32,
) -> Result<()> {
    let mut y = 34.0 - m.scroll_y;
    let inner_w = (w - PAGE_PAD * 2.0).max(200.0);
    c.label_color("音乐云盘", x + PAGE_PAD, y, 28.0, 800, pal.text)?;

    if let Some(drive) = &m.cloud_drive {
        let used = format_bytes(drive.used_bytes.max(0) as u64);
        let max = format_bytes(drive.max_bytes.max(1) as u64);
        let ratio =
            (drive.used_bytes.max(0) as f32 / drive.max_bytes.max(1) as f32).clamp(0.0, 1.0);
        let bar_w = 180.0;
        let bx = x + PAGE_PAD + inner_w - bar_w;
        c.label_color(
            &format!("已用 {used} / {max}"),
            bx,
            y - 8.0,
            11.5,
            500,
            pal.muted,
        )?;
        draw_progress_bar(
            c,
            bx,
            y + 10.0,
            bar_w,
            ratio,
            false,
            pal.accent.rgb,
            0.9,
            0.16,
        );
    }
    y += 42.0;

    let mut bx = x + PAGE_PAD;
    bx += draw_pill_button(c, m, pal, bx, y, "▶  播放全部", Action::PlayAllCloud, true)? + 10.0;
    bx += draw_pill_button(
        c,
        m,
        pal,
        bx,
        y,
        "+ 上传到云盘…",
        Action::UploadCloudFiles,
        false,
    )? + 10.0;
    let _ = draw_pill_button(c, m, pal, bx, y, "刷新", Action::RefreshCloud, false)?;
    y += 50.0;

    if let Some(status) = &m.cloud_upload_status {
        let sr = rect(x + PAGE_PAD, y - 6.0, inner_w, 34.0);
        c.pane_color(sr, CORNER_SM, pal.accent.with_alpha(0.14));
        c.label_color(status, sr.left + 14.0, sr.top + 17.0, 12.5, 600, pal.accent)?;
        y += 42.0;
    }

    if m.cloud_loading {
        c.label_color(
            "正在加载音乐云盘…",
            x + PAGE_PAD,
            y + 20.0,
            14.0,
            400,
            pal.muted,
        )?;
        return Ok(());
    }
    let Some(drive) = m.cloud_drive.clone() else {
        c.label_color(
            "登录后即可查看和播放你上传到网易云音乐云盘的私人曲库。",
            x + PAGE_PAD,
            y + 18.0,
            14.0,
            400,
            pal.muted,
        )?;
        let _ = draw_pill_button(
            c,
            m,
            pal,
            x + PAGE_PAD,
            y + 48.0,
            "扫码登录",
            Action::OpenModal(Modal::Login),
            true,
        )?;
        return Ok(());
    };
    if drive.songs.is_empty() {
        c.label_color(
            "云盘中暂无歌曲",
            x + PAGE_PAD,
            y + 20.0,
            14.0,
            400,
            pal.muted,
        )?;
        return Ok(());
    }

    for (i, tr) in drive.songs.iter().enumerate() {
        let ry = y + i as f32 * 54.0;
        if ry > c.height + 60.0 || ry + 54.0 < -20.0 {
            continue;
        }
        let rr = rect(x + PAGE_PAD, ry, inner_w - 58.0, 50.0);
        let play_action = Action::PlayCloudIndex(i);
        m.hits.push(rr, play_action);
        let playing = m
            .current_track()
            .is_some_and(|cur| cur.id > 0 && cur.id == tr.id);
        draw_song_row(
            c,
            pal,
            rr,
            i + 1,
            &tr.name,
            &format!("{}  ·  {}", tr.artist_names(), tr.album.name),
            "云盘",
            &format_ms(tr.duration_ms),
            playing,
            is_active(m, play_action),
        )?;

        let del_r = rect(rr.right + 8.0, ry + 11.0, 48.0, 28.0);
        let del_action = Action::DeleteCloudTrack(tr.id);
        m.hits.push(del_r, del_action);
        let del_hot = is_active(m, del_action);
        if del_hot {
            c.pane_color(del_r, CORNER_SM, pal.hover);
        }
        let dt = c.layout_weight("删除", 12.0, 600, 48.0)?;
        c.text_colored(
            &dt,
            del_r.left + (48.0 - dt.width) * 0.5,
            del_r.top + 14.0,
            if del_hot { DANGER } else { pal.muted.rgb },
            0.9,
        );
    }
    Ok(())
}

pub fn draw_podcast_page(
    c: &mut Canvas,
    m: &mut Model,
    pal: Palette,
    x: f32,
    w: f32,
    _h: f32,
) -> Result<()> {
    let mut y = 34.0 - m.scroll_y;
    let inner_w = (w - PAGE_PAD * 2.0).max(200.0);
    c.label_color("播客电台", x + PAGE_PAD, y, 28.0, 800, pal.text)?;
    y += 44.0;

    if m.podcasts_loading && m.podcasts_rec.is_empty() && m.podcasts_hot.is_empty() {
        c.label_color(
            "正在加载精选播客…",
            x + PAGE_PAD,
            y + 20.0,
            14.0,
            400,
            pal.muted,
        )?;
        return Ok(());
    }
    if m.podcasts_rec.is_empty() && m.podcasts_hot.is_empty() {
        c.label_color(
            "暂无播客数据，请检查网络连接。",
            x + PAGE_PAD,
            y + 20.0,
            14.0,
            400,
            pal.muted,
        )?;
        return Ok(());
    }

    let sections = [
        ("精选推荐", m.podcasts_rec.clone()),
        ("热门电台", m.podcasts_hot.clone()),
    ];
    let cols = ((inner_w / 168.0).floor() as usize).clamp(3, 6);
    let gap = 16.0;
    let card_w = (inner_w - gap * (cols as f32 - 1.0)) / cols as f32;

    for (heading, list) in sections {
        if list.is_empty() {
            continue;
        }
        c.label_color(heading, x + PAGE_PAD, y, 18.0, 700, pal.text)?;
        y += 24.0;
        let rows = list.len().div_ceil(cols);
        for (i, pod) in list.iter().enumerate() {
            let cx = x + PAGE_PAD + (i % cols) as f32 * (card_w + gap);
            let cy = y + (i / cols) as f32 * (card_w + 56.0);
            let cr = rect(cx, cy, card_w, card_w);
            let action = Action::OpenPodcast(pod.id);
            m.hits.push(rect(cx, cy, card_w, card_w + 46.0), action);
            c.pane_color(cr, CORNER_MD, pal.card);
            let mut drew_pod = false;
            if let Some((key, pixels)) = m.request_thumb(&pod.pic_url) {
                let pixels = pixels.to_vec();
                drew_pod = c
                    .artwork_cached(cr, CORNER_MD, key, THUMB_SIDE, &pixels)
                    .unwrap_or(false);
            }
            if !drew_pod {
                draw_cover_placeholder(c, cr, pal);
            }
            if is_active(m, action) {
                c.pane_outline(cr, CORNER_MD, pal.accent, 2.0);
            }
            c.clip(rect(cx, cy + card_w + 6.0, card_w, 40.0));
            c.label_color(&pod.name, cx, cy + card_w + 16.0, 12.5, 600, pal.text)?;
            let sub = if !pod.category.is_empty() {
                format!("{}  ·  {} 期", pod.category, pod.program_count)
            } else {
                format!("{} 期节目", pod.program_count)
            };
            c.label_color(&sub, cx, cy + card_w + 34.0, 11.0, 400, pal.muted)?;
            c.pop();
        }
        y += rows as f32 * (card_w + 56.0) + 18.0;
    }
    Ok(())
}

pub fn draw_podcast_detail(
    c: &mut Canvas,
    m: &mut Model,
    pal: Palette,
    x: f32,
    w: f32,
    _h: f32,
) -> Result<()> {
    let mut y = 26.0 - m.scroll_y;
    let _ = draw_pill_button(c, m, pal, x + PAGE_PAD, y, "← 返回", Action::Back, false)?;
    y += 48.0;

    if m.detail_loading {
        c.label_color(
            "正在加载播客节目列表…",
            x + PAGE_PAD,
            y + 20.0,
            14.0,
            400,
            pal.muted,
        )?;
        return Ok(());
    }
    let Some((pod, programs)) = m.active_podcast.clone() else {
        c.label_color(
            "未找到播客信息",
            x + PAGE_PAD,
            y + 20.0,
            14.0,
            400,
            pal.muted,
        )?;
        return Ok(());
    };

    let inner_w = (w - PAGE_PAD * 2.0).max(200.0);
    let cover_r = rect(x + PAGE_PAD, y, 144.0, 144.0);
    c.pane_color(cover_r, CORNER_MD, pal.card);
    if let Some((key, pixels)) = m.request_thumb(&pod.pic_url) {
        let pixels = pixels.to_vec();
        let _ = c.artwork_cached(cover_r, CORNER_MD, key, THUMB_SIDE, &pixels);
    }
    let tx = cover_r.right + 24.0;
    c.label_color(&pod.name, tx, y + 22.0, 23.0, 800, pal.text)?;
    c.label_color(
        &format!(
            "{}  ·  {}  ·  {} 期",
            pod.dj.nickname,
            pod.category,
            programs.len()
        ),
        tx,
        y + 54.0,
        13.0,
        500,
        pal.muted,
    )?;
    if !pod.description.is_empty() {
        let dw = (x + PAGE_PAD + inner_w - tx).max(160.0);
        c.clip(rect(tx, y + 66.0, dw, 32.0));
        let dt = c.layout_weight(&pod.description, 12.0, 400, dw)?;
        c.text_colored(
            &dt,
            tx,
            y + 66.0 + dt.height * 0.5,
            pal.faint.rgb,
            pal.faint.alpha,
        );
        c.pop();
    }
    let mut pbx = tx;
    pbx += draw_pill_button(
        c,
        m,
        pal,
        pbx,
        y + 106.0,
        "▶  播放全部节目",
        Action::PlayAllPodcast,
        true,
    )? + 10.0;
    let _ = draw_pill_button(
        c,
        m,
        pal,
        pbx,
        y + 106.0,
        if m.captions_active {
            "关闭本地字幕"
        } else {
            "本地 AI 字幕"
        },
        Action::ToggleCaptions,
        false,
    )?;
    y += 172.0;

    for (i, prog) in programs.iter().enumerate() {
        let ry = y + i as f32 * 54.0;
        if ry > c.height + 60.0 || ry + 54.0 < -20.0 {
            continue;
        }
        let rr = rect(x + PAGE_PAD, ry, inner_w, 50.0);
        let action = Action::PlayPodcastEpisode(i);
        m.hits.push(rr, action);
        let playing = m
            .current_track()
            .is_some_and(|cur| cur.program_id > 0 && cur.program_id == prog.id);
        draw_song_row(
            c,
            pal,
            rr,
            i + 1,
            &prog.name,
            &pod.name,
            "播客",
            &format_ms(prog.duration),
            playing,
            is_active(m, action),
        )?;
    }
    Ok(())
}

pub fn draw_downloads_page(
    c: &mut Canvas,
    m: &mut Model,
    pal: Palette,
    x: f32,
    w: f32,
    _h: f32,
) -> Result<()> {
    let mut y = 34.0 - m.scroll_y;
    let inner_w = (w - PAGE_PAD * 2.0).max(200.0);
    c.label_color(
        &format!("下载管理（{}）", m.downloads.items.len()),
        x + PAGE_PAD,
        y,
        28.0,
        800,
        pal.text,
    )?;

    let dir_txt = format!("保存至：{}", short_path(&m.download_dir()));
    let dt = c.layout_weight(&dir_txt, 12.0, 500, 280.0)?;
    c.text_colored(
        &dt,
        x + PAGE_PAD + inner_w - dt.width,
        y,
        pal.muted.rgb,
        pal.muted.alpha,
    );
    y += 42.0;

    let mut bx = x + PAGE_PAD;
    bx += draw_pill_button(
        c,
        m,
        pal,
        bx,
        y,
        "重试失败",
        Action::RetryFailedDownloads,
        true,
    )? + 10.0;
    bx += draw_pill_button(
        c,
        m,
        pal,
        bx,
        y,
        "清除已完成",
        Action::ClearDoneDownloads,
        false,
    )? + 10.0;
    let _ = draw_pill_button(
        c,
        m,
        pal,
        bx,
        y,
        "更改目录…",
        Action::ChooseDownloadDir,
        false,
    )?;
    y += 52.0;

    if m.downloads.items.is_empty() {
        c.label_color(
            "暂无下载任务。播放任意在线歌曲后点击底栏或播放页的「↓」即可下载含封面与歌词的本地文件。",
            x + PAGE_PAD,
            y + 20.0,
            14.0,
            400,
            pal.muted,
        )?;
        return Ok(());
    }

    let items = m.downloads.items.clone();
    for (i, item) in items.iter().enumerate() {
        let ry = y + i as f32 * 68.0;
        if ry > c.height + 70.0 || ry + 68.0 < -20.0 {
            continue;
        }
        let rr = rect(x + PAGE_PAD, ry, inner_w, 60.0);
        let playable = matches!(item.status, DownloadStatus::Done { .. });
        if playable {
            m.hits.push(rr, Action::PlayDownload(i));
        }
        c.pane_color(
            rr,
            CORNER_MD,
            if playable && is_active(m, Action::PlayDownload(i)) {
                pal.hover
            } else {
                pal.card
            },
        );
        c.pane_outline(rr, CORNER_MD, pal.hairline, 1.0);

        // Title + Artist on left
        let left_w = (inner_w - 248.0).max(120.0);
        c.clip(rect(rr.left + 16.0, rr.top, left_w, 60.0));
        c.label_color(
            &item.track.title,
            rr.left + 16.0,
            rr.top + 21.0,
            14.0,
            600,
            pal.text,
        )?;
        c.label_color(
            &format!("{}  ·  {}", item.track.artist, item.track.album),
            rr.left + 16.0,
            rr.top + 41.0,
            12.0,
            400,
            pal.muted,
        )?;
        c.pop();

        // Status area right of title
        let st_right = rr.right - 46.0;
        match &item.status {
            DownloadStatus::Pending => {
                let st = c.layout_weight("等待下载…", 12.0, 500, 120.0)?;
                c.text_colored(
                    &st,
                    st_right - st.width,
                    rr.top + 30.0,
                    pal.muted.rgb,
                    pal.muted.alpha,
                );
            }
            DownloadStatus::Running { done, total } => {
                let bw = 136.0;
                let ratio = if *total > 0 {
                    (*done as f32 / *total as f32).clamp(0.0, 1.0)
                } else {
                    0.3
                };
                draw_progress_bar(
                    c,
                    st_right - bw,
                    rr.top + 24.0,
                    bw,
                    ratio,
                    false,
                    pal.accent.rgb,
                    0.95,
                    0.18,
                );
                let txt = if *total > 0 {
                    format!("{} / {}", format_bytes(*done), format_bytes(*total))
                } else {
                    format!("已下载 {}", format_bytes(*done))
                };
                let lt = c.layout_weight(&txt, 11.0, 500, 160.0)?;
                c.text_colored(
                    &lt,
                    st_right - lt.width,
                    rr.top + 43.0,
                    pal.muted.rgb,
                    pal.muted.alpha,
                );
            }
            DownloadStatus::Done { quality, .. } => {
                let q = if quality.is_empty() {
                    "已完成"
                } else {
                    quality
                };
                let qt = c.layout_weight(q, 11.0, 600, 90.0)?;
                let qw = qt.width + 12.0;
                let qr = rect(st_right - qw, rr.top + 13.0, qw, 18.0);
                c.pane_outline(qr, 4.0, pal.accent.with_alpha(0.65), 1.0);
                c.text_colored(&qt, qr.left + 6.0, qr.top + 9.0, pal.accent.rgb, 0.94);

                let play_t = c.layout_weight("点击播放", 11.5, 500, 80.0)?;
                c.text_colored(
                    &play_t,
                    st_right - play_t.width,
                    rr.top + 43.0,
                    pal.muted.rgb,
                    pal.muted.alpha,
                );
            }
            DownloadStatus::Failed { error } => {
                let msg = format!("失败：{error}");
                c.clip(rect(st_right - 190.0, rr.top + 14.0, 190.0, 32.0));
                let et = c.layout_weight(&msg, 12.0, 500, 190.0)?;
                c.text_colored(
                    &et,
                    (st_right - et.width).max(st_right - 190.0),
                    rr.top + 30.0,
                    DANGER,
                    0.94,
                );
                c.pop();
            }
        }

        // Remove button (pushed after row hit so it intercepts clicks)
        let rm_r = rect(rr.right - 36.0, rr.top + 16.0, 28.0, 28.0);
        let rm_action = Action::RemoveDownload(i);
        m.hits.push(rm_r, rm_action);
        if is_active(m, rm_action) {
            c.pane_color(rm_r, 14.0, pal.hover);
        }
        let xt = c.layout_weight("×", 15.0, 600, 28.0)?;
        c.text_colored(
            &xt,
            rm_r.left + (28.0 - xt.width) * 0.5,
            rm_r.top + 14.0,
            if is_active(m, rm_action) {
                DANGER
            } else {
                pal.muted.rgb
            },
            0.9,
        );
    }
    Ok(())
}

fn draw_cover_placeholder(c: &mut Canvas, r: crate::canvas::Rect, pal: Palette) {
    let side = (r.right - r.left).min(r.bottom - r.top);
    if let Ok(note) = c.layout_weight("♪", (side * 0.30).clamp(18.0, 56.0), 400, 120.0) {
        c.text_colored(
            &note,
            r.left + ((r.right - r.left) - note.width) * 0.5,
            r.top + (r.bottom - r.top) * 0.5,
            pal.faint.rgb,
            pal.faint.alpha * 0.65,
        );
    }
}
