//! Full Cloudy-RS native multi-page desktop UI shell matching `docs/ui.md`:
//! Sidebar, Discovery, Daily Recommend, Search, Local Music, Recent History,
//! Playlist/Album Details, Floating Bottom Player Bar, Now Playing, Modals & Toasts.
use crate::{
    art::{SIDE, THUMB_SIDE},
    canvas::{Canvas, Rect, rect},
    model::{Action, Modal, Model, Page, SearchTab, SettingsTab, SliderKind},
    theme::{CORNER_LG, CORNER_MD, CORNER_SM, Palette, WHITE},
    view_modals::draw_modal,
    view_nowplaying::{draw_now_playing, draw_transport_icon},
    view_pages,
};
use cloudy_netease::Track;
use cloudy_playback::Result;
use cloudy_storage::download::DownloadStatus;
use std::time::Duration;

const SIDEBAR_W: f32 = 216.0;
const BAR_H: f32 = 76.0;
pub(crate) const PAGE_PAD: f32 = 34.0;

pub fn is_active(m: &Model, action: Action) -> bool {
    m.hover == Some(action) || m.pressed.is_some_and(|(a, _)| a == action)
}

pub fn format_clock(d: Duration) -> String {
    let sec = d.as_secs_f64().round() as u64;
    format!("{}:{:02}", sec / 60, sec % 60)
}

pub fn format_ms(ms: u64) -> String {
    format_clock(Duration::from_millis(ms))
}

#[allow(clippy::too_many_arguments)]
pub fn draw_progress_bar(
    c: &Canvas,
    x: f32,
    y: f32,
    width: f32,
    progress: f32,
    hover: bool,
    fill_rgb: u32,
    fill_a: f32,
    track_a: f32,
) {
    let progress = progress.clamp(0.0, 1.0);
    let h = if hover { 6.0 } else { 4.0 };
    c.pane(rect(x, y - h * 0.5, width, h), h * 0.5, fill_rgb, track_a);
    if progress > 0.0 {
        c.pane(
            rect(x, y - h * 0.5, width * progress, h),
            h * 0.5,
            fill_rgb,
            fill_a,
        );
    }
    if hover {
        c.pane(
            rect(x + width * progress - 5.5, y - 5.5, 11.0, 11.0),
            5.5,
            fill_rgb,
            1.0,
        );
    }
}

pub fn draw(c: &mut Canvas, m: &mut Model) -> Result<()> {
    m.hits.clear();
    let pal = m.palette();

    if m.mini_mode {
        view_pages::draw_mini_player(c, m, pal)?;
        draw_toast(c, m, pal)?;
        return Ok(());
    }

    if m.np_progress >= 0.995 {
        draw_now_playing(c, m)?;
    } else {
        draw_shell(c, m, pal)?;
        if m.np_progress > 0.01 {
            // Smooth reveal clip from bottom bar to full window
            let w = c.width;
            let h = c.height;
            let top = (1.0 - m.np_progress) * (h - BAR_H);
            c.clip(rect(0.0, top, w, h - top));
            draw_now_playing(c, m)?;
            c.pop();
        }
    }

    draw_modal(c, m, pal)?;
    draw_toast(c, m, pal)?;
    Ok(())
}

fn draw_shell(c: &mut Canvas, m: &mut Model, pal: Palette) -> Result<()> {
    let w = c.width;
    let h = c.height;
    c.clear(pal.bg);

    draw_sidebar(c, m, pal, h)?;

    let content_x = SIDEBAR_W;
    let content_w = (w - SIDEBAR_W).max(200.0);
    let content_h = (h - BAR_H - 18.0).max(160.0);
    let content_r = rect(content_x, 0.0, content_w, content_h);
    c.clip(content_r);
    match m.page {
        Page::Discovery => draw_discovery_page(c, m, pal, content_x, content_w, content_h)?,
        Page::Daily => draw_daily_page(c, m, pal, content_x, content_w, content_h)?,
        Page::PersonalFm => view_pages::draw_fm_page(c, m, pal, content_x, content_w, content_h)?,
        Page::Search => draw_search_page(c, m, pal, content_x, content_w, content_h)?,
        Page::Podcast => view_pages::draw_podcast_page(c, m, pal, content_x, content_w, content_h)?,
        Page::PodcastDetail(_) => {
            view_pages::draw_podcast_detail(c, m, pal, content_x, content_w, content_h)?
        }
        Page::Cloud => view_pages::draw_cloud_page(c, m, pal, content_x, content_w, content_h)?,
        Page::Downloads => {
            view_pages::draw_downloads_page(c, m, pal, content_x, content_w, content_h)?
        }
        Page::Local => draw_local_page(c, m, pal, content_x, content_w, content_h)?,
        Page::Recent => draw_recent_page(c, m, pal, content_x, content_w, content_h)?,
        Page::Playlist(_) => draw_playlist_detail(c, m, pal, content_x, content_w, content_h)?,
        Page::Album(_) => draw_album_detail(c, m, pal, content_x, content_w, content_h)?,
        Page::Artist(_) => {
            view_pages::draw_artist_detail(c, m, pal, content_x, content_w, content_h)?
        }
    }
    c.pop();

    draw_player_bar(c, m, pal, w, h)?;
    Ok(())
}

