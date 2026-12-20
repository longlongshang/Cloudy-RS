//! Modals and drawers matching `docs/ui.md` and `AGENTS.md` ("Settings rows"):
//! Settings (48px rows, switches, segmented controls, accent swatches, local folders, cache),
//! Audio Effects (9 presets + 10-band EQ + room/spatial), QR Login, and Queue Drawer.
use crate::{
    canvas::{Canvas, Rect, rect},
    model::{Action, Modal, Model, SettingsTab, SliderKind},
    theme::{CORNER_LG, CORNER_MD, CORNER_SM, CORNER_XL, Color, DANGER, Palette, WHITE},
    view::is_active,
    view_pages::short_path,
};
use cloudy_core::audio::effects::BANDS;
use cloudy_netease::Comment;
use cloudy_playback::Result;
use cloudy_storage::{
    format_bytes,
    settings::{
        ACCENT_SWATCHES, Appearance, AudioQuality, BackdropStyle, EFFECT_PRESETS, MotionLevel,
        ROOM_DEFS,
    },
};

pub fn draw_modal(c: &mut Canvas, m: &mut Model, pal: Palette) -> Result<()> {
    if m.modal == Modal::None {
        return Ok(());
    }
    let w = c.width;
    let h = c.height;
    let full = rect(0.0, 0.0, w, h);
    c.fill_rect(full, Color::rgba(0x000000, 0.45));
    m.hits.push(full, Action::ModalBackdrop);

    match m.modal {
        Modal::None => {}
        Modal::Settings(tab) => draw_settings_modal(c, m, pal, tab)?,
        Modal::Effects => draw_effects_modal(c, m, pal)?,
        Modal::Login => draw_login_modal(c, m, pal)?,
        Modal::QueueDrawer => draw_queue_drawer(c, m, pal)?,
        Modal::Comments => draw_comments_drawer(c, m, pal)?,
        Modal::Recognize => draw_recognize_modal(c, m, pal)?,
    }
    Ok(())
}

