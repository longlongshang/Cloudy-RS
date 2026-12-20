//! NetEase Cloud Music HTTP/EAPI client with session persistence and QR login.
use crate::{
    Result,
    eapi::{self, API_BASE, EAPI_DOMAIN, EAPI_UA, WEB_UA},
    types::*,
};
use cloudy_storage::{AppDirs, read_json, write_json_atomic};
use qrcode::{Color, QrCode};
use serde::{Deserialize, Serialize};
use serde_json::{Map, Value, json};
use std::{
    collections::HashMap,
    io::Read,
    sync::{Arc, Mutex},
    time::Duration,
};

#[derive(Clone, Debug, Default, Serialize, Deserialize)]
#[serde(default)]
struct SessionCookies {
    #[serde(skip)]
    transient: bool,
    music_u: String,
    csrf: String,
    nmtid: String,
}

#[derive(Clone)]
pub struct NeteaseClient {
    agent: ureq::Agent,
    dirs: AppDirs,
    device_id: String,
    cookies: Arc<Mutex<SessionCookies>>,
}

impl NeteaseClient {
    pub fn new(dirs: AppDirs) -> Self {
        let device_id = eapi::load_or_create_device_id(&dirs);
        let cookies = read_json::<SessionCookies>(&dirs.auth_path())
            .ok()
            .flatten()
            .unwrap_or_default();
        Self::with_session(dirs, device_id, cookies)
    }

    fn with_session(dirs: AppDirs, device_id: String, cookies: SessionCookies) -> Self {
        Self {
            agent: ureq::AgentBuilder::new()
                .timeout_connect(Duration::from_secs(10))
                .timeout_read(Duration::from_secs(20))
                .timeout_write(Duration::from_secs(20))
                .build(),
            dirs,
            device_id,
            cookies: Arc::new(Mutex::new(cookies)),
        }
    }

    /// QR polls must never persist credentials until their dialog accepts a confirmation.
    pub fn pending_login(&self) -> Self {
        Self::with_session(
            self.dirs.clone(),
            self.device_id.clone(),
            SessionCookies {
                transient: true,
                ..Default::default()
            },
        )
    }

    pub fn accept_login(&mut self, pending: &Self) -> Result<()> {
        let mut next = pending.cookies.lock().unwrap().clone();
        if !next.transient || next.music_u.is_empty() {
            return Err("未获取登录状态，请重新扫码".into());
        }
        next.transient = false;
        {
            let mut old = self.cookies.lock().unwrap();
            write_json_atomic(&self.dirs.auth_path(), &next)?;
            old.transient = true;
        }
        *self = Self::with_session(self.dirs.clone(), self.device_id.clone(), next);
        Ok(())
    }

    pub fn dirs(&self) -> &AppDirs {
        &self.dirs
    }

    pub fn has_session(&self) -> bool {
        !self
            .cookies
            .lock()
            .map(|c| c.music_u.is_empty())
            .unwrap_or(true)
    }

    pub fn save_session(&self) -> Result<()> {
        // Hold the generation lock through the write so a late refresh cannot undo logout.
        let snap = self.cookies.lock().unwrap();
        if snap.transient || snap.music_u.is_empty() {
            return Err("no session cookie".into());
        }
        write_json_atomic(&self.dirs.auth_path(), &*snap)
    }

    pub fn clear_session(&self) -> Result<()> {
        let mut c = self.cookies.lock().unwrap();
        if !c.transient
            && let Err(e) = std::fs::remove_file(self.dirs.auth_path())
            && e.kind() != std::io::ErrorKind::NotFound
        {
            return Err(e.into());
        }
        *c = SessionCookies {
            transient: true,
            ..Default::default()
        };
        Ok(())
    }

    /// Import a browser `Cookie` header or raw `MUSIC_U` token and verify with NetEase.
    pub fn import_cookie(&mut self, raw: &str) -> Result<Profile> {
        let mut parsed = parse_cookie_text(raw).ok_or("cookie holds no MUSIC_U")?;
        parsed.transient = true;
        let pending = Self::with_session(self.dirs.clone(), self.device_id.clone(), parsed);
        let profile = pending.account()?.ok_or("cookie holds no live session")?;
        self.accept_login(&pending)?;
        Ok(profile)
    }

    fn cookie_header_web(&self) -> String {
        let c = self.cookies.lock().unwrap();
        let mut parts = Vec::new();
        if !c.music_u.is_empty() {
            parts.push(format!("MUSIC_U={}", c.music_u));
        }
        if !c.csrf.is_empty() {
            parts.push(format!("__csrf={}", c.csrf));
        }
        if !c.nmtid.is_empty() {
            parts.push(format!("NMTID={}", c.nmtid));
        }
        parts.join("; ")
    }

    fn capture_set_cookies(&self, resp: &ureq::Response) {
        let mut c = self.cookies.lock().unwrap();
        let mut changed = false;
        for val in resp.all("set-cookie") {
            let first = val.split(';').next().unwrap_or_default().trim();
            if let Some((name, value)) = first.split_once('=') {
                match name.trim() {
                    "MUSIC_U" if !value.is_empty() => {
                        c.music_u = value.trim().to_owned();
                        changed = true;
                    }
                    "__csrf" if !value.is_empty() => {
                        c.csrf = value.trim().to_owned();
                        changed = true;
                    }
                    "NMTID" if !value.is_empty() => {
                        c.nmtid = value.trim().to_owned();
                    }
                    _ => {}
                }
            }
        }
        drop(c);
        if changed {
            let _ = self.save_session();
        }
    }