fn draw_sidebar(c: &mut Canvas, m: &mut Model, pal: Palette, h: f32) -> Result<()> {
    c.fill_rect(rect(0.0, 0.0, SIDEBAR_W, h), pal.sidebar);
    c.stroke_colored(
        (SIDEBAR_W, 0.0),
        (SIDEBAR_W, h),
        1.0,
        pal.hairline.rgb,
        pal.hairline.alpha,
    );

    // Brand mark
    c.pane_color(rect(18.0, 18.0, 26.0, 26.0), 8.0, pal.accent);
    let note = c.layout_weight("♪", 15.0, 700, 30.0)?;
    c.text(&note, 18.0 + (26.0 - note.width) * 0.5, 31.0, 0.98);
    c.label_color("Cloudy-RS", 52.0, 31.0, 16.0, 800, pal.text)?;

    let active_downloads = m
        .downloads
        .items
        .iter()
        .filter(|i| {
            matches!(
                i.status,
                DownloadStatus::Pending | DownloadStatus::Running { .. }
            )
        })
        .count();

    let navs = [
        (Page::Discovery, "发现音乐"),
        (Page::Daily, "每日推荐"),
        (Page::PersonalFm, "私人 FM"),
        (Page::Search, "搜索"),
        (Page::Podcast, "播客电台"),
        (Page::Cloud, "音乐云盘"),
        (Page::Downloads, "下载管理"),
        (Page::Local, "本地音乐"),
        (Page::Recent, "最近播放"),
    ];
    let mut y = 58.0;
    for (page, label) in navs {
        let ir = rect(12.0, y, SIDEBAR_W - 24.0, 31.0);
        let action = Action::Nav(page);
        m.hits.push(ir, action);
        let selected =
            m.page == page || (page == Page::Podcast && matches!(m.page, Page::PodcastDetail(_)));
        if selected {
            c.pane_color(ir, CORNER_SM, pal.accent.with_alpha(0.15));
            c.label_color(label, ir.left + 14.0, ir.top + 15.5, 13.0, 600, pal.accent)?;
        } else {
            if is_active(m, action) {
                c.pane_color(ir, CORNER_SM, pal.hover);
            }
            c.label_color(label, ir.left + 14.0, ir.top + 15.5, 13.0, 500, pal.text)?;
        }
        if page == Page::Downloads && active_downloads > 0 {
            let badge = format!("{active_downloads}");
            let bt = c.layout_weight(&badge, 10.5, 700, 40.0)?;
            let bw = (bt.width + 10.0).max(18.0);
            let br = rect(ir.right - bw - 8.0, ir.top + 7.5, bw, 16.0);
            c.pane_color(br, 8.0, pal.accent);
            c.text(&bt, br.left + (bw - bt.width) * 0.5, br.top + 8.0, 0.98);
        }
        y += 34.0;
    }

    // User playlists if logged in and vertical room exists
    let foot_y = h - 128.0;
    if !m.user_made.is_empty() && y + 52.0 < foot_y {
        y += 10.0;
        c.label_color("我的歌单", 24.0, y, 11.5, 600, pal.muted)?;
        y += 16.0;
        let max_y = foot_y - 8.0;
        for pl in m.user_made.clone().iter().take(6) {
            if y + 30.0 > max_y {
                break;
            }
            let ir = rect(12.0, y, SIDEBAR_W - 24.0, 29.0);
            let action = Action::OpenPlaylist(pl.id);
            m.hits.push(ir, action);
            let selected = m.page == Page::Playlist(pl.id);
            if selected {
                c.pane_color(ir, CORNER_SM, pal.accent.with_alpha(0.15));
            } else if is_active(m, action) {
                c.pane_color(ir, CORNER_SM, pal.hover);
            }
            c.clip(ir);
            c.label_color(
                &pl.name,
                ir.left + 12.0,
                ir.top + 14.5,
                12.0,
                500,
                if selected { pal.accent } else { pal.text },
            )?;
            c.pop();
            y += 31.0;
        }
    }

    // Footer: Open local files, Settings, Account
    let open_r = rect(12.0, foot_y, SIDEBAR_W - 24.0, 32.0);
    m.hits.push(open_r, Action::OpenFiles);
    if is_active(m, Action::OpenFiles) {
        c.pane_color(open_r, CORNER_SM, pal.hover);
    }
    c.label_color(
        "打开音频文件…",
        open_r.left + 14.0,
        open_r.top + 16.0,
        12.5,
        500,
        pal.muted,
    )?;

    let set_r = rect(12.0, foot_y + 35.0, SIDEBAR_W - 24.0, 32.0);
    m.hits.push(
        set_r,
        Action::OpenModal(Modal::Settings(SettingsTab::Appearance)),
    );
    if is_active(
        m,
        Action::OpenModal(Modal::Settings(SettingsTab::Appearance)),
    ) {
        c.pane_color(set_r, CORNER_SM, pal.hover);
    }
    c.label_color(
        "设置",
        set_r.left + 14.0,
        set_r.top + 16.0,
        12.5,
        500,
        pal.text,
    )?;

    let acc_r = rect(12.0, foot_y + 73.0, SIDEBAR_W - 24.0, 42.0);
    m.hits.push(acc_r, Action::OpenModal(Modal::Login));
    c.pane_color(
        acc_r,
        CORNER_MD,
        if is_active(m, Action::OpenModal(Modal::Login)) {
            pal.hover
        } else {
            pal.card
        },
    );
    let acc_label = m
        .profile
        .as_ref()
        .map(|p| p.nickname.as_str())
        .unwrap_or("扫码登录网易云");
    c.pane_color(
        rect(acc_r.left + 8.0, acc_r.top + 9.0, 24.0, 24.0),
        12.0,
        pal.accent.with_alpha(0.24),
    );
    c.clip(rect(
        acc_r.left + 38.0,
        acc_r.top,
        acc_r.right - acc_r.left - 46.0,
        42.0,
    ));
    c.label_color(
        acc_label,
        acc_r.left + 40.0,
        acc_r.top + 21.0,
        12.5,
        600,
        pal.text,
    )?;
    c.pop();
    Ok(())
}