fn draw_settings_modal(
    c: &mut Canvas,
    m: &mut Model,
    pal: Palette,
    tab: SettingsTab,
) -> Result<()> {
    let mw = (c.width - 80.0).clamp(560.0, 760.0);
    let mh = (c.height - 80.0).clamp(440.0, 560.0);
    let x = (c.width - mw) * 0.5;
    let y = (c.height - mh) * 0.5;
    let box_r = rect(x, y, mw, mh);
    c.shadow(box_r, CORNER_XL, 18, 18.0, 0.42);
    c.pane_color(box_r, CORNER_XL, pal.modal_bg);
    c.pane_outline(box_r, CORNER_XL, pal.hairline, 1.0);
    m.hits.push(box_r, Action::ModalBody);

    // Left category rail separated by a subtle hairline
    let rail_w = 168.0;
    c.stroke_colored(
        (x + rail_w, y + 18.0),
        (x + rail_w, y + mh - 18.0),
        1.0,
        pal.hairline.rgb,
        pal.hairline.alpha,
    );
    c.label_color("设置", x + 22.0, y + 32.0, 20.0, 700, pal.text)?;

    let tabs = [
        (SettingsTab::Appearance, "外观与界面"),
        (SettingsTab::Playback, "歌词与播放"),
        (SettingsTab::LocalCache, "本地与缓存"),
        (SettingsTab::About, "关于"),
    ];
    for (i, (t, label)) in tabs.into_iter().enumerate() {
        let ir = rect(x + 12.0, y + 66.0 + i as f32 * 40.0, rail_w - 24.0, 34.0);
        let action = Action::OpenModal(Modal::Settings(t));
        m.hits.push(ir, action);
        if tab == t {
            c.pane_color(ir, CORNER_SM, pal.accent.with_alpha(0.16));
            c.label_color(label, ir.left + 12.0, ir.top + 17.0, 13.5, 600, pal.accent)?;
        } else {
            if is_active(m, action) {
                c.pane_color(ir, CORNER_SM, pal.hover);
            }
            c.label_color(label, ir.left + 12.0, ir.top + 17.0, 13.5, 500, pal.text)?;
        }
    }

    // Close button top-right
    let close_r = rect(x + mw - 44.0, y + 16.0, 28.0, 28.0);
    m.hits.push(close_r, Action::CloseModal);
    if is_active(m, Action::CloseModal) {
        c.pane_color(close_r, 14.0, pal.hover);
    }
    c.label_color(
        "×",
        close_r.left + 9.0,
        close_r.top + 14.0,
        16.0,
        600,
        pal.muted,
    )?;

    let cx = x + rail_w + 26.0;
    let cw = mw - rail_w - 52.0;
    let heading = match tab {
        SettingsTab::Appearance => "外观与界面",
        SettingsTab::Playback => "歌词与播放",
        SettingsTab::LocalCache => "本地与缓存",
        SettingsTab::About => "关于",
    };
    c.label_color(heading, cx, y + 30.0, 18.0, 700, pal.text)?;
    let viewport_top = y + 54.0;
    let viewport_h = (mh - 72.0).max(120.0);
    let max_scroll = match tab {
        SettingsTab::Appearance => (48.0 * 7.0 + 16.0 - viewport_h).max(0.0),
        SettingsTab::Playback => (48.0 * 14.0 + 36.0 - viewport_h).max(0.0),
        SettingsTab::LocalCache => {
            (184.0 + 18.0 + 48.0 * (m.settings.local_folders.len() + 1) as f32 - viewport_h)
                .max(0.0)
        }
        _ => 0.0,
    };
    m.modal_scroll_y = m.modal_scroll_y.clamp(0.0, max_scroll);
    let body_r = rect(cx - 4.0, viewport_top, cw + 14.0, viewport_h);
    let first = m.hits.zones.len();
    c.clip(body_r);
    let mut cy = viewport_top + 4.0 - m.modal_scroll_y;

    match tab {
        SettingsTab::Appearance => {
            // Group card with 48px rows per AGENTS.md "Settings rows"
            let card = rect(cx, cy, cw, 48.0 * 7.0);
            c.pane_color(card, CORNER_MD, pal.card);
            c.pane_outline(card, CORNER_MD, pal.hairline, 1.0);

            // Row 1: Appearance segmented
            draw_row_segmented(
                c,
                m,
                pal,
                rect(cx, cy, cw, 48.0),
                "外观",
                &[
                    (
                        "浅色",
                        Action::SetAppearance(Appearance::Light),
                        m.settings.appearance == Appearance::Light,
                    ),
                    (
                        "深色",
                        Action::SetAppearance(Appearance::Dark),
                        m.settings.appearance == Appearance::Dark,
                    ),
                    (
                        "跟随",
                        Action::SetAppearance(Appearance::System),
                        m.settings.appearance == Appearance::System,
                    ),
                ],
            )?;
            draw_row_divider(c, pal, cx, cy + 48.0, cw);

            // Row 2: Now Playing dynamic backdrop value selector
            let next_bd = {
                let all = BackdropStyle::ALL;
                let idx = all
                    .iter()
                    .position(|&s| s == m.settings.backdrop)
                    .unwrap_or(0);
                all[(idx + 1) % all.len()]
            };
            draw_row_value(
                c,
                m,
                pal,
                rect(cx, cy + 48.0, cw, 48.0),
                "播放页背景",
                m.settings.backdrop.label(),
                Action::SetBackdrop(next_bd),
            )?;
            draw_row_divider(c, pal, cx, cy + 96.0, cw);

            // Row 3: Motion segmented
            draw_row_segmented(
                c,
                m,
                pal,
                rect(cx, cy + 96.0, cw, 48.0),
                "界面动画",
                &[
                    (
                        "关",
                        Action::SetMotion(MotionLevel::Off),
                        m.settings.motion == MotionLevel::Off,
                    ),
                    (
                        "精简",
                        Action::SetMotion(MotionLevel::Lite),
                        m.settings.motion == MotionLevel::Lite,
                    ),
                    (
                        "完整",
                        Action::SetMotion(MotionLevel::Full),
                        m.settings.motion == MotionLevel::Full,
                    ),
                ],
            )?;
            draw_row_divider(c, pal, cx, cy + 144.0, cw);

            // Row 4: Power saver switch
            draw_row_switch(
                c,
                m,
                pal,
                rect(cx, cy + 144.0, cw, 48.0),
                "省电模式",
                m.settings.power_saver,
                Action::TogglePowerSaver,
            )?;
            draw_row_divider(c, pal, cx, cy + 192.0, cw);

            // Row 5: Accent swatches + cover color
            let sw_row = rect(cx, cy + 192.0, cw, 48.0);
            c.label_color(
                "主题色",
                sw_row.left + 16.0,
                sw_row.top + 24.0,
                14.0,
                500,
                pal.text,
            )?;
            let mut sx = sw_row.right - 16.0;
            // Cover accent pill
            let cov_r = rect(sx - 56.0, sw_row.top + 11.0, 56.0, 26.0);
            m.hits.push(cov_r, Action::ToggleAccentCover);
            c.pane_color(
                cov_r,
                13.0,
                if m.settings.accent_cover {
                    pal.accent.with_alpha(0.22)
                } else {
                    pal.hover
                },
            );
            let ct = c.layout_weight("封面", 12.0, 600, 60.0)?;
            c.text_colored(
                &ct,
                cov_r.left + (56.0 - ct.width) * 0.5,
                cov_r.top + 13.0,
                if m.settings.accent_cover {
                    pal.accent.rgb
                } else {
                    pal.text.rgb
                },
                0.92,
            );
            sx -= 66.0;
            for &(_, rgb) in ACCENT_SWATCHES.iter().rev() {
                sx -= 22.0;
                let sr = rect(sx, sw_row.top + 14.0, 20.0, 20.0);
                m.hits.push(sr, Action::SetAccent(rgb));
                c.pane(sr, 10.0, rgb, 1.0);
                if !m.settings.accent_cover && m.settings.accent_rgb == rgb {
                    c.pane_outline(
                        rect(sr.left - 3.0, sr.top - 3.0, 26.0, 26.0),
                        13.0,
                        pal.text,
                        1.8,
                    );
                }
                sx -= 8.0;
            }
            draw_row_divider(c, pal, cx, cy + 240.0, cw);

            // Row 6: Close behavior
            draw_row_switch(
                c,
                m,
                pal,
                rect(cx, cy + 240.0, cw, 48.0),
                "关闭窗口时隐藏到托盘",
                m.settings.close_to_tray,
                Action::ToggleCloseToTray,
            )?;
            draw_row_divider(c, pal, cx, cy + 288.0, cw);

            // Row 7: Taskbar progress
            draw_row_switch(
                c,
                m,
                pal,
                rect(cx, cy + 288.0, cw, 48.0),
                "任务栏显示播放进度",
                m.settings.taskbar_progress,
                Action::ToggleTaskbarProgress,
            )?;
        }
        SettingsTab::Playback => {
            // Group 1: Audio & Playback (7 rows)
            let card1 = rect(cx, cy, cw, 48.0 * 7.0);
            c.pane_color(card1, CORNER_MD, pal.card);
            c.pane_outline(card1, CORNER_MD, pal.hairline, 1.0);

            let next_q = match m.settings.quality {
                AudioQuality::Standard => AudioQuality::Exhigh,
                AudioQuality::Higher | AudioQuality::Exhigh => AudioQuality::Lossless,
                AudioQuality::Lossless => AudioQuality::Hires,
                AudioQuality::Hires => AudioQuality::Jymaster,
                AudioQuality::Jymaster => AudioQuality::Standard,
            };
            draw_row_value(
                c,
                m,
                pal,
                rect(cx, cy, cw, 48.0),
                "在线播放音质",
                m.settings.quality.label(),
                Action::SetQuality(next_q),
            )?;
            draw_row_divider(c, pal, cx, cy + 48.0, cw);

            draw_row_switch(
                c,
                m,
                pal,
                rect(cx, cy + 48.0, cw, 48.0),
                "响度均衡",
                m.settings.normalize_loudness,
                Action::ToggleNormalizeLoudness,
            )?;
            draw_row_divider(c, pal, cx, cy + 96.0, cw);

            let speed_lbl = format!("{:.2}×", m.settings.playback_speed);
            draw_row_value(
                c,
                m,
                pal,
                rect(cx, cy + 96.0, cw, 48.0),
                "播放倍速",
                &speed_lbl,
                Action::CycleSpeed,
            )?;
            draw_row_divider(c, pal, cx, cy + 144.0, cw);

            let fade_lbl = if m.settings.fade_ms == 0 {
                "关闭".to_owned()
            } else {
                format!("{} ms", m.settings.fade_ms)
            };
            draw_row_value(
                c,
                m,
                pal,
                rect(cx, cy + 144.0, cw, 48.0),
                "切歌淡入",
                &fade_lbl,
                Action::CycleFade,
            )?;
            draw_row_divider(c, pal, cx, cy + 192.0, cw);

            let dev_lbl = if m.settings.audio_device.is_empty() {
                "系统默认".to_owned()
            } else {
                let s = &m.settings.audio_device;
                if s.chars().count() > 16 {
                    format!("{}…", s.chars().take(15).collect::<String>())
                } else {
                    s.clone()
                }
            };
            draw_row_value(
                c,
                m,
                pal,
                rect(cx, cy + 192.0, cw, 48.0),
                "音频输出设备",
                &dev_lbl,
                Action::CycleAudioDevice,
            )?;
            draw_row_divider(c, pal, cx, cy + 240.0, cw);

            draw_row_switch(
                c,
                m,
                pal,
                rect(cx, cy + 240.0, cw, 48.0),
                "Discord 播放状态",
                m.settings.discord_rpc,
                Action::ToggleDiscordRpc,
            )?;
            draw_row_divider(c, pal, cx, cy + 288.0, cw);

            draw_row_switch(
                c,
                m,
                pal,
                rect(cx, cy + 288.0, cw, 48.0),
                "智能转场 (AutoMix)",
                m.settings.automix,
                Action::ToggleAutoMix,
            )?;

            // Group 2: Lyrics
            cy += 48.0 * 7.0 + 18.0;
            let card2 = rect(cx, cy, cw, 48.0 * 7.0);
            c.pane_color(card2, CORNER_MD, pal.card);
            c.pane_outline(card2, CORNER_MD, pal.hairline, 1.0);

            draw_row_switch(
                c,
                m,
                pal,
                rect(cx, cy, cw, 48.0),
                "歌词景深模糊",
                m.settings.lyric_blur,
                Action::ToggleLyricBlur,
            )?;
            draw_row_divider(c, pal, cx, cy + 48.0, cw);
            draw_row_switch(
                c,
                m,
                pal,
                rect(cx, cy + 48.0, cw, 48.0),
                "演唱行柔光效果",
                m.settings.lyric_glow,
                Action::ToggleLyricGlow,
            )?;
            draw_row_divider(c, pal, cx, cy + 96.0, cw);
            draw_row_switch(
                c,
                m,
                pal,
                rect(cx, cy + 96.0, cw, 48.0),
                "显示翻译歌词",
                m.settings.lyric_trans,
                Action::ToggleTrans,
            )?;
            draw_row_divider(c, pal, cx, cy + 144.0, cw);
            draw_row_switch(
                c,
                m,
                pal,
                rect(cx, cy + 144.0, cw, 48.0),
                "显示音译歌词",
                m.settings.lyric_roman,
                Action::ToggleRoman,
            )?;
            draw_row_divider(c, pal, cx, cy + 192.0, cw);
            draw_row_switch(
                c,
                m,
                pal,
                rect(cx, cy + 192.0, cw, 48.0),
                "桌面悬浮歌词",
                m.settings.desktop_lyrics,
                Action::ToggleDesktopLyrics,
            )?;
            draw_row_divider(c, pal, cx, cy + 240.0, cw);
            draw_row_switch(
                c,
                m,
                pal,
                rect(cx, cy + 240.0, cw, 48.0),
                "锁定桌面歌词（鼠标穿透）",
                m.settings.desktop_lyrics_locked,
                Action::ToggleDesktopLyricsLock,
            )?;
            draw_row_divider(c, pal, cx, cy + 288.0, cw);
            draw_row_switch(
                c,
                m,
                pal,
                rect(cx, cy + 288.0, cw, 48.0),
                "其他来源逐字歌词",
                m.settings.more_words,
                Action::ToggleMoreWords,
            )?;
        }
        SettingsTab::LocalCache => {
            // Cache & Download directory group (3 rows)
            let cache_card = rect(cx, cy, cw, 144.0);
            c.pane_color(cache_card, CORNER_MD, pal.card);
            c.pane_outline(cache_card, CORNER_MD, pal.hairline, 1.0);
            let dl_short = short_path(&m.download_dir());
            draw_row_value(
                c,
                m,
                pal,
                rect(cx, cy, cw, 48.0),
                "下载保存位置",
                &dl_short,
                Action::ChooseDownloadDir,
            )?;
            draw_row_divider(c, pal, cx, cy + 48.0, cw);

            let used = format!("已用 {}", format_bytes(m.dirs.cache_size_bytes()));
            c.label_color("音频与封面缓存", cx + 16.0, cy + 72.0, 14.0, 500, pal.text)?;
            let ut = c.layout_weight(&used, 13.5, 500, 160.0)?;
            c.text_colored(
                &ut,
                cx + cw - 16.0 - ut.width,
                cy + 72.0,
                pal.muted.rgb,
                pal.muted.alpha,
            );
            draw_row_divider(c, pal, cx, cy + 96.0, cw);

            let clr_r = rect(cx, cy + 96.0, cw, 48.0);
            m.hits.push(clr_r, Action::ClearCache);
            if is_active(m, Action::ClearCache) {
                c.pane_color(clr_r, CORNER_SM, pal.hover);
            }
            c.label_color(
                "清理缓存",
                cx + 16.0,
                cy + 120.0,
                14.0,
                600,
                if is_active(m, Action::ClearCache) {
                    Color::hex(DANGER)
                } else {
                    pal.muted
                },
            )?;

            cy += 166.0;
            c.label_color("本地音乐文件夹", cx, cy, 13.0, 600, pal.muted)?;
            cy += 18.0;
            let folder_count = m.settings.local_folders.len();
            let card_h = 48.0 * (folder_count + 1) as f32;
            let fcard = rect(cx, cy, cw, card_h);
            c.pane_color(fcard, CORNER_MD, pal.card);
            c.pane_outline(fcard, CORNER_MD, pal.hairline, 1.0);
            for (i, f) in m.settings.local_folders.iter().enumerate() {
                let ry = cy + i as f32 * 48.0;
                if ry + 48. <= body_r.top {
                    continue;
                }
                if ry >= body_r.bottom {
                    break;
                }
                let s = short_path(f);
                c.clip(rect(cx + 12., ry, (cw - 80.).max(1.), 48.));
                c.label_color(&s, cx + 16.0, ry + 24.0, 13.0, 500, pal.text)?;
                c.pop();
                let rm = rect(cx + cw - 58.0, ry + 10.0, 44.0, 28.0);
                m.hits.push(rm, Action::RemoveLocalFolder(i));
                c.label_color(
                    "移除",
                    rm.left + 8.0,
                    rm.top + 14.0,
                    12.5,
                    600,
                    Color::hex(DANGER),
                )?;
                draw_row_divider(c, pal, cx, ry + 48.0, cw);
            }
            let add_y = cy + folder_count as f32 * 48.0;
            let add_r = rect(cx, add_y, cw, 48.0);
            m.hits.push(add_r, Action::AddLocalFolder);
            if is_active(m, Action::AddLocalFolder) {
                c.pane_color(add_r, CORNER_SM, pal.hover);
            }
            c.label_color(
                "+ 添加本地音乐文件夹…",
                cx + 16.0,
                add_y + 24.0,
                14.0,
                600,
                pal.accent,
            )?;
        }
        SettingsTab::About => {
            let heading = format!("Cloudy-RS  v{}", env!("CARGO_PKG_VERSION"));
            c.label_color(&heading, cx, cy + 4.0, 24.0, 800, pal.text)?;
            c.label_color(
                "纯 Rust 原生网易云音乐客户端（Windows + Linux）",
                cx,
                cy + 36.0,
                13.5,
                500,
                pal.muted,
            )?;
            let info_r = rect(cx, cy + 64.0, cw, 204.0);
            c.pane_color(info_r, CORNER_MD, pal.card);
            c.pane_outline(info_r, CORNER_MD, pal.hairline, 1.0);
            let lines = [
                "音频内核：Symphonia 无损解码 + CPAL/WASAPI + AutoMix 智能转场 / DSP 音效",
                "歌词与识别：Rust LRC/YRC 逐字引擎 + 听歌识曲 (AFP) + 本地 Qwen3-ASR 播客字幕",
                "完整业务：发现、日推、私人 FM、歌手、播客、云盘上传、评论、离线下载、迷你窗",
                "系统集成：SMTC/MPRIS2、任务栏缩略图与进度、托盘、热键、Discord RPC、自动化",
                "数据目录：100% 纯 Rust 独立实现与隔离配置，不依赖 Go/MyGo，不改动原版数据",
            ];
            for (i, line) in lines.into_iter().enumerate() {
                c.label_color(
                    line,
                    cx + 16.0,
                    info_r.top + 28.0 + i as f32 * 36.0,
                    12.5,
                    400,
                    pal.text,
                )?;
            }
        }
    }
    c.pop();
    m.hits.clip_since(first, body_r);
    if max_scroll > 4.0 {
        let track_h = viewport_h - 8.0;
        let total_h = viewport_h + max_scroll;
        let thumb_h = ((viewport_h / total_h) * track_h).clamp(32.0, track_h);
        let frac = (m.modal_scroll_y / max_scroll).clamp(0.0, 1.0);
        let thumb_y = viewport_top + 4.0 + (track_h - thumb_h) * frac;
        c.pane_color(
            rect(cx + cw + 8.0, thumb_y, 4.0, thumb_h),
            2.0,
            pal.faint.with_alpha(0.45),
        );
    }
    Ok(())
}