    fn web_get(&self, path: &str, query: &[(&str, String)]) -> Result<Value> {
        let mut url = format!("{API_BASE}{path}");
        if !query.is_empty() {
            url.push('?');
            for (i, (k, v)) in query.iter().enumerate() {
                if i > 0 {
                    url.push('&');
                }
                url.push_str(&eapi::percent_encode(k));
                url.push('=');
                url.push_str(&eapi::percent_encode(v));
            }
        }
        let mut req = self
            .agent
            .get(&url)
            .set("User-Agent", WEB_UA)
            .set("Referer", &format!("{API_BASE}/"));
        let cookie = self.cookie_header_web();
        if !cookie.is_empty() {
            req = req.set("Cookie", &cookie);
        }
        let resp = req.call()?;
        self.capture_set_cookies(&resp);
        let body = resp.into_string()?;
        let val: Value = serde_json::from_str(&body)?;
        let code = val.get("code").and_then(Value::as_i64).unwrap_or(200);
        if code != 200 {
            let msg = val
                .get("message")
                .or_else(|| val.get("msg"))
                .and_then(Value::as_str)
                .unwrap_or_default();
            return Err(format!("netease: {path}: code {code} {msg}").into());
        }
        Ok(val)
    }

    pub(crate) fn eapi_post(&self, path: &str, mut data: Map<String, Value>) -> Result<Value> {
        let (music_u, nmtid, csrf) = {
            let c = self.cookies.lock().unwrap();
            (c.music_u.clone(), c.nmtid.clone(), c.csrf.clone())
        };
        let header = eapi::build_header(
            &self.device_id,
            (!music_u.is_empty()).then_some(music_u.as_str()),
            (!nmtid.is_empty()).then_some(nmtid.as_str()),
            (!csrf.is_empty()).then_some(csrf.as_str()),
        );
        data.insert("header".into(), eapi::header_to_value(&header));
        data.insert("e_r".into(), Value::Bool(false));
        let params = eapi::encrypt(path, &Value::Object(data))?;
        let trimmed = path.strip_prefix("/api/").unwrap_or(path);
        let url = format!("{EAPI_DOMAIN}/eapi/{trimmed}");
        let body = format!("params={}", eapi::percent_encode(&params));
        let resp = self
            .agent
            .post(&url)
            .set("Cookie", &eapi::format_cookie_header(&header))
            .set("User-Agent", EAPI_UA)
            .set("Content-Type", "application/x-www-form-urlencoded")
            .send_string(&body)?;
        self.capture_set_cookies(&resp);
        let text = resp.into_string()?;
        Ok(serde_json::from_str(&text)?)
    }

    pub fn account(&self) -> Result<Option<Profile>> {
        let val = self.web_get("/api/nuser/account/get", &[])?;
        let Some(p) = val.get("profile") else {
            return Ok(None);
        };
        if p.is_null() {
            return Ok(None);
        }
        Ok(Some(serde_json::from_value(p.clone())?))
    }

    pub fn logout(&self) -> Result<()> {
        let cookie = self.cookie_header_web();
        self.clear_session()?;
        if !cookie.is_empty() {
            let agent = self.agent.clone();
            std::thread::spawn(move || {
                let _ = agent
                    .post(&format!("{API_BASE}/api/logout"))
                    .set("User-Agent", WEB_UA)
                    .set("Referer", &format!("{API_BASE}/"))
                    .set("Cookie", &cookie)
                    .call();
            });
        }
        Ok(())
    }

    pub fn qr_key(&self) -> Result<String> {
        let mut data = Map::new();
        data.insert("type".into(), json!(3));
        let val = self.eapi_post("/api/login/qrcode/unikey", data)?;
        let key = val
            .get("unikey")
            .and_then(Value::as_str)
            .unwrap_or_default()
            .to_owned();
        if key.is_empty() {
            let code = val.get("code").and_then(Value::as_i64).unwrap_or(0);
            return Err(format!("netease: no QR key (code {code})").into());
        }
        Ok(key)
    }

    pub fn qr_login_url(key: &str) -> String {
        format!("{API_BASE}/login?codekey={key}")
    }

    /// Encode a login QR code as `(side, dark_modules)` for direct canvas drawing.
    pub fn qr_matrix(key: &str) -> Result<(usize, Vec<bool>)> {
        let code = QrCode::new(Self::qr_login_url(key).as_bytes())?;
        let width = code.width();
        let bits = code
            .into_colors()
            .into_iter()
            .map(|c| c == Color::Dark)
            .collect();
        Ok((width, bits))
    }