fn draw_discovery_page(
    c: &mut Canvas,
    m: &mut Model,
    pal: Palette,
    x: f32,
    w: f32,
    _h: f32,
) -> Result<()> {
    let mut y = 34.0 - m.scroll_y;
    let inner_w = (w - PAGE_PAD * 2.0).max(200.0);
    c.label_color("发现", x + PAGE_PAD, y, 28.0, 800, pal.text)?;
    y += 38.0;

    // Interactive 4-card Calendar Deck (Daily / Personal FM / Podcast / Cloud & Local)
    let deck_h = view_pages::draw_discovery_deck(c, m, pal, x + PAGE_PAD, y, inner_w)?;
    y += deck_h + 28.0;

    if m.discovery_loading && m.discovery_playlists.is_empty() {
        c.label_color(
            "正在从网易云音乐加载推荐内容…",
            x + PAGE_PAD,
            y + 20.0,
            14.0,
            400,
            pal.muted,
        )?;
        return Ok(());
    }
    if let Some(err) = &m.discovery_error {
        c.label_color(
            &format!("暂未连接在线服务（{err}）"),
            x + PAGE_PAD,
            y + 18.0,
            13.5,
            500,
            pal.muted,
        )?;
        c.label_color(
            "你可以直接拖入本地音频，或在「本地音乐」中添加文件夹播放。",
            x + PAGE_PAD,
            y + 46.0,
            13.0,
            400,
            pal.faint,
        )?;
        return Ok(());
    }

    // Section 1: 推荐歌单
    c.label_color("推荐歌单", x + PAGE_PAD, y, 18.0, 700, pal.text)?;
    y += 24.0;

    let cols = ((inner_w / 168.0).floor() as usize).clamp(3, 6);
    let gap = 16.0;
    let card_w = (inner_w - gap * (cols as f32 - 1.0)) / cols as f32;
    let playlists = m.discovery_playlists.clone();
    let rows_used = playlists.len().div_ceil(cols);

    for (i, pl) in playlists.iter().enumerate() {
        let col = i % cols;
        let row = i / cols;
        let cx = x + PAGE_PAD + col as f32 * (card_w + gap);
        let cy = y + row as f32 * (card_w + 54.0);
        let cover_r = rect(cx, cy, card_w, card_w);
        let action = Action::OpenPlaylist(pl.id);
        m.hits.push(rect(cx, cy, card_w, card_w + 42.0), action);

        c.pane_color(cover_r, CORNER_MD, pal.card);
        if let Some((key, pixels)) = m.request_thumb(pl.cover()) {
            let pixels = pixels.to_vec();
            let _ = c.artwork_cached(cover_r, CORNER_MD, key, THUMB_SIDE, &pixels);
        }
        if is_active(m, action) {
            c.pane_outline(cover_r, CORNER_MD, pal.accent, 2.0);
        }
        c.clip(rect(cx, cy + card_w + 6.0, card_w, 36.0));
        let title_t = c.layout_weight(&pl.name, 12.5, 600, card_w)?;
        c.text_colored(&title_t, cx, cy + card_w + 18.0, pal.text.rgb, 0.94);
        c.pop();
    }

    y += rows_used as f32 * (card_w + 54.0) + 18.0;

    // Section 2: 排行榜
    if !m.discovery_charts.is_empty() {
        c.label_color("排行榜", x + PAGE_PAD, y, 18.0, 700, pal.text)?;
        y += 24.0;
        let charts = m.discovery_charts.clone();
        let c_cols = if inner_w > 700.0 { 2 } else { 1 };
        let cw = (inner_w - gap * (c_cols as f32 - 1.0)) / c_cols as f32;
        for (i, ch) in charts.iter().enumerate() {
            let cx = x + PAGE_PAD + (i % c_cols) as f32 * (cw + gap);
            let cy = y + (i / c_cols) as f32 * 116.0;
            let cr = rect(cx, cy, cw, 102.0);
            let action = Action::OpenPlaylist(ch.id);
            m.hits.push(cr, action);
            c.pane_color(
                cr,
                CORNER_MD,
                if is_active(m, action) {
                    pal.hover
                } else {
                    pal.card
                },
            );
            c.pane_outline(cr, CORNER_MD, pal.hairline, 1.0);
            let art_r = rect(cx + 12.0, cy + 12.0, 78.0, 78.0);
            c.pane_color(art_r, CORNER_SM, pal.surface);
            if let Some((key, pixels)) = m.request_thumb(ch.cover()) {
                let pixels = pixels.to_vec();
                let _ = c.artwork_cached(art_r, CORNER_SM, key, THUMB_SIDE, &pixels);
            }
            c.label_color(&ch.name, cx + 104.0, cy + 24.0, 15.0, 700, pal.text)?;
            for (k, line) in ch.preview.iter().take(3).enumerate() {
                let txt = format!("{}. {} - {}", k + 1, line.first, line.second);
                c.clip(rect(
                    cx + 104.0,
                    cy + 38.0 + k as f32 * 18.0,
                    cw - 118.0,
                    18.0,
                ));
                c.label_color(
                    &txt,
                    cx + 104.0,
                    cy + 47.0 + k as f32 * 18.0,
                    12.0,
                    400,
                    pal.muted,
                )?;
                c.pop();
            }
        }
    }
    Ok(())
}

fn draw_daily_page(
    c: &mut Canvas,
    m: &mut Model,
    pal: Palette,
    x: f32,
    w: f32,
    _h: f32,
) -> Result<()> {
    let mut y = 34.0 - m.scroll_y;
    c.label_color("每日推荐", x + PAGE_PAD, y, 28.0, 800, pal.text)?;
    y += 44.0;
    draw_pill_button(
        c,
        m,
        pal,
        x + PAGE_PAD,
        y - 6.0,
        "▶  播放全部",
        Action::PlayAllDaily,
        true,
    )?;
    y += 46.0;

    if m.daily_loading {
        c.label_color(
            "正在加载每日推荐…",
            x + PAGE_PAD,
            y + 16.0,
            14.0,
            400,
            pal.muted,
        )?;
        return Ok(());
    }
    if m.daily_songs.is_empty() {
        c.label_color(
            "登录后即可查看为你定制的每日推荐歌曲",
            x + PAGE_PAD,
            y + 16.0,
            14.0,
            400,
            pal.muted,
        )?;
        return Ok(());
    }
    let songs = m.daily_songs.clone();
    draw_online_track_rows(
        c,
        m,
        pal,
        x + PAGE_PAD,
        y,
        w - PAGE_PAD * 2.0,
        &songs,
        Action::PlayDailyIndex,
    )
}