fn draw_effects_modal(c: &mut Canvas, m: &mut Model, pal: Palette) -> Result<()> {
    let mw = (c.width - 80.0).clamp(640.0, 790.0);
    let mh = (c.height - 64.0).clamp(510.0, 566.0);
    let x = (c.width - mw) * 0.5;
    let y = (c.height - mh) * 0.5;
    let box_r = rect(x, y, mw, mh);
    c.shadow(box_r, CORNER_XL, 18, 18.0, 0.42);
    c.pane_color(box_r, CORNER_XL, pal.modal_bg);
    c.pane_outline(box_r, CORNER_XL, pal.hairline, 1.0);
    m.hits.push(box_r, Action::ModalBody);

    c.label_color(
        "音效与 10 段均衡器",
        x + 24.0,
        y + 30.0,
        19.0,
        700,
        pal.text,
    )?;
    draw_switch(
        c,
        m,
        pal,
        x + mw - 104.0,
        y + 18.0,
        m.settings.effects.enabled,
        Action::ToggleEffects,
    );
    let close_r = rect(x + mw - 44.0, y + 16.0, 28.0, 28.0);
    m.hits.push(close_r, Action::CloseModal);
    c.label_color(
        "×",
        close_r.left + 9.0,
        close_r.top + 14.0,
        16.0,
        600,
        pal.muted,
    )?;

    // Left: 9 Presets
    let px = x + 24.0;
    let pw = 172.0;
    for (i, p) in EFFECT_PRESETS.iter().enumerate() {
        let pr = rect(px, y + 60.0 + i as f32 * 48.0, pw, 43.0);
        let action = Action::ApplyPreset(i);
        m.hits.push(pr, action);
        let chosen = m.settings.effects.preset == p.id;
        if chosen {
            c.pane_color(pr, CORNER_SM, pal.accent.with_alpha(0.18));
        } else if is_active(m, action) {
            c.pane_color(pr, CORNER_SM, pal.hover);
        }
        c.label_color(
            p.label,
            pr.left + 12.0,
            pr.top + 14.0,
            13.5,
            600,
            if chosen { pal.accent } else { pal.text },
        )?;
        c.label_color(p.desc, pr.left + 12.0, pr.top + 31.0, 10.5, 400, pal.muted)?;
    }

    // Right: 10-band vertical EQ sliders
    let rx = px + pw + 24.0;
    let rw = mw - pw - 72.0;
    let eq_r = rect(rx, y + 62.0, rw, 178.0);
    c.pane_color(eq_r, CORNER_MD, pal.card);
    c.pane_outline(eq_r, CORNER_MD, pal.hairline, 1.0);
    let mid_y = eq_r.top + 82.0;
    c.stroke_colored(
        (eq_r.left + 14.0, mid_y),
        (eq_r.right - 14.0, mid_y),
        1.0,
        pal.hairline.rgb,
        0.25,
    );

    let step_x = (rw - 28.0) / 10.0;
    for (i, &hz) in BANDS.iter().enumerate() {
        let bx = eq_r.left + 14.0 + i as f32 * step_x + step_x * 0.5;
        let track = rect(bx - 12.0, eq_r.top + 18.0, 24.0, 128.0);
        m.hits.push(track, Action::Slider(SliderKind::EqBand(i)));
        c.pane_color(rect(bx - 2.5, track.top, 5.0, 128.0), 2.5, pal.hairline);
        let db = m.settings.effects.bands[i] as f32;
        let norm = ((db + 12.0) / 24.0).clamp(0.0, 1.0);
        let ky = track.bottom - norm * 128.0;
        let fill_top = ky.min(mid_y);
        let fill_h = (ky - mid_y).abs().max(2.0);
        c.pane_color(rect(bx - 2.5, fill_top, 5.0, fill_h), 2.5, pal.accent);
        c.pane_color(rect(bx - 6.0, ky - 6.0, 12.0, 12.0), 6.0, pal.accent);
        let lbl = if hz >= 1000.0 {
            format!("{}k", (hz / 1000.0) as u32)
        } else {
            format!("{}", hz as u32)
        };
        let lt = c.layout_weight(&lbl, 10.5, 500, 48.0)?;
        c.text_colored(
            &lt,
            bx - lt.width * 0.5,
            eq_r.bottom - 14.0,
            pal.muted.rgb,
            pal.muted.alpha,
        );
    }

    // Sliders: Bass & Treble are bipolar (-1..+1 centered); Vocal/Width/Loudness are 0..1
    let sy = eq_r.bottom + 20.0;
    let sliders = [
        (
            "低音",
            ((m.settings.effects.bass + 1.0) * 0.5) as f32,
            true,
            SliderKind::FxBass,
        ),
        (
            "高音",
            ((m.settings.effects.treble + 1.0) * 0.5) as f32,
            true,
            SliderKind::FxTreble,
        ),
        (
            "人声",
            m.settings.effects.vocal as f32,
            false,
            SliderKind::FxVocal,
        ),
        (
            "声场",
            m.settings.effects.width as f32,
            false,
            SliderKind::FxWidth,
        ),
        (
            "响度",
            m.settings.effects.loudness as f32,
            false,
            SliderKind::FxLoudness,
        ),
    ];
    for (i, (name, val, bipolar, kind)) in sliders.into_iter().enumerate() {
        let row_y = sy + i as f32 * 32.0;
        c.label_color(name, rx, row_y + 10.0, 12.5, 500, pal.text)?;
        let sr = rect(rx + 46.0, row_y, rw - 54.0, 20.0);
        let sw = sr.right - sr.left;
        m.hits.push(sr, Action::Slider(kind));
        c.pane_color(rect(sr.left, row_y + 8.0, sw, 4.0), 2.0, pal.hairline);
        let v = val.clamp(0.0, 1.0);
        let kx = sr.left + sw * v;
        if bipolar {
            let mid = sr.left + sw * 0.5;
            c.pane_color(
                rect(mid.min(kx), row_y + 8.0, (kx - mid).abs(), 4.0),
                2.0,
                pal.accent,
            );
        } else {
            c.pane_color(rect(sr.left, row_y + 8.0, sw * v, 4.0), 2.0, pal.accent);
        }
        c.pane_color(rect(kx - 5.5, row_y + 4.5, 11.0, 11.0), 5.5, pal.accent);
    }

    // Room & Spatial selectors
    let room_y = sy + 174.0;
    c.label_color("混响房间", rx, room_y + 14.0, 12.5, 600, pal.muted)?;
    let mut bx = rx + 68.0;
    for (i, room) in ROOM_DEFS.iter().enumerate() {
        let active = m.settings.effects.room == room.id;
        let t = c.layout_weight(room.label, 12.0, 600, 80.0)?;
        let bw = t.width + 18.0;
        let br = rect(bx, room_y, bw, 28.0);
        m.hits.push(br, Action::SetRoom(i));
        c.pane_color(
            br,
            14.0,
            if active {
                pal.accent.with_alpha(0.22)
            } else {
                pal.card
            },
        );
        c.text_colored(
            &t,
            br.left + 9.0,
            br.top + 14.0,
            if active { pal.accent.rgb } else { pal.text.rgb },
            0.94,
        );
        bx += bw + 6.0;
    }

    let sp_y = room_y + 38.0;
    c.label_color("环绕声场", rx, sp_y + 14.0, 12.5, 600, pal.muted)?;
    let spatials = [
        (0u8, "关闭", ""),
        (1u8, "8D 环绕", "8d"),
        (2u8, "360° 环绕", "360"),
    ];
    let mut sx = rx + 68.0;
    for (mode, label, id) in spatials {
        let active = m.settings.effects.spatial == id;
        let t = c.layout_weight(label, 12.0, 600, 100.0)?;
        let bw = t.width + 20.0;
        let br = rect(sx, sp_y, bw, 28.0);
        m.hits.push(br, Action::SetSpatial(mode));
        c.pane_color(
            br,
            14.0,
            if active {
                pal.accent.with_alpha(0.22)
            } else {
                pal.card
            },
        );
        c.text_colored(
            &t,
            br.left + 10.0,
            br.top + 14.0,
            if active { pal.accent.rgb } else { pal.text.rgb },
            0.94,
        );
        sx += bw + 8.0;
    }
    Ok(())
}