    pub fn qr_check(&self, key: &str) -> Result<QrStatus> {
        let mut data = Map::new();
        data.insert("key".into(), json!(key));
        data.insert("type".into(), json!(3));
        let val = self.eapi_post("/api/login/qrcode/client/login", data)?;
        let code = val.get("code").and_then(Value::as_i64).unwrap_or(0) as i32;
        Ok(match code {
            800 => QrStatus::Expired,
            801 => QrStatus::Waiting,
            802 => QrStatus::Scanned {
                nickname: val
                    .get("nickname")
                    .and_then(Value::as_str)
                    .unwrap_or_default()
                    .to_owned(),
                avatar_url: val
                    .get("avatarUrl")
                    .and_then(Value::as_str)
                    .unwrap_or_default()
                    .to_owned(),
            },
            803 => QrStatus::Confirmed,
            other => QrStatus::Error(
                other,
                val.get("message")
                    .and_then(Value::as_str)
                    .unwrap_or_default()
                    .to_owned(),
            ),
        })
    }

    pub fn featured_playlists(&self, limit: usize) -> Result<Vec<Playlist>> {
        let val = self.web_get(
            "/api/personalized/playlist",
            &[("limit", limit.to_string())],
        )?;
        let list = val
            .get("result")
            .cloned()
            .unwrap_or_else(|| Value::Array(vec![]));
        Ok(serde_json::from_value(list)?)
    }

    pub fn charts(&self) -> Result<Vec<Playlist>> {
        let val = self.web_get("/api/toplist/detail", &[])?;
        let Some(items) = val.get("list").and_then(Value::as_array) else {
            return Ok(vec![]);
        };
        let mut out = Vec::with_capacity(items.len());
        for item in items {
            let mut pl: Playlist = serde_json::from_value(item.clone()).unwrap_or_default();
            pl.tracks.clear();
            if let Some(prev) = item.get("tracks") {
                pl.preview = serde_json::from_value(prev.clone()).unwrap_or_default();
            }
            out.push(pl);
        }
        Ok(out)
    }

    pub fn daily_songs(&self) -> Result<Vec<Track>> {
        let val = self.web_get("/api/v3/discovery/recommend/songs", &[])?;
        let songs_val = val
            .pointer("/data/dailySongs")
            .cloned()
            .unwrap_or_else(|| Value::Array(vec![]));
        let mut songs: Vec<Track> = serde_json::from_value(songs_val)?;
        self.attach_detail_privileges(&mut songs);
        Ok(songs)
    }

    pub fn user_playlists(&self, uid: i64) -> Result<(Vec<Playlist>, Vec<Playlist>)> {
        let val = self.web_get(
            "/api/user/playlist",
            &[
                ("uid", uid.to_string()),
                ("limit", "200".into()),
                ("offset", "0".into()),
            ],
        )?;
        let all: Vec<Playlist> = serde_json::from_value(
            val.get("playlist")
                .cloned()
                .unwrap_or_else(|| Value::Array(vec![])),
        )?;
        let mut made = Vec::new();
        let mut saved = Vec::new();
        for p in all {
            if p.subscribed {
                saved.push(p);
            } else {
                made.push(p);
            }
        }
        Ok((made, saved))
    }

    pub fn playlist_detail(&self, id: i64) -> Result<Playlist> {
        let val = self.web_get(
            "/api/v6/playlist/detail",
            &[("id", id.to_string()), ("n", "1000".into())],
        )?;
        let mut pl: Playlist = serde_json::from_value(
            val.get("playlist")
                .cloned()
                .ok_or("missing playlist field")?,
        )?;
        let privs: Vec<Privilege> = serde_json::from_value(
            val.get("privileges")
                .cloned()
                .unwrap_or_else(|| Value::Array(vec![])),
        )
        .unwrap_or_default();
        apply_privileges(&mut pl.tracks, &privs);
        let mut ids: Vec<i64> = pl.tracks.iter().map(|t| t.id).collect();
        if pl.tracks.len() < pl.track_ids.len() {
            for r in pl.track_ids.iter().skip(pl.tracks.len()).take(500) {
                ids.push(r.id);
            }
        }
        if let Ok(details) = self.song_details(&ids) {
            let det_privs: Vec<Privilege> =
                details.iter().filter_map(|t| t.privilege.clone()).collect();
            apply_privileges(&mut pl.tracks, &det_privs);
            let mut existing: std::collections::HashSet<i64> =
                pl.tracks.iter().map(|t| t.id).collect();
            for d in details {
                if existing.insert(d.id) {
                    pl.tracks.push(d);
                }
            }
        }
        Ok(pl)
    }

    pub fn album_detail(&self, id: i64) -> Result<AlbumProfile> {
        let val = self.web_get(&format!("/api/v1/album/{id}"), &[])?;
        let mut album: AlbumProfile =
            serde_json::from_value(val.get("album").cloned().ok_or("missing album field")?)?;
        let mut songs: Vec<Track> = serde_json::from_value(
            val.get("songs")
                .cloned()
                .unwrap_or_else(|| Value::Array(vec![])),
        )?;
        self.attach_detail_privileges(&mut songs);
        album.songs = songs;
        Ok(album)
    }

    pub fn song_details(&self, ids: &[i64]) -> Result<Vec<Track>> {
        if ids.is_empty() {
            return Ok(vec![]);
        }
        let mut out = Vec::with_capacity(ids.len());
        for chunk in ids.chunks(200) {
            let c_arr: Vec<Value> = chunk.iter().map(|&id| json!({"id": id})).collect();
            let mut data = Map::new();
            data.insert("c".into(), Value::String(serde_json::to_string(&c_arr)?));
            if let Ok(val) = self.eapi_post("/api/v3/song/detail", data) {
                let mut songs: Vec<Track> = serde_json::from_value(
                    val.get("songs")
                        .cloned()
                        .unwrap_or_else(|| Value::Array(vec![])),
                )
                .unwrap_or_default();
                let privs: Vec<Privilege> = serde_json::from_value(
                    val.get("privileges")
                        .cloned()
                        .unwrap_or_else(|| Value::Array(vec![])),
                )
                .unwrap_or_default();
                apply_privileges(&mut songs, &privs);
                out.extend(songs);
            }
        }
        Ok(out)
    }