fn draw_search_page(
    c: &mut Canvas,
    m: &mut Model,
    pal: Palette,
    x: f32,
    w: f32,
    _h: f32,
) -> Result<()> {
    let mut y = 30.0 - m.scroll_y;
    c.label_color("搜索", x + PAGE_PAD, y, 28.0, 800, pal.text)?;
    y += 38.0;

    // Search input box
    let inner_w = (w - PAGE_PAD * 2.0).max(200.0);
    let box_w = (inner_w - 92.0).min(560.0);
    let input_r = rect(x + PAGE_PAD, y, box_w, 40.0);
    m.hits.push(input_r, Action::FocusSearch);
    c.pane_color(input_r, CORNER_MD, pal.card);
    c.pane_outline(
        input_r,
        CORNER_MD,
        if m.search_focused {
            pal.accent
        } else {
            pal.hairline
        },
        if m.search_focused { 1.6 } else { 1.0 },
    );
    let display = if m.search_query.is_empty() {
        if m.search_focused {
            "|"
        } else {
            "输入歌曲、歌手、专辑或歌单，按回车搜索"
        }
    } else if m.search_focused {
        // Show caret at end
        &format!("{}|", m.search_query)
    } else {
        &m.search_query
    };
    c.clip(rect(input_r.left + 12.0, input_r.top, box_w - 24.0, 40.0));
    c.label_color(
        display,
        input_r.left + 14.0,
        input_r.top + 20.0,
        14.0,
        400,
        if m.search_query.is_empty() {
            pal.faint
        } else {
            pal.text
        },
    )?;
    c.pop();

    let sw = draw_pill_button(
        c,
        m,
        pal,
        input_r.right + 12.0,
        y + 2.0,
        "搜索",
        Action::SubmitSearch,
        true,
    )?;
    let _ = draw_pill_button(
        c,
        m,
        pal,
        input_r.right + 12.0 + sw + 10.0,
        y + 2.0,
        "听歌识曲",
        Action::OpenModal(Modal::Recognize),
        false,
    )?;
    y += 56.0;

    // Tabs: 单曲 / 歌手 / 歌单 / 专辑 / 播客
    let tabs = [
        (SearchTab::Songs, "单曲"),
        (SearchTab::Artists, "歌手"),
        (SearchTab::Playlists, "歌单"),
        (SearchTab::Albums, "专辑"),
        (SearchTab::Podcasts, "播客"),
    ];
    let tab_w = 64.0;
    c.pane_color(
        rect(x + PAGE_PAD, y, tabs.len() as f32 * tab_w + 6.0, 30.0),
        15.0,
        pal.surface,
    );
    for (i, (tab, lbl)) in tabs.into_iter().enumerate() {
        let ir = rect(x + PAGE_PAD + 3.0 + i as f32 * tab_w, y + 3.0, tab_w, 24.0);
        let action = Action::SetSearchTab(tab);
        m.hits.push(ir, action);
        if m.search_tab == tab {
            c.pane_color(ir, 12.0, pal.accent);
        }
        let t = c.layout_weight(lbl, 12.5, 600, tab_w)?;
        c.text_colored(
            &t,
            ir.left + (tab_w - t.width) * 0.5,
            ir.top + 12.0,
            if m.search_tab == tab {
                WHITE
            } else {
                pal.text.rgb
            },
            0.94,
        );
    }
    y += 46.0;

    if m.search_loading {
        c.label_color("正在搜索…", x + PAGE_PAD, y + 16.0, 14.0, 400, pal.muted)?;
        return Ok(());
    }

    match m.search_tab {
        SearchTab::Songs => {
            let songs = m.search_result.songs.clone();
            if songs.is_empty() {
                c.label_color(
                    "输入关键词并按回车开始搜索",
                    x + PAGE_PAD,
                    y + 16.0,
                    13.5,
                    400,
                    pal.muted,
                )?;
            } else {
                draw_online_track_rows(
                    c,
                    m,
                    pal,
                    x + PAGE_PAD,
                    y,
                    inner_w,
                    &songs,
                    Action::PlaySearchSong,
                )?;
            }
        }
        SearchTab::Artists => {
            let artists = m.search_result.artists.clone();
            if artists.is_empty() {
                c.label_color(
                    "未找到相关歌手",
                    x + PAGE_PAD,
                    y + 16.0,
                    13.5,
                    400,
                    pal.muted,
                )?;
            } else {
                for (i, ar) in artists.iter().enumerate() {
                    let ry = y + i as f32 * 60.0;
                    let rr = rect(x + PAGE_PAD, ry, inner_w, 54.0);
                    let action = Action::OpenArtist(ar.id);
                    m.hits.push(rr, action);
                    if is_active(m, action) {
                        c.pane_color(rr, CORNER_MD, pal.hover);
                    }
                    let av = rect(rr.left + 8.0, ry + 7.0, 40.0, 40.0);
                    c.pane_color(av, 20.0, pal.surface);
                    if let Some((key, pixels)) = m.request_thumb(ar.cover()) {
                        let pixels = pixels.to_vec();
                        let _ = c.artwork_cached(av, 20.0, key, THUMB_SIDE, &pixels);
                    }
                    c.label_color(&ar.name, av.right + 14.0, ry + 20.0, 14.0, 600, pal.text)?;
                    c.label_color(
                        &format!("{} 首单曲  ·  {} 张专辑", ar.music_size, ar.album_size),
                        av.right + 14.0,
                        ry + 38.0,
                        12.0,
                        400,
                        pal.muted,
                    )?;
                }
            }
        }
        SearchTab::Playlists => {
            let pls = m.search_result.playlists.clone();
            for (i, pl) in pls.iter().enumerate() {
                let ry = y + i as f32 * 56.0;
                let rr = rect(x + PAGE_PAD, ry, inner_w, 52.0);
                let action = Action::OpenPlaylist(pl.id);
                m.hits.push(rr, action);
                if is_active(m, action) {
                    c.pane_color(rr, CORNER_MD, pal.hover);
                }
                c.label_color(&pl.name, rr.left + 14.0, ry + 18.0, 14.0, 600, pal.text)?;
                c.label_color(
                    &format!("{} 首  ·  {}", pl.track_count, pl.creator.nickname),
                    rr.left + 14.0,
                    ry + 36.0,
                    12.0,
                    400,
                    pal.muted,
                )?;
            }
        }
        SearchTab::Albums => {
            let albums = m.search_result.albums.clone();
            for (i, al) in albums.iter().enumerate() {
                let ry = y + i as f32 * 56.0;
                let rr = rect(x + PAGE_PAD, ry, inner_w, 52.0);
                let action = Action::OpenAlbum(al.id);
                m.hits.push(rr, action);
                if is_active(m, action) {
                    c.pane_color(rr, CORNER_MD, pal.hover);
                }
                c.label_color(&al.name, rr.left + 14.0, ry + 18.0, 14.0, 600, pal.text)?;
                c.label_color(
                    &al.artist_names(),
                    rr.left + 14.0,
                    ry + 36.0,
                    12.0,
                    400,
                    pal.muted,
                )?;
            }
        }
        SearchTab::Podcasts => {
            let pods = m.search_result.podcasts.clone();
            if pods.is_empty() {
                c.label_color(
                    "未找到相关播客",
                    x + PAGE_PAD,
                    y + 16.0,
                    13.5,
                    400,
                    pal.muted,
                )?;
            } else {
                for (i, pod) in pods.iter().enumerate() {
                    let ry = y + i as f32 * 60.0;
                    let rr = rect(x + PAGE_PAD, ry, inner_w, 54.0);
                    let action = Action::OpenPodcast(pod.id);
                    m.hits.push(rr, action);
                    if is_active(m, action) {
                        c.pane_color(rr, CORNER_MD, pal.hover);
                    }
                    c.label_color(&pod.name, rr.left + 14.0, ry + 19.0, 14.0, 600, pal.text)?;
                    c.label_color(
                        &format!("{}  ·  {} 期节目", pod.dj.nickname, pod.program_count),
                        rr.left + 14.0,
                        ry + 38.0,
                        12.0,
                        400,
                        pal.muted,
                    )?;
                }
            }
        }
    }
    Ok(())
}