fn draw_login_modal(c: &mut Canvas, m: &mut Model, pal: Palette) -> Result<()> {
    let mw = 360.0;
    let mh = 420.0;
    let x = (c.width - mw) * 0.5;
    let y = (c.height - mh) * 0.5;
    let box_r = rect(x, y, mw, mh);
    c.shadow(box_r, CORNER_XL, 18, 18.0, 0.42);
    c.pane_color(box_r, CORNER_XL, pal.modal_bg);
    c.pane_outline(box_r, CORNER_XL, pal.hairline, 1.0);
    m.hits.push(box_r, Action::ModalBody);

    let close_r = rect(x + mw - 42.0, y + 14.0, 28.0, 28.0);
    m.hits.push(close_r, Action::CloseModal);
    c.label_color(
        "×",
        close_r.left + 9.0,
        close_r.top + 14.0,
        16.0,
        600,
        pal.muted,
    )?;

    if let Some(prof) = m.profile.clone() {
        let t = c.layout_weight(&prof.nickname, 22.0, 700, 300.0)?;
        c.text_colored(&t, x + (mw - t.width) * 0.5, y + 110.0, pal.text.rgb, 1.0);
        let sub = format!("网易云音乐 UID: {}", prof.user_id);
        let st = c.layout_weight(&sub, 13.0, 400, 300.0)?;
        c.text_colored(
            &st,
            x + (mw - st.width) * 0.5,
            y + 146.0,
            pal.muted.rgb,
            pal.muted.alpha,
        );

        let out_r = rect(x + 90.0, y + 290.0, 180.0, 38.0);
        m.hits.push(out_r, Action::Logout);
        c.pane(out_r, 19.0, DANGER, 0.92);
        let lt = c.layout_weight("退出登录", 14.0, 600, 160.0)?;
        c.text(
            &lt,
            out_r.left + (180.0 - lt.width) * 0.5,
            out_r.top + 19.0,
            1.0,
        );
    } else {
        let title = c.layout_weight("扫码登录网易云音乐", 19.0, 700, 300.0)?;
        c.text_colored(
            &title,
            x + (mw - title.width) * 0.5,
            y + 48.0,
            pal.text.rgb,
            1.0,
        );

        let qr_r = rect(x + (mw - 208.0) * 0.5, y + 86.0, 208.0, 208.0);
        if let Some((side, bits)) = &m.qr_matrix {
            c.draw_qr(qr_r, *side, bits);
        } else {
            c.pane_color(qr_r, CORNER_MD, pal.card);
            let wait = c.layout_weight("加载二维码…", 13.0, 500, 180.0)?;
            c.text_colored(
                &wait,
                qr_r.left + (208.0 - wait.width) * 0.5,
                qr_r.top + 104.0,
                pal.muted.rgb,
                pal.muted.alpha,
            );
        }

        let st = c.layout_weight(&m.qr_status, 13.0, 500, 320.0)?;
        c.text_colored(
            &st,
            x + (mw - st.width) * 0.5,
            y + 324.0,
            pal.muted.rgb,
            pal.muted.alpha,
        );

        let ref_r = rect(x + 110.0, y + 354.0, 140.0, 34.0);
        m.hits.push(ref_r, Action::RefreshQr);
        c.pane_color(ref_r, 17.0, pal.accent);
        let rt = c.layout_weight("刷新二维码", 13.5, 600, 120.0)?;
        c.text(
            &rt,
            ref_r.left + (140.0 - rt.width) * 0.5,
            ref_r.top + 17.0,
            1.0,
        );
    }
    Ok(())
}