    fn attach_detail_privileges(&self, songs: &mut [Track]) {
        let ids: Vec<i64> = songs.iter().map(|t| t.id).collect();
        if let Ok(details) = self.song_details(&ids) {
            let privs: Vec<Privilege> = details.into_iter().filter_map(|t| t.privilege).collect();
            apply_privileges(songs, &privs);
        }
    }

    pub fn search_page(
        &self,
        query: &str,
        kind: SearchType,
        limit: usize,
        offset: usize,
    ) -> Result<SearchResult> {
        let val = self.web_get(
            "/api/cloudsearch/pc",
            &[
                ("s", query.to_owned()),
                ("type", (kind as u32).to_string()),
                ("limit", limit.to_string()),
                ("offset", offset.to_string()),
                ("total", "true".into()),
            ],
        )?;
        let Some(r) = val.get("result") else {
            return Ok(SearchResult::default());
        };
        let mut songs: Vec<Track> = r
            .get("songs")
            .and_then(|v| serde_json::from_value(v.clone()).ok())
            .unwrap_or_default();
        if !songs.is_empty() {
            self.attach_detail_privileges(&mut songs);
        }
        let albums: Vec<AlbumProfile> = r
            .get("albums")
            .and_then(|v| serde_json::from_value(v.clone()).ok())
            .unwrap_or_default();
        let artists: Vec<ArtistProfile> = r
            .get("artists")
            .and_then(|v| serde_json::from_value(v.clone()).ok())
            .unwrap_or_default();
        let playlists: Vec<Playlist> = r
            .get("playlists")
            .and_then(|v| serde_json::from_value(v.clone()).ok())
            .unwrap_or_default();
        let podcasts: Vec<Podcast> = r
            .get("djRadios")
            .and_then(|v| serde_json::from_value(v.clone()).ok())
            .unwrap_or_default();
        let total = [
            "songCount",
            "albumCount",
            "playlistCount",
            "artistCount",
            "djRadiosCount",
        ]
        .iter()
        .filter_map(|k| r.get(*k).and_then(Value::as_u64))
        .sum::<u64>() as usize;
        Ok(SearchResult {
            songs,
            albums,
            artists,
            playlists,
            podcasts,
            total,
        })
    }

    pub fn search_suggest(&self, query: &str) -> Result<SearchSuggestions> {
        let val = self.web_get("/api/search/suggest/web", &[("s", query.to_owned())])?;
        let Some(r) = val.get("result") else {
            return Ok(SearchSuggestions::default());
        };
        let names = |key: &str| -> Vec<String> {
            r.get(key)
                .and_then(Value::as_array)
                .map(|arr| {
                    arr.iter()
                        .filter_map(|item| item.get("name").and_then(Value::as_str))
                        .map(str::to_owned)
                        .collect()
                })
                .unwrap_or_default()
        };
        Ok(SearchSuggestions {
            songs: names("songs"),
            artists: names("artists"),
            playlists: names("playlists"),
        })
    }

    pub fn artist_detail(&self, id: i64) -> Result<ArtistProfile> {
        let val = self.web_get(&format!("/api/v1/artist/{id}"), &[])?;
        let mut ar: ArtistProfile =
            serde_json::from_value(val.get("artist").cloned().ok_or("missing artist field")?)?;
        let mut songs: Vec<Track> = serde_json::from_value(
            val.get("hotSongs")
                .cloned()
                .unwrap_or_else(|| Value::Array(vec![])),
        )
        .unwrap_or_default();
        self.attach_detail_privileges(&mut songs);
        ar.songs = songs;
        if let Ok(albums) = self.artist_albums(id, 30, 0) {
            ar.albums = albums;
        }
        Ok(ar)
    }

    pub fn artist_albums(&self, id: i64, limit: usize, offset: usize) -> Result<Vec<AlbumProfile>> {
        let val = self.web_get(
            &format!("/api/artist/albums/{id}"),
            &[("limit", limit.to_string()), ("offset", offset.to_string())],
        )?;
        Ok(serde_json::from_value(
            val.get("hotAlbums")
                .cloned()
                .unwrap_or_else(|| Value::Array(vec![])),
        )
        .unwrap_or_default())
    }

    pub fn liked_ids(&self, uid: i64) -> Result<Vec<i64>> {
        let mut data = Map::new();
        data.insert("uid".into(), json!(uid.to_string()));
        let val = self.eapi_post("/api/song/like/get", data)?;
        let code = val.get("code").and_then(Value::as_i64).unwrap_or(0);
        if code != 200 {
            return Err(format!("liked_ids failed: code {code}").into());
        }
        Ok(serde_json::from_value(
            val.get("ids")
                .cloned()
                .unwrap_or_else(|| Value::Array(vec![])),
        )
        .unwrap_or_default())
    }