fn draw_local_page(
    c: &mut Canvas,
    m: &mut Model,
    pal: Palette,
    x: f32,
    w: f32,
    _h: f32,
) -> Result<()> {
    let mut y = 34.0 - m.scroll_y;
    c.label_color(
        &format!("本地音乐（{} 首）", m.local_lib.tracks.len()),
        x + PAGE_PAD,
        y,
        28.0,
        800,
        pal.text,
    )?;
    y += 42.0;

    let mut bx = x + PAGE_PAD;
    bx += draw_pill_button(c, m, pal, bx, y, "▶  全部播放", Action::PlayAllLocal, true)? + 10.0;
    bx += draw_pill_button(
        c,
        m,
        pal,
        bx,
        y,
        "+ 添加文件夹…",
        Action::AddLocalFolder,
        false,
    )? + 10.0;
    let _ = draw_pill_button(c, m, pal, bx, y, "重新扫描", Action::RescanLocal, false)?;
    y += 50.0;

    if m.local_lib.tracks.is_empty() {
        c.label_color(
            "还没有本地歌曲。点击「+ 添加文件夹…」或直接把音频文件拖进窗口即可播放。",
            x + PAGE_PAD,
            y + 20.0,
            14.0,
            400,
            pal.muted,
        )?;
        return Ok(());
    }

    let inner_w = (w - PAGE_PAD * 2.0).max(200.0);
    let tracks = m.local_lib.tracks.clone();
    for (i, tr) in tracks.iter().enumerate() {
        let ry = y + i as f32 * 54.0;
        let rr = rect(x + PAGE_PAD, ry, inner_w, 50.0);
        let action = Action::PlayLocalIndex(i);
        m.hits.push(rr, action);
        let playing = m
            .current_track()
            .and_then(|c| c.local_path.as_ref())
            .is_some_and(|p| p == &tr.path);
        draw_song_row(
            c,
            pal,
            rr,
            i + 1,
            &tr.title,
            &format!("{}  ·  {}", tr.artist, tr.album),
            &tr.quality_label,
            &format_ms(tr.duration_ms),
            playing,
            is_active(m, action),
        )?;
    }
    Ok(())
}

fn draw_recent_page(
    c: &mut Canvas,
    m: &mut Model,
    pal: Palette,
    x: f32,
    w: f32,
    _h: f32,
) -> Result<()> {
    let mut y = 34.0 - m.scroll_y;
    c.label_color(
        &format!("最近播放（{} 首）", m.history.entries.len()),
        x + PAGE_PAD,
        y,
        28.0,
        800,
        pal.text,
    )?;
    y += 42.0;

    let mut bx = x + PAGE_PAD;
    bx += draw_pill_button(c, m, pal, bx, y, "▶  播放全部", Action::PlayAllRecent, true)? + 10.0;
    let _ = draw_pill_button(c, m, pal, bx, y, "清空记录", Action::ClearRecent, false)?;
    y += 50.0;

    if m.history.entries.is_empty() {
        c.label_color("暂无播放历史", x + PAGE_PAD, y + 20.0, 14.0, 400, pal.muted)?;
        return Ok(());
    }

    let inner_w = (w - PAGE_PAD * 2.0).max(200.0);
    let entries = m.history.entries.clone();
    for (i, entry) in entries.iter().enumerate() {
        let tr = &entry.track;
        let ry = y + i as f32 * 54.0;
        let rr = rect(x + PAGE_PAD, ry, inner_w, 50.0);
        let action = Action::PlayRecentIndex(i);
        m.hits.push(rr, action);
        let playing = m.current_track().is_some_and(|cur| cur.same_track(tr));
        draw_song_row(
            c,
            pal,
            rr,
            i + 1,
            &tr.title,
            &format!("{}  ·  {}", tr.artist, tr.album),
            &tr.quality_label,
            &format_ms(tr.duration_ms),
            playing,
            is_active(m, action),
        )?;
    }
    Ok(())
}