fn draw_queue_drawer(c: &mut Canvas, m: &mut Model, pal: Palette) -> Result<()> {
    let dw = 360.0f32.min(c.width - 40.0);
    let dr = rect(c.width - dw - 16.0, 16.0, dw, c.height - 32.0);
    c.shadow(dr, CORNER_LG, 16, 12.0, 0.38);
    c.pane_color(dr, CORNER_LG, pal.modal_bg);
    c.pane_outline(dr, CORNER_LG, pal.hairline, 1.0);
    m.hits.push(dr, Action::ModalBody);

    c.label_color(
        &format!("播放队列（{}）", m.queue.order().len()),
        dr.left + 20.0,
        dr.top + 28.0,
        17.0,
        700,
        pal.text,
    )?;
    let clr = rect(dr.right - 74.0, dr.top + 14.0, 56.0, 28.0);
    m.hits.push(clr, Action::ClearQueue);
    c.label_color(
        "清空",
        clr.left + 12.0,
        clr.top + 14.0,
        13.0,
        600,
        pal.muted,
    )?;

    let list_top = dr.top + 56.0;
    let list_h = (dr.bottom - list_top - 12.0).max(60.0);
    let clip = rect(dr.left + 8.0, list_top, dw - 16.0, list_h);
    c.clip(clip);
    let first = m.hits.zones.len();
    m.modal_scroll_y = m
        .modal_scroll_y
        .clamp(0., (m.queue.order().len() as f32 * 52. - list_h).max(0.));
    let start = (m.modal_scroll_y / 52.).floor() as usize;
    for (i, tr) in m.queue.items().enumerate().skip(start) {
        let ry = list_top + i as f32 * 52.0 - m.modal_scroll_y;
        if ry + 52.0 < list_top {
            continue;
        }
        if ry > dr.bottom {
            break;
        }
        let rr = rect(dr.left + 10.0, ry, dw - 20.0, 48.0);
        let action = Action::PlayQueueIndex(i);
        m.hits.push(rr, action);
        let active = Some(i) == m.queue.cursor();
        if active {
            c.pane_color(rr, CORNER_SM, pal.accent.with_alpha(0.14));
        } else if is_active(m, action) {
            c.pane_color(rr, CORNER_SM, pal.hover);
        }
        c.label_color(
            &tr.title,
            rr.left + 12.0,
            ry + 16.0,
            13.5,
            600,
            if active { pal.accent } else { pal.text },
        )?;
        c.label_color(&tr.artist, rr.left + 12.0, ry + 34.0, 11.5, 400, pal.muted)?;
    }
    c.pop();
    m.hits.clip_since(first, clip);
    Ok(())
}