    /// Personal FM tracks (`mode`: `"DEFAULT"`, `"FAMILIAR"`, `"EXPLORE"`).
    pub fn personal_fm(&self, mode: &str) -> Result<Vec<Track>> {
        let mut data = Map::new();
        data.insert("mode".into(), json!(mode));
        data.insert("limit".into(), json!(5));
        let val = self.eapi_post("/api/v1/radio/get", data)?;
        let code = val.get("code").and_then(Value::as_i64).unwrap_or(0);
        if code != 200 {
            return Err(format!("personal_fm failed: code {code}").into());
        }
        let ids: Vec<i64> = val
            .get("data")
            .and_then(Value::as_array)
            .map(|a| {
                a.iter()
                    .filter_map(|x| x.get("id").and_then(Value::as_i64))
                    .collect()
            })
            .unwrap_or_default();
        self.song_details(&ids)
    }

    pub fn fm_trash(&self, id: i64) -> Result<()> {
        let mut data = Map::new();
        data.insert("songId".into(), json!(id.to_string()));
        data.insert("alg".into(), json!("RT"));
        data.insert("time".into(), json!("25"));
        let val = self.eapi_post("/api/radio/trash/add", data)?;
        let code = val.get("code").and_then(Value::as_i64).unwrap_or(0);
        if code != 200 {
            return Err(format!("fm_trash failed: code {code}").into());
        }
        Ok(())
    }

    pub fn heart_mode(&self, song_id: i64, playlist_id: i64) -> Result<Vec<Track>> {
        let mut data = Map::new();
        data.insert("songId".into(), json!(song_id.to_string()));
        data.insert("startMusicId".into(), json!(song_id.to_string()));
        data.insert("playlistId".into(), json!(playlist_id.to_string()));
        data.insert("type".into(), json!("fromPlayOne"));
        data.insert("count".into(), json!(1));
        let val = self.eapi_post("/api/playmode/intelligence/list", data)?;
        let mut tracks = Vec::new();
        if let Some(arr) = val.get("data").and_then(Value::as_array) {
            for item in arr {
                if let Some(si) = item.get("songInfo")
                    && let Ok(tr) = serde_json::from_value::<Track>(si.clone())
                {
                    tracks.push(tr);
                }
            }
        }
        self.attach_detail_privileges(&mut tracks);
        Ok(tracks)
    }

    pub fn thread_comments(
        &self,
        thread_id: &str,
        offset: usize,
        limit: usize,
    ) -> Result<CommentsPage> {
        let val = self.web_get(
            &format!("/api/v1/resource/comments/{thread_id}"),
            &[("limit", limit.to_string()), ("offset", offset.to_string())],
        )?;
        Ok(serde_json::from_value(val)?)
    }

    pub fn like_comment(&self, thread_id: &str, comment_id: i64, like: bool) -> Result<()> {
        let path = if like {
            "/api/v1/comment/like"
        } else {
            "/api/v1/comment/unlike"
        };
        let mut data = Map::new();
        data.insert("threadId".into(), json!(thread_id));
        data.insert("commentId".into(), json!(comment_id.to_string()));
        let val = self.eapi_post(path, data)?;
        let code = val.get("code").and_then(Value::as_i64).unwrap_or(0);
        if code != 200 {
            return Err(format!("like_comment failed: code {code}").into());
        }
        Ok(())
    }

    pub fn cloud_songs(&self) -> Result<CloudDrive> {
        let mut drive = CloudDrive::default();
        let mut offset = 0usize;
        loop {
            let val = self.web_get(
                "/api/v1/cloud/get",
                &[("limit", "200".into()), ("offset", offset.to_string())],
            )?;
            drive.used_bytes = val
                .get("size")
                .and_then(|v| {
                    v.as_i64()
                        .or_else(|| v.as_str().and_then(|s| s.parse().ok()))
                })
                .unwrap_or(drive.used_bytes);
            drive.max_bytes = val
                .get("maxSize")
                .and_then(|v| {
                    v.as_i64()
                        .or_else(|| v.as_str().and_then(|s| s.parse().ok()))
                })
                .unwrap_or(drive.max_bytes);
            let items = val
                .get("data")
                .and_then(Value::as_array)
                .cloned()
                .unwrap_or_default();
            let count = items.len();
            for item in items {
                let song_id = item.get("songId").and_then(Value::as_i64).unwrap_or(0);
                let mut tr: Track = item
                    .get("simpleSong")
                    .and_then(|v| serde_json::from_value(v.clone()).ok())
                    .unwrap_or_default();
                if tr.id == 0 {
                    tr.id = song_id;
                }
                if tr.name.is_empty() {
                    tr.name = item
                        .get("songName")
                        .or_else(|| item.get("fileName"))
                        .and_then(Value::as_str)
                        .unwrap_or_default()
                        .to_owned();
                }
                if tr.artists.is_empty()
                    && let Some(a) = item.get("artist").and_then(Value::as_str)
                    && !a.is_empty()
                {
                    tr.artists.push(Artist {
                        id: 0,
                        name: a.to_owned(),
                    });
                }
                if tr.album.name.is_empty()
                    && let Some(al) = item.get("album").and_then(Value::as_str)
                {
                    tr.album.name = al.to_owned();
                }
                let pl = tr.privilege.as_ref().map_or(320000, |p| p.pl.max(320000));
                tr.privilege = Some(Privilege {
                    id: tr.id,
                    st: 0,
                    pl,
                    cs: true,
                });
                let fid = if song_id > 0 { song_id } else { tr.id };
                drive.file_ids.insert(tr.id, fid);
                drive.songs.push(tr);
            }
            let has_more = val.get("hasMore").and_then(Value::as_bool).unwrap_or(false);
            if !has_more || count == 0 || offset >= 2000 {
                break;
            }
            offset += 200;
        }
        Ok(drive)
    }