fn draw_playlist_detail(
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
            "正在加载歌单详情…",
            x + PAGE_PAD,
            y + 20.0,
            14.0,
            400,
            pal.muted,
        )?;
        return Ok(());
    }
    let Some(pl) = m.active_playlist.clone() else {
        c.label_color(
            "未找到歌单信息",
            x + PAGE_PAD,
            y + 20.0,
            14.0,
            400,
            pal.muted,
        )?;
        return Ok(());
    };

    let cover_r = rect(x + PAGE_PAD, y, 148.0, 148.0);
    c.pane_color(cover_r, CORNER_MD, pal.card);
    if let Some((key, pixels)) = m.request_thumb(pl.cover()) {
        let pixels = pixels.to_vec();
        let _ = c.artwork_cached(cover_r, CORNER_MD, key, THUMB_SIDE, &pixels);
    }
    let tx = cover_r.right + 24.0;
    c.label_color(&pl.name, tx, y + 24.0, 24.0, 800, pal.text)?;
    c.label_color(
        &format!("{}  ·  {} 首歌曲", pl.creator.nickname, pl.tracks.len()),
        tx,
        y + 60.0,
        13.0,
        500,
        pal.muted,
    )?;
    let _ = draw_pill_button(
        c,
        m,
        pal,
        tx,
        y + 104.0,
        "▶  播放全部",
        Action::PlayAllDetail,
        true,
    )?;
    y += 174.0;

    draw_online_track_rows(
        c,
        m,
        pal,
        x + PAGE_PAD,
        y,
        (w - PAGE_PAD * 2.0).max(200.0),
        &pl.tracks,
        Action::PlayDetailIndex,
    )
}

fn draw_album_detail(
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
            "正在加载专辑详情…",
            x + PAGE_PAD,
            y + 20.0,
            14.0,
            400,
            pal.muted,
        )?;
        return Ok(());
    }
    let Some(al) = m.active_album.clone() else {
        c.label_color(
            "未找到专辑信息",
            x + PAGE_PAD,
            y + 20.0,
            14.0,
            400,
            pal.muted,
        )?;
        return Ok(());
    };

    let cover_r = rect(x + PAGE_PAD, y, 148.0, 148.0);
    c.pane_color(cover_r, CORNER_MD, pal.card);
    if let Some((key, pixels)) = m.request_thumb(&al.pic_url) {
        let pixels = pixels.to_vec();
        let _ = c.artwork_cached(cover_r, CORNER_MD, key, THUMB_SIDE, &pixels);
    }
    let tx = cover_r.right + 24.0;
    c.label_color(&al.name, tx, y + 24.0, 24.0, 800, pal.text)?;
    c.label_color(
        &format!("{}  ·  {} 首歌曲", al.artist_names(), al.songs.len()),
        tx,
        y + 60.0,
        13.0,
        500,
        pal.muted,
    )?;
    let _ = draw_pill_button(
        c,
        m,
        pal,
        tx,
        y + 104.0,
        "▶  播放全部",
        Action::PlayAllDetail,
        true,
    )?;
    y += 174.0;

    draw_online_track_rows(
        c,
        m,
        pal,
        x + PAGE_PAD,
        y,
        (w - PAGE_PAD * 2.0).max(200.0),
        &al.songs,
        Action::PlayDetailIndex,
    )
}

#[allow(clippy::too_many_arguments)]
pub(crate) fn draw_online_track_rows(
    c: &mut Canvas,
    m: &mut Model,
    pal: Palette,
    x: f32,
    y: f32,
    w: f32,
    tracks: &[Track],
    make_action: fn(usize) -> Action,
) -> Result<()> {
    for (i, tr) in tracks.iter().enumerate() {
        let ry = y + i as f32 * 54.0;
        if ry > c.height + 60.0 || ry + 54.0 < -20.0 {
            continue;
        }
        let rr = rect(x, ry, w, 50.0);
        let action = make_action(i);
        m.hits.push(rr, action);
        let playing = m
            .current_track()
            .is_some_and(|cur| cur.id > 0 && cur.id == tr.id);
        let badge = if tr.fee == 1 { "VIP" } else { "" };
        draw_song_row(
            c,
            pal,
            rr,
            i + 1,
            &tr.name,
            &format!("{}  ·  {}", tr.artist_names(), tr.album.name),
            badge,
            &format_ms(tr.duration_ms),
            playing,
            is_active(m, action),
        )?;
    }
    Ok(())
}