/// Right slide-over Comments Drawer showing Hot & Latest comments with like toggles.
fn draw_comments_drawer(c: &mut Canvas, m: &mut Model, pal: Palette) -> Result<()> {
    let dw = 420.0f32.min(c.width - 40.0);
    let dr = rect(c.width - dw - 16.0, 16.0, dw, c.height - 32.0);
    c.shadow(dr, CORNER_LG, 16, 12.0, 0.38);
    c.pane_color(dr, CORNER_LG, pal.modal_bg);
    c.pane_outline(dr, CORNER_LG, pal.hairline, 1.0);
    m.hits.push(dr, Action::ModalBody);

    let total = m.comments.as_ref().map(|p| p.total).unwrap_or(0);
    let heading = if total > 0 {
        format!("歌曲评论（{total}）")
    } else {
        "歌曲评论".into()
    };
    c.label_color(&heading, dr.left + 20.0, dr.top + 28.0, 17.0, 700, pal.text)?;
    let close_r = rect(dr.right - 40.0, dr.top + 14.0, 28.0, 28.0);
    m.hits.push(close_r, Action::CloseModal);
    if is_active(m, Action::CloseModal) {
        c.pane_color(close_r, 14.0, pal.hover);
    }
    c.label_color(
        "×",
        close_r.left + 9.0,
        close_r.top + 14.0,
        16.0,
        600,
        pal.muted,
    )?;

    let list_top = dr.top + 56.0;
    let list_h = (dr.bottom - list_top - 14.0).max(80.0);
    let clip = rect(dr.left + 12., list_top, dw - 24., list_h);
    let first = m.hits.zones.len();
    c.clip(clip);

    if m.comments_loading && m.comments.is_none() {
        c.label_color(
            "正在加载评论…",
            dr.left + 20.0,
            list_top + 24.0,
            13.5,
            400,
            pal.muted,
        )?;
        c.pop();
        return Ok(());
    }
    let Some(page) = m.comments.clone() else {
        c.label_color(
            "当前歌曲暂无在线评论。",
            dr.left + 20.0,
            list_top + 24.0,
            13.5,
            400,
            pal.muted,
        )?;
        c.pop();
        return Ok(());
    };

    let card_x = dr.left + 14.0;
    let card_w = dw - 28.0;
    let mut height = if page.hot.is_empty() { 0. } else { 36. };
    if !page.latest.is_empty() {
        height += 28.;
    }
    for item in page.hot.iter().chain(&page.latest) {
        let body = c.layout_weight(&item.content, 13., 400, (card_w - 28.).max(120.))?;
        height += (body.height + 58.).max(74.) + 10.;
    }
    m.modal_scroll_y = m.modal_scroll_y.clamp(0., (height - list_h).max(0.));
    let mut y = list_top - m.modal_scroll_y;

    if !page.hot.is_empty() {
        c.label_color("精彩评论", card_x + 4.0, y + 12.0, 13.0, 700, pal.accent)?;
        y += 28.0;
        for cm in &page.hot {
            y += draw_comment_card(c, m, pal, card_x, y, card_w, cm, list_top, dr.bottom)? + 10.0;
        }
        y += 8.0;
    }

    if !page.latest.is_empty() {
        c.label_color("最新评论", card_x + 4.0, y + 12.0, 13.0, 700, pal.muted)?;
        y += 28.0;
        for cm in &page.latest {
            y += draw_comment_card(c, m, pal, card_x, y, card_w, cm, list_top, dr.bottom)? + 10.0;
        }
    }

    c.pop();
    m.hits.clip_since(first, clip);
    Ok(())
}