    pub fn cloud_delete(&self, ids: &[i64]) -> Result<()> {
        if ids.is_empty() {
            return Ok(());
        }
        let list = ids.iter().map(i64::to_string).collect::<Vec<_>>().join(",");
        let mut data = Map::new();
        data.insert("songIds".into(), json!(format!("[{list}]")));
        let val = self.eapi_post("/api/cloud/del", data)?;
        let code = val.get("code").and_then(Value::as_i64).unwrap_or(0);
        if code != 200 {
            return Err(format!("cloud_delete failed: code {code}").into());
        }
        Ok(())
    }

    pub fn recommended_podcasts(&self) -> Result<Vec<Podcast>> {
        let val = self.web_get("/api/djradio/recommend/v1", &[])?;
        Ok(serde_json::from_value(
            val.get("djRadios")
                .cloned()
                .unwrap_or_else(|| Value::Array(vec![])),
        )
        .unwrap_or_default())
    }

    pub fn hot_podcasts(&self, limit: usize, offset: usize) -> Result<Vec<Podcast>> {
        let val = self.web_get(
            "/api/djradio/hot/v1",
            &[("limit", limit.to_string()), ("offset", offset.to_string())],
        )?;
        Ok(serde_json::from_value(
            val.get("djRadios")
                .cloned()
                .unwrap_or_else(|| Value::Array(vec![])),
        )
        .unwrap_or_default())
    }

    pub fn podcast_detail(&self, id: i64) -> Result<Podcast> {
        let val = self.web_get("/api/djradio/v2/get", &[("id", id.to_string())])?;
        Ok(serde_json::from_value(
            val.get("data").cloned().ok_or("missing podcast data")?,
        )?)
    }

    pub fn podcast_programs(
        &self,
        radio_id: i64,
        limit: usize,
        offset: usize,
    ) -> Result<Vec<Program>> {
        let val = self.web_get(
            "/api/dj/program/byradio",
            &[
                ("radioId", radio_id.to_string()),
                ("limit", limit.to_string()),
                ("offset", offset.to_string()),
                ("asc", "false".into()),
            ],
        )?;
        Ok(serde_json::from_value(
            val.get("programs")
                .cloned()
                .unwrap_or_else(|| Value::Array(vec![])),
        )
        .unwrap_or_default())
    }

    pub fn scrobble(&self, track_id: i64, source_id: i64, seconds: u64) -> Result<()> {
        if !self.has_session() || track_id <= 0 {
            return Ok(());
        }
        let logs = json!([{
            "action": "play",
            "json": {
                "download": 0,
                "end": "playend",
                "id": track_id.to_string(),
                "sourceId": source_id.max(0).to_string(),
                "time": seconds,
                "type": "song",
                "wifi": 0
            }
        }]);
        let mut data = Map::new();
        data.insert("logs".into(), Value::String(logs.to_string()));
        let _ = self.eapi_post("/api/feedback/weblog", data)?;
        Ok(())
    }

    /// Resolve a playable audio stream URL for `id` at `level`, with EAPI primary,
    /// web API fallback, and lossless -> exhigh format fallback.
    pub fn song_url(&self, id: i64, level: &str) -> Result<StreamInfo> {
        match self.song_url_at(id, level) {
            Ok(info) => Ok(info),
            Err(err) => {
                if is_lossless_level(level)
                    && let Ok(fb) = self.song_url_at(id, "exhigh")
                {
                    return Ok(fb);
                }
                Err(err)
            }
        }
    }

    fn song_url_at(&self, id: i64, level: &str) -> Result<StreamInfo> {
        let encode = if is_lossless_level(level) {
            "flac"
        } else {
            "mp3"
        };
        let mut data = Map::new();
        data.insert("ids".into(), json!(format!("[{id}]")));
        data.insert("level".into(), json!(level));
        data.insert("encodeType".into(), json!(encode));
        if let Ok(val) = self.eapi_post("/api/song/enhance/player/url/v1", data)
            && let Ok(info) = parse_stream_info(&val, level)
        {
            return Ok(info);
        }
        let val = self.web_get(
            "/api/song/enhance/player/url/v1",
            &[
                ("ids", format!("[{id}]")),
                ("level", level.to_owned()),
                ("encodeType", encode.to_owned()),
            ],
        )?;
        parse_stream_info(&val, level)
    }