#[allow(clippy::too_many_arguments)]
pub(crate) fn draw_song_row(
    c: &mut Canvas,
    pal: Palette,
    r: Rect,
    index: usize,
    title: &str,
    sub: &str,
    badge: &str,
    dur: &str,
    playing: bool,
    hovered: bool,
) -> Result<()> {
    if playing {
        c.pane_color(r, CORNER_MD, pal.accent.with_alpha(0.13));
    } else if hovered {
        c.pane_color(r, CORNER_MD, pal.hover);
    }
    let idx_s = if playing {
        "▶".to_owned()
    } else {
        format!("{index}")
    };
    c.label_color(
        &idx_s,
        r.left + 16.0,
        r.top + 25.0,
        12.5,
        600,
        if playing { pal.accent } else { pal.faint },
    )?;

    let text_w = (r.right - r.left - 150.0).max(80.0);
    c.clip(rect(r.left + 46.0, r.top, text_w, 50.0));
    c.label_color(
        title,
        r.left + 46.0,
        r.top + 17.0,
        14.0,
        600,
        if playing { pal.accent } else { pal.text },
    )?;
    c.label_color(sub, r.left + 46.0, r.top + 35.0, 12.0, 400, pal.muted)?;
    c.pop();

    if !badge.is_empty() {
        let bt = c.layout_weight(badge, 10.5, 600, 60.0)?;
        let bw = bt.width + 10.0;
        let br = rect(r.right - 74.0 - bw, r.top + 16.5, bw, 17.0);
        c.pane_outline(br, 4.0, pal.accent.with_alpha(0.65), 1.0);
        c.text_colored(&bt, br.left + 5.0, br.top + 8.5, pal.accent.rgb, 0.9);
    }
    let dt = c.layout_weight(dur, 12.0, 400, 60.0)?;
    c.text_colored(
        &dt,
        r.right - 16.0 - dt.width,
        r.top + 25.0,
        pal.muted.rgb,
        pal.muted.alpha,
    );
    Ok(())
}

#[allow(clippy::too_many_arguments)]
pub(crate) fn draw_pill_button(
    c: &mut Canvas,
    m: &mut Model,
    pal: Palette,
    x: f32,
    y: f32,
    label: &str,
    action: Action,
    primary: bool,
) -> Result<f32> {
    let t = c.layout_weight(label, 13.5, 600, 240.0)?;
    let w = t.width + 28.0;
    let r = rect(x, y, w, 34.0);
    m.hits.push(r, action);
    if primary {
        c.pane_color(r, 17.0, pal.accent);
        c.text(&t, x + 14.0, y + 17.0, 0.98);
    } else {
        c.pane_color(
            r,
            17.0,
            if is_active(m, action) {
                pal.hover
            } else {
                pal.card
            },
        );
        c.pane_outline(r, 17.0, pal.hairline, 1.0);
        c.text_colored(&t, x + 14.0, y + 17.0, pal.text.rgb, 0.92);
    }
    Ok(w)
}