#[allow(clippy::too_many_arguments)]
fn draw_comment_card(
    c: &mut Canvas,
    m: &mut Model,
    pal: Palette,
    x: f32,
    y: f32,
    w: f32,
    cm: &Comment,
    clip_top: f32,
    clip_bottom: f32,
) -> Result<f32> {
    let text_w = (w - 28.0).max(120.0);
    let body = c.layout_weight(&cm.content, 13.0, 400, text_w)?;
    let card_h = (body.height + 58.0).max(74.0);
    if y + card_h < clip_top || y > clip_bottom {
        return Ok(card_h);
    }

    let r = rect(x, y, w, card_h);
    c.pane_color(r, CORNER_MD, pal.card);
    c.pane_outline(r, CORNER_MD, pal.hairline, 1.0);

    // Header: nickname + IP/time
    let name = if cm.user.nickname.is_empty() {
        "网易云听众"
    } else {
        cm.user.nickname.as_str()
    };
    c.label_color(name, x + 14.0, y + 18.0, 12.5, 600, pal.text)?;
    let meta = if !cm.ip_location.location.is_empty() && !cm.time_str.is_empty() {
        format!("{} · {}", cm.time_str, cm.ip_location.location)
    } else if !cm.time_str.is_empty() {
        cm.time_str.clone()
    } else {
        cm.ip_location.location.clone()
    };
    if !meta.is_empty() {
        let mt = c.layout_weight(&meta, 11.0, 400, 180.0)?;
        c.text_colored(
            &mt,
            r.right - 14.0 - mt.width,
            y + 18.0,
            pal.faint.rgb,
            pal.faint.alpha,
        );
    }

    // Wrapped comment content
    c.text_colored(
        &body,
        x + 14.0,
        y + 32.0 + body.height * 0.5,
        pal.text.rgb,
        0.92,
    );

    // Bottom right Like toggle
    let like_lbl = format!("{} {}", if cm.liked { "♥" } else { "♡" }, cm.liked_count);
    let lt = c.layout_weight(&like_lbl, 11.5, 600, 96.0)?;
    let lw = lt.width + 14.0;
    let lr = rect(r.right - 10.0 - lw, r.bottom - 24.0, lw, 20.0);
    let action = Action::LikeComment(cm.id, !cm.liked);
    m.hits.push(lr, action);
    if is_active(m, action) {
        c.pane_color(lr, 10.0, pal.hover);
    }
    c.text_colored(
        &lt,
        lr.left + 7.0,
        lr.top + 10.0,
        if cm.liked {
            pal.accent.rgb
        } else {
            pal.muted.rgb
        },
        0.94,
    );
    Ok(card_h)
}