    /// Fetch LRC, translation, word-timed YRC, and romanization matching `LyricsWithRoman`.
    pub fn lyrics(&self, id: i64) -> Result<LyricTexts> {
        let web = self.web_get(
            "/api/song/lyric",
            &[
                ("id", id.to_string()),
                ("lv", "1".into()),
                ("tv", "-1".into()),
                ("rv", "-1".into()),
            ],
        )?;
        let mut out = LyricTexts {
            lrc: json_str(&web, "/lrc/lyric"),
            translation: json_str(&web, "/tlyric/lyric"),
            roman: json_str(&web, "/romalrc/lyric"),
            yrc: String::new(),
        };
        let mut data = Map::new();
        data.insert("id".into(), json!(id.to_string()));
        data.insert("cp".into(), json!(false));
        for k in ["tv", "lv", "rv", "kv", "yv", "ytv", "yrv"] {
            data.insert(k.into(), json!(0));
        }
        if let Ok(words) = self.eapi_post("/api/song/lyric/v1", data) {
            let yrc = json_str(&words, "/yrc/lyric");
            if !yrc.is_empty() {
                out.yrc = yrc;
            }
            if out.lrc.is_empty() {
                out.lrc = json_str(&words, "/lrc/lyric");
            }
            if out.translation.is_empty() {
                out.translation = json_str(&words, "/tlyric/lyric");
            }
            if out.roman.is_empty() {
                out.roman = json_str(&words, "/romalrc/lyric");
            }
            if !out.yrc.is_empty() {
                let ytlrc = json_str(&words, "/ytlrc/lyric");
                if !ytlrc.is_empty() {
                    out.translation = ytlrc;
                }
                let yromlrc = json_str(&words, "/yromlrc/lyric");
                if !yromlrc.is_empty() {
                    out.roman = yromlrc;
                }
            }
        }
        Ok(out)
    }

    pub fn like_song(&self, id: i64, like: bool) -> Result<()> {
        let mut data = Map::new();
        data.insert("trackId".into(), json!(id));
        data.insert("like".into(), json!(like));
        let val = self.eapi_post("/api/radio/like", data)?;
        let code = val.get("code").and_then(Value::as_i64).unwrap_or(0);
        if code != 200 {
            return Err(format!("like_song failed: code {code}").into());
        }
        Ok(())
    }

    pub fn fetch_bytes(&self, url: &str, max_bytes: usize) -> Result<Vec<u8>> {
        self.fetch_bytes_with_progress(url, max_bytes, |_, _| {})
    }

    pub fn fetch_bytes_with_progress(
        &self,
        url: &str,
        max_bytes: usize,
        mut on_progress: impl FnMut(u64, u64),
    ) -> Result<Vec<u8>> {
        let (resp, total) = self.asset_response(url, max_bytes)?;
        let total = total.unwrap_or_default();
        let mut reader = resp.into_reader();
        let mut out = Vec::with_capacity((total as usize).min(4 << 20));
        let mut buf = [0u8; 32 * 1024];
        loop {
            let n = reader.read(&mut buf)?;
            if n == 0 {
                break;
            }
            if out.len() + n > max_bytes {
                return Err("response exceeds max byte limit".into());
            }
            out.extend_from_slice(&buf[..n]);
            on_progress(out.len() as u64, total);
        }
        Ok(out)
    }

    pub(crate) fn asset_response(
        &self,
        url: &str,
        max_bytes: usize,
    ) -> Result<(ureq::Response, Option<u64>)> {
        let resp = self.agent.get(url).set("User-Agent", WEB_UA).call()?;
        let total = resp
            .header("content-length")
            .and_then(|s| s.parse::<u64>().ok());
        if total.is_some_and(|n| n > max_bytes as u64) {
            return Err("response exceeds max byte limit".into());
        }
        Ok((resp, total))
    }
}

fn json_str(v: &Value, ptr: &str) -> String {
    v.pointer(ptr)
        .and_then(Value::as_str)
        .unwrap_or_default()
        .to_owned()
}

fn is_lossless_level(level: &str) -> bool {
    matches!(level, "lossless" | "hires" | "jymaster")
}

fn apply_privileges(tracks: &mut [Track], privileges: &[Privilege]) {
    if privileges.is_empty() {
        return;
    }
    let map: HashMap<i64, &Privilege> = privileges.iter().map(|p| (p.id, p)).collect();
    for t in tracks {
        if let Some(&p) = map.get(&t.id) {
            t.privilege = Some(p.clone());
        }
    }
}

fn parse_stream_info(val: &Value, requested_level: &str) -> Result<StreamInfo> {
    let code = val.get("code").and_then(Value::as_i64).unwrap_or(0);
    if code != 0 && code != 200 {
        return Err(format!("song url failed: code {code}").into());
    }
    let item = val
        .get("data")
        .and_then(Value::as_array)
        .and_then(|a| a.first())
        .ok_or("empty song url data")?;
    if let Some(trial) = item.get("freeTrialInfo")
        && !trial.is_null()
    {
        return Err("track is VIP preview only".into());
    }
    let raw_url = item
        .get("url")
        .and_then(Value::as_str)
        .unwrap_or_default()
        .trim();
    if raw_url.is_empty() {
        let item_code = item.get("code").and_then(Value::as_i64).unwrap_or(0);
        return Err(format!("track unavailable (code {item_code})").into());
    }
    let format = item
        .get("type")
        .and_then(Value::as_str)
        .unwrap_or_default()
        .trim()
        .to_ascii_lowercase();
    let format = if format.is_empty() {
        if is_lossless_level(requested_level) {
            "flac".into()
        } else {
            "mp3".into()
        }
    } else {
        format
    };
    let level = item
        .get("level")
        .and_then(Value::as_str)
        .unwrap_or(requested_level)
        .to_owned();
    Ok(StreamInfo {
        url: upgrade_stream_url(raw_url),
        size: item.get("size").and_then(Value::as_i64).unwrap_or(0),
        format,
        level,
        gain: item.get("gain").and_then(Value::as_f64).unwrap_or(0.0),
        peak: item.get("peak").and_then(Value::as_f64).unwrap_or(0.0),
    })
}