/// Floating glass-inspired persistent Bottom Player Bar matching Cloudy's capsule design.
fn draw_player_bar(c: &mut Canvas, m: &mut Model, pal: Palette, w: f32, h: f32) -> Result<()> {
    let bar_x = SIDEBAR_W + 16.0;
    let bar_w = (w - SIDEBAR_W - 32.0).max(460.0);
    let bar_y = h - BAR_H - 12.0;
    let bar_r = rect(bar_x, bar_y, bar_w, BAR_H);

    c.shadow(bar_r, CORNER_LG, 14, 10.0, 0.28);
    c.pane_color(bar_r, CORNER_LG, pal.bar_bg);
    c.pane_outline(bar_r, CORNER_LG, pal.hairline, 1.0);

    // Left: Cover + Track Info (click opens Now Playing, artist jumps to Artist page) + Like
    let left_w = (bar_w * 0.22).clamp(132.0, 218.0);
    let info_r = rect(bar_x + 12.0, bar_y + 12.0, left_w, 52.0);
    m.hits.push(info_r, Action::OpenNowPlaying);
    let cov_r = rect(info_r.left, info_r.top, 52.0, 52.0);
    c.pane_color(cov_r, CORNER_SM, pal.surface);
    if !c.artwork_cached(cov_r, CORNER_SM, m.cover_key, SIDE, &m.cover_pixels)? {
        let note = c.layout_weight("♪", 20.0, 400, 30.0)?;
        c.text_colored(
            &note,
            cov_r.left + 17.0,
            cov_r.top + 26.0,
            pal.faint.rgb,
            pal.faint.alpha,
        );
    }
    let (title, artist, artist_id) = m
        .current_track()
        .map(|t| {
            (
                if t.title.is_empty() {
                    "未播放".to_owned()
                } else {
                    t.title.clone()
                },
                if t.artist.is_empty() {
                    "点击选择歌曲".to_owned()
                } else {
                    t.artist.clone()
                },
                t.artist_id,
            )
        })
        .unwrap_or_else(|| ("Cloudy-RS".into(), "点击选择歌曲或拖入音频".into(), 0));
    let text_clip_w = (left_w - 64.0).max(60.0);
    c.clip(rect(cov_r.right + 12.0, info_r.top, text_clip_w, 52.0));
    c.label_color(
        &title,
        cov_r.right + 12.0,
        info_r.top + 17.0,
        13.5,
        600,
        pal.text,
    )?;
    if artist_id > 0 {
        let art_r = rect(cov_r.right + 12.0, info_r.top + 27.0, text_clip_w, 20.0);
        m.hits.push(art_r, Action::OpenArtist(artist_id));
        c.label_color(
            &artist,
            cov_r.right + 12.0,
            info_r.top + 36.0,
            12.0,
            400,
            if is_active(m, Action::OpenArtist(artist_id)) {
                pal.accent
            } else {
                pal.muted
            },
        )?;
    } else {
        c.label_color(
            &artist,
            cov_r.right + 12.0,
            info_r.top + 36.0,
            12.0,
            400,
            pal.muted,
        )?;
    }
    c.pop();

    // Heart (Like) button beside track info when space permits
    let like_r = rect(info_r.right + 4.0, bar_y + 24.0, 28.0, 28.0);
    m.hits.push(like_r, Action::ToggleLikeCurrent);
    if is_active(m, Action::ToggleLikeCurrent) {
        c.pane_color(like_r, 14.0, pal.hover);
    }
    let liked = m.is_current_liked();
    let ht = c.layout_weight(if liked { "♥" } else { "♡" }, 14.5, 600, 28.0)?;
    c.text_colored(
        &ht,
        like_r.left + (28.0 - ht.width) * 0.5,
        like_r.top + 14.0,
        if liked { pal.accent.rgb } else { pal.muted.rgb },
        0.92,
    );

    // Center: Transport + Progress bar
    let cx = bar_x + bar_w * 0.5;
    let ctrl_y = bar_y + 27.0;
    let btns = [
        (Action::Mode, -86.0),
        (Action::Previous, -44.0),
        (Action::Play, 0.0),
        (Action::Next, 44.0),
    ];
    for (action, dx) in btns {
        let bx = cx + dx;
        let r = rect(bx - 18.0, ctrl_y - 18.0, 36.0, 36.0);
        m.hits.push(r, action);
        if action == Action::Play {
            c.pane_color(r, 18.0, pal.accent);
            draw_transport_icon(c, m, action, bx, ctrl_y, 0.72, WHITE)?;
        } else {
            if is_active(m, action) {
                c.pane_color(r, 18.0, pal.hover);
            }
            draw_transport_icon(c, m, action, bx, ctrl_y, 0.78, pal.text.rgb)?;
        }
    }

    let seek_w = (bar_w * 0.30).clamp(140.0, 340.0);
    let sx = cx - seek_w * 0.5;
    let sy = bar_y + 57.0;
    let pos = m.time();
    let dur = m.duration().unwrap_or_default();
    let prog = if dur.is_zero() {
        0.0
    } else {
        pos.as_secs_f32() / dur.as_secs_f32()
    };
    m.hits.push(
        rect(sx, sy - 10.0, seek_w, 20.0),
        Action::Slider(SliderKind::Progress),
    );
    draw_progress_bar(
        c,
        sx,
        sy,
        seek_w,
        prog,
        is_active(m, Action::Slider(SliderKind::Progress)),
        pal.accent.rgb,
        0.95,
        if pal.dark { 0.16 } else { 0.14 },
    );
    let el = c.layout_weight(&format_clock(pos), 10.5, 400, 50.0)?;
    c.text_colored(&el, sx - el.width - 8.0, sy, pal.muted.rgb, pal.muted.alpha);
    let dl = c.layout_weight(&format_clock(dur), 10.5, 400, 50.0)?;
    c.text_colored(&dl, sx + seek_w + 8.0, sy, pal.muted.rgb, pal.muted.alpha);

    // Right: Expand vector chevron, Mini, Queue, Comments, Download, Effects, Desktop lyrics, Volume
    let mut rx = bar_r.right - 12.0;
    let exp_r = rect(rx - 28.0, bar_y + 24.0, 28.0, 28.0);
    m.hits.push(exp_r, Action::OpenNowPlaying);
    if is_active(m, Action::OpenNowPlaying) {
        c.pane_color(exp_r, 14.0, pal.hover);
    }
    let ecx = exp_r.left + 14.0;
    let ecy = exp_r.top + 14.0;
    c.stroke_colored(
        (ecx - 5.0, ecy + 2.5),
        (ecx, ecy - 2.5),
        1.8,
        pal.text.rgb,
        0.82,
    );
    c.stroke_colored(
        (ecx, ecy - 2.5),
        (ecx + 5.0, ecy + 2.5),
        1.8,
        pal.text.rgb,
        0.82,
    );
    rx -= 32.0;

    let mut tools: Vec<(Action, &str, bool)> = vec![
        (
            Action::OpenModal(Modal::QueueDrawer),
            "队列",
            m.modal == Modal::QueueDrawer,
        ),
        (
            Action::OpenModal(Modal::Effects),
            "音效",
            m.settings.effects.enabled,
        ),
        (Action::ToggleDesktopLyrics, "词", m.settings.desktop_lyrics),
    ];
    if bar_w >= 760.0 {
        tools.insert(0, (Action::ToggleMiniMode, "迷", m.mini_mode));
        tools.insert(2, (Action::OpenComments, "评", m.modal == Modal::Comments));
        tools.insert(3, (Action::DownloadCurrent, "↓", false));
    }

    for (action, lbl, active) in tools {
        let t = c.layout_weight(lbl, 11.5, 600, 56.0)?;
        let bw = (t.width + 13.0).max(26.0);
        if rx - bw < sx + seek_w + 42.0 {
            break;
        }
        rx -= bw;
        let br = rect(rx, bar_y + 24.0, bw, 28.0);
        m.hits.push(br, action);
        if active {
            c.pane_color(br, 14.0, pal.accent.with_alpha(0.18));
        } else if is_active(m, action) {
            c.pane_color(br, 14.0, pal.hover);
        }
        c.text_colored(
            &t,
            br.left + (bw - t.width) * 0.5,
            br.top + 14.0,
            if active { pal.accent.rgb } else { pal.text.rgb },
            0.9,
        );
        rx -= 4.0;
    }

    // Mini volume slider when bar is wide enough
    if rx > sx + seek_w + 106.0 {
        let vw = 56.0;
        rx -= vw + 6.0;
        let vr = rect(rx, bar_y + 28.0, vw, 20.0);
        m.hits.push(vr, Action::Slider(SliderKind::Volume));
        draw_progress_bar(
            c,
            rx,
            bar_y + 38.0,
            vw,
            m.volume,
            is_active(m, Action::Slider(SliderKind::Volume)),
            pal.text.rgb,
            0.78,
            0.16,
        );
    }
    Ok(())
}

fn draw_toast(c: &mut Canvas, m: &Model, pal: Palette) -> Result<()> {
    let Some((msg, _)) = &m.toast else {
        return Ok(());
    };
    let t = c.layout_weight(msg, 13.0, 600, 460.0)?;
    let tw = t.width + 32.0;
    let r = rect((c.width - tw) * 0.5, 18.0, tw, 36.0);
    c.shadow(r, 18.0, 10, 8.0, 0.32);
    c.pane_color(r, 18.0, pal.modal_bg);
    c.pane_outline(r, 18.0, pal.hairline, 1.0);
    c.text_colored(&t, r.left + 16.0, r.top + 18.0, pal.text.rgb, 0.96);
    Ok(())
}