/// Song Recognition (听歌识曲) modal with system-loopback / microphone switcher,
/// live acoustic level rings, and clickable matched tracks with offset seek.
fn draw_recognize_modal(c: &mut Canvas, m: &mut Model, pal: Palette) -> Result<()> {
    let mw = 460.0f32.min(c.width - 48.0);
    let mh = 492.0f32.min(c.height - 64.0);
    let x = (c.width - mw) * 0.5;
    let y = (c.height - mh) * 0.5;
    let box_r = rect(x, y, mw, mh);
    c.shadow(box_r, CORNER_XL, 18, 18.0, 0.42);
    c.pane_color(box_r, CORNER_XL, pal.modal_bg);
    c.pane_outline(box_r, CORNER_XL, pal.hairline, 1.0);
    m.hits.push(box_r, Action::ModalBody);

    c.label_color("听歌识曲", x + 24.0, y + 30.0, 19.0, 700, pal.text)?;
    let close_r = rect(x + mw - 44.0, y + 16.0, 28.0, 28.0);
    m.hits.push(close_r, Action::CloseModal);
    if is_active(m, Action::CloseModal) {
        c.pane_color(close_r, 14.0, pal.hover);
    }
    c.label_color(
        "×",
        close_r.left + 9.0,
        close_r.top + 14.0,
        16.0,
        600,
        pal.muted,
    )?;

    // Source segmented control: 系统音频 / 麦克风
    let seg_w = 186.0;
    let sx = x + (mw - seg_w) * 0.5;
    let sy = y + 58.0;
    c.pane_color(rect(sx, sy, seg_w, 30.0), 15.0, pal.surface);
    for (i, (mic, lbl)) in [(false, "系统音频"), (true, "麦克风")]
        .into_iter()
        .enumerate()
    {
        let ir = rect(sx + 3.0 + i as f32 * 90.0, sy + 3.0, 90.0, 24.0);
        let action = Action::SetRecognizeMic(mic);
        m.hits.push(ir, action);
        let chosen = m.recognize_mic == mic;
        if chosen {
            c.pane_color(ir, 12.0, pal.accent);
        } else if is_active(m, action) {
            c.pane_color(ir, 12.0, pal.hover);
        }
        let t = c.layout_weight(lbl, 12.0, 600, 90.0)?;
        c.text_colored(
            &t,
            ir.left + (90.0 - t.width) * 0.5,
            ir.top + 12.0,
            if chosen { WHITE } else { pal.text.rgb },
            0.94,
        );
    }

    // Center acoustic listening orb (max ring radius 70px keeps >= 14px clearance)
    let cx = x + mw * 0.5;
    let cy = y + 172.0;
    let level = if m.recognize_active {
        m.recognize_level.clamp(0.05, 1.0)
    } else {
        0.0
    };
    if m.recognize_active {
        for (idx, ring) in [44.0 + level * 12.0, 54.0 + level * 16.0]
            .into_iter()
            .enumerate()
        {
            c.pane_outline(
                rect(cx - ring, cy - ring, ring * 2.0, ring * 2.0),
                ring,
                pal.accent.with_alpha(if idx == 0 { 0.34 } else { 0.18 }),
                2.0,
            );
        }
    }
    let btn_r = rect(cx - 36.0, cy - 36.0, 72.0, 72.0);
    let toggle_action = if m.recognize_active {
        Action::StopRecognize
    } else {
        Action::StartRecognize
    };
    m.hits.push(btn_r, toggle_action);
    c.pane_color(
        btn_r,
        36.0,
        if m.recognize_active {
            pal.accent
        } else if is_active(m, toggle_action) {
            pal.accent.with_alpha(0.90)
        } else {
            pal.card
        },
    );
    if !m.recognize_active {
        c.pane_outline(btn_r, 36.0, pal.accent.with_alpha(0.6), 1.5);
    }
    let orb_lbl = if m.recognize_active {
        "停止"
    } else {
        "识曲"
    };
    let ot = c.layout_weight(orb_lbl, 15.0, 700, 72.0)?;
    c.text_colored(
        &ot,
        cx - ot.width * 0.5,
        cy,
        if m.recognize_active {
            WHITE
        } else {
            pal.accent.rgb
        },
        0.98,
    );

    let st = c.layout_weight(&m.recognize_status, 13.0, 500, mw - 48.0)?;
    c.text_colored(
        &st,
        cx - st.width * 0.5,
        y + 260.0,
        pal.muted.rgb,
        pal.muted.alpha,
    );

    // Matched songs list (up to 3 candidates)
    let list_y = y + 286.0;
    let results = m.recognize_results.clone();
    if !results.is_empty() {
        for (i, rec) in results.iter().take(3).enumerate() {
            let ry = list_y + i as f32 * 62.0;
            let rr = rect(x + 22.0, ry, mw - 44.0, 54.0);
            let action = Action::PlayRecognized(i);
            m.hits.push(rr, action);
            c.pane_color(
                rr,
                CORNER_MD,
                if is_active(m, action) {
                    pal.hover
                } else {
                    pal.card
                },
            );
            c.pane_outline(rr, CORNER_MD, pal.hairline, 1.0);
            c.clip(rect(rr.left + 14.0, rr.top, mw - 140.0, 54.0));
            c.label_color(
                &rec.track.name,
                rr.left + 14.0,
                ry + 19.0,
                14.0,
                600,
                pal.text,
            )?;
            c.label_color(
                &format!("{}  ·  {}", rec.track.artist_names(), rec.track.album.name),
                rr.left + 14.0,
                ry + 38.0,
                12.0,
                400,
                pal.muted,
            )?;
            c.pop();
            let cta = rec
                .start
                .map(|d| format!("▶ {}", crate::view::format_clock(d)))
                .unwrap_or_else(|| "▶ 播放".into());
            let ct = c.layout_weight(&cta, 12.0, 600, 88.0)?;
            c.text_colored(
                &ct,
                rr.right - 14.0 - ct.width,
                ry + 27.0,
                pal.accent.rgb,
                0.96,
            );
        }
    }
    Ok(())
}

fn draw_row_value(
    c: &mut Canvas,
    m: &mut Model,
    pal: Palette,
    r: Rect,
    label: &str,
    value: &str,
    action: Action,
) -> Result<()> {
    c.label_color(label, r.left + 16.0, r.top + 24.0, 14.0, 500, pal.text)?;
    let vl = format!("{value}  ⌄");
    let vt = c.layout_weight(&vl, 13.5, 600, 220.0)?;
    let bw = (vt.width + 18.0).max(76.0);
    let btn = rect(r.right - 12.0 - bw, r.top + 9.0, bw, 30.0);
    m.hits.push(btn, action);
    if is_active(m, action) {
        c.pane_color(btn, CORNER_SM, pal.hover);
    }
    c.text_colored(
        &vt,
        btn.right - vt.width - 8.0,
        btn.top + 15.0,
        pal.accent.rgb,
        1.0,
    );
    Ok(())
}

fn draw_row_divider(c: &Canvas, pal: Palette, x: f32, y: f32, w: f32) {
    c.stroke_colored(
        (x + 16.0, y),
        (x + w - 16.0, y),
        1.0,
        pal.hairline.rgb,
        pal.hairline.alpha,
    );
}

fn draw_row_switch(
    c: &mut Canvas,
    m: &mut Model,
    pal: Palette,
    r: Rect,
    label: &str,
    on: bool,
    action: Action,
) -> Result<()> {
    c.label_color(label, r.left + 16.0, r.top + 24.0, 14.0, 500, pal.text)?;
    draw_switch(c, m, pal, r.right - 56.0, r.top + 12.0, on, action);
    Ok(())
}

fn draw_switch(c: &Canvas, m: &mut Model, pal: Palette, x: f32, y: f32, on: bool, action: Action) {
    let r = rect(x, y, 42.0, 24.0);
    m.hits.push(r, action);
    c.pane_color(r, 12.0, if on { pal.accent } else { pal.faint });
    let kx = if on { x + 21.0 } else { x + 3.0 };
    c.pane(rect(kx, y + 3.0, 18.0, 18.0), 9.0, WHITE, 0.98);
}

fn draw_row_segmented(
    c: &mut Canvas,
    m: &mut Model,
    pal: Palette,
    r: Rect,
    label: &str,
    items: &[(&str, Action, bool)],
) -> Result<()> {
    c.label_color(label, r.left + 16.0, r.top + 24.0, 14.0, 500, pal.text)?;
    let seg_w = items.len() as f32 * 56.0 + 6.0;
    let sx = r.right - 16.0 - seg_w;
    let sy = r.top + 9.0;
    c.pane_color(rect(sx, sy, seg_w, 30.0), 15.0, pal.surface);
    for (i, &(text, action, chosen)) in items.iter().enumerate() {
        let ir = rect(sx + 3.0 + i as f32 * 56.0, sy + 3.0, 56.0, 24.0);
        m.hits.push(ir, action);
        if chosen {
            c.pane_color(ir, 12.0, pal.accent);
        } else if is_active(m, action) {
            c.pane_color(ir, 12.0, pal.hover);
        }
        let t = c.layout_weight(text, 12.0, 600, 56.0)?;
        c.text_colored(
            &t,
            ir.left + (56.0 - t.width) * 0.5,
            ir.top + 12.0,
            if chosen { WHITE } else { pal.text.rgb },
            if chosen { 1.0 } else { 0.8 },
        );
    }
    Ok(())
}