pub fn upgrade_stream_url(raw: &str) -> String {
    let Some(rest) = raw.strip_prefix("http://") else {
        return raw.to_owned();
    };
    let host = rest
        .split('/')
        .next()
        .unwrap_or_default()
        .split(':')
        .next()
        .unwrap_or_default();
    if host.parse::<std::net::IpAddr>().is_ok() {
        return raw.to_owned();
    }
    format!("https://{rest}")
}

pub fn sized_cover_url(pic: &str, px: u32) -> String {
    if pic.is_empty() {
        return String::new();
    }
    let https = upgrade_stream_url(pic);
    if https.contains("?param=") {
        https
    } else {
        format!("{https}?param={px}y{px}")
    }
}

fn parse_cookie_text(raw: &str) -> Option<SessionCookies> {
    let mut s = raw.trim();
    if let Some((head, tail)) = s.split_once(':')
        && head.trim().eq_ignore_ascii_case("cookie")
    {
        s = tail.trim();
    }
    s = s.trim_matches(|c| c == '"' || c == '\'');
    if !s.contains('=') {
        if s.is_empty() || s.contains(|c: char| c.is_whitespace() || c == ';') {
            return None;
        }
        return Some(SessionCookies {
            music_u: s.to_owned(),
            ..Default::default()
        });
    }
    let mut out = SessionCookies::default();
    for part in s.split([';', '\n', '\r']) {
        if let Some((k, v)) = part.trim().split_once('=') {
            let k = k.trim();
            let v = v.trim().trim_matches('"');
            if v.is_empty() {
                continue;
            }
            match k {
                "MUSIC_U" => out.music_u = v.to_owned(),
                "__csrf" => out.csrf = v.to_owned(),
                "NMTID" => out.nmtid = v.to_owned(),
                _ => {}
            }
        }
    }
    (!out.music_u.is_empty()).then_some(out)
}

#[cfg(test)]
mod tests {
    use super::*;

    // A response from a discarded login, a previous account or a logged-out session cannot replace saved credentials.
    #[test]
    fn only_accepted_login_can_persist() -> Result<()> {
        let root = std::env::temp_dir().join(format!("cloudy-auth-{}", fastrand::u64(..)));
        let dirs = AppDirs::from_root(&root);
        let mut active = NeteaseClient::new(dirs.clone());
        let refresh = |client: &NeteaseClient, value: &str| {
            let response: ureq::Response =
                format!("HTTP/1.1 200 OK\r\nSet-Cookie: MUSIC_U={value}; Path=/\r\n\r\n")
                    .parse()
                    .unwrap();
            client.capture_set_cookies(&response);
        };
        let previous = active.clone();
        let dismissed = active.pending_login();
        let current = active.pending_login();
        refresh(&previous, "first");
        refresh(&dismissed, "cancelled");
        assert!(active.accept_login(&current).is_err());
        let saved = || NeteaseClient::new(dirs.clone()).cookie_header_web();
        assert_eq!(saved(), "MUSIC_U=first");
        refresh(&current, "second");
        assert_eq!(saved(), "MUSIC_U=first");
        active.accept_login(&current)?;
        refresh(&dismissed, "late");
        refresh(&previous, "late");
        previous.clear_session()?;
        assert_eq!(saved(), "MUSIC_U=second");
        active.clear_session()?;
        refresh(&active, "expired");
        assert!(!dirs.auth_path().exists());
        std::fs::remove_dir_all(root)?;
        Ok(())
    }

    // Cookie parser extracts MUSIC_U and __csrf from full Cookie headers or bare tokens.
    #[test]
    fn cookie_parsing_matches_go() {
        let c = parse_cookie_text("Cookie: foo=bar; MUSIC_U=abc123; __csrf=xyz").unwrap();
        assert_eq!(c.music_u, "abc123");
        assert_eq!(c.csrf, "xyz");
        let bare = parse_cookie_text("token_only").unwrap();
        assert_eq!(bare.music_u, "token_only");
        assert!(parse_cookie_text("foo=bar").is_none());
    }

    // Stream URL upgrades domain HTTP to HTTPS while keeping IP literals on HTTP.
    #[test]
    fn stream_url_upgrade_rules() {
        assert_eq!(
            upgrade_stream_url("http://m801.music.126.net/song.flac"),
            "https://m801.music.126.net/song.flac"
        );
        assert_eq!(
            upgrade_stream_url("http://123.45.67.89:8080/song.mp3"),
            "http://123.45.67.89:8080/song.mp3"
        );
    }

    // QR code matrix generation produces a square grid for NetEase login URLs.
    #[test]
    fn qr_matrix_builds_square() {
        let (side, bits) = NeteaseClient::qr_matrix("test-key-12345").unwrap();
        assert!(side >= 21);
        assert_eq!(bits.len(), side * side);
    }
}
