//! Data structures for NetEase Cloud Music entities, matching `internal/netease`.
use cloudy_storage::session::SavedTrack;
use serde::{Deserialize, Serialize};

#[derive(Clone, Debug, Default, Serialize, Deserialize)]
#[serde(default)]
pub struct Artist {
    pub id: i64,
    pub name: String,
}

#[derive(Clone, Debug, Default, Serialize, Deserialize)]
#[serde(default)]
pub struct Album {
    pub id: i64,
    pub name: String,
    #[serde(rename = "picUrl")]
    pub pic_url: String,
    pub mark: i64,
}

#[derive(Clone, Debug, Default, Serialize, Deserialize)]
#[serde(default)]
pub struct Privilege {
    pub id: i64,
    pub st: i32,
    pub pl: i32,
    pub cs: bool,
}

#[derive(Clone, Debug, Default, Serialize, Deserialize)]
#[serde(default)]
pub struct Track {
    pub id: i64,
    pub name: String,
    #[serde(rename = "ar", alias = "artists")]
    pub artists: Vec<Artist>,
    #[serde(rename = "al", alias = "album")]
    pub album: Album,
    #[serde(rename = "dt", alias = "duration")]
    pub duration_ms: u64,
    pub fee: i32,
    pub mark: i64,
    #[serde(rename = "alia", default)]
    pub alias: Vec<String>,
    #[serde(default)]
    pub reason: String,
    #[serde(default)]
    pub privilege: Option<Privilege>,
}

impl Track {
    pub fn artist_names(&self) -> String {
        if self.artists.is_empty() {
            return "未知歌手".into();
        }
        self.artists
            .iter()
            .map(|a| a.name.as_str())
            .collect::<Vec<_>>()
            .join(", ")
    }

    pub fn playable(&self) -> bool {
        if let Some(p) = &self.privilege {
            if p.cs {
                return true;
            }
            return p.st >= 0 && p.pl > 0;
        }
        self.fee != 1 && self.fee != 4
    }

    pub fn to_saved(&self, quality_label: &str) -> SavedTrack {
        SavedTrack {
            id: self.id,
            local_path: None,
            title: self.name.clone(),
            artist: self.artist_names(),
            album: self.album.name.clone(),
            cover_url: self.album.pic_url.clone(),
            duration_ms: self.duration_ms,
            quality_label: quality_label.to_owned(),
        }
    }
}

#[derive(Clone, Debug, Default, Serialize, Deserialize)]
#[serde(default)]
pub struct Creator {
    #[serde(rename = "userId")]
    pub user_id: i64,
    pub nickname: String,
}

#[derive(Clone, Debug, Default, Serialize, Deserialize)]
#[serde(default)]
pub struct ChartLine {
    pub first: String,
    pub second: String,
}

#[derive(Clone, Debug, Default, Serialize, Deserialize)]
#[serde(default)]
pub struct TrackIdRef {
    pub id: i64,
}

#[derive(Clone, Debug, Default, Serialize, Deserialize)]
#[serde(default)]
pub struct Playlist {
    pub id: i64,
    pub name: String,
    #[serde(rename = "coverImgUrl")]
    pub cover_img_url: String,
    #[serde(rename = "picUrl")]
    pub pic_url: String,
    pub description: String,
    #[serde(rename = "playCount")]
    pub play_count: f64,
    #[serde(rename = "trackCount")]
    pub track_count: i64,
    #[serde(rename = "updateFrequency")]
    pub update_frequency: String,
    #[serde(rename = "specialType")]
    pub special_type: i32,
    pub subscribed: bool,
    pub creator: Creator,
    pub tracks: Vec<Track>,
    #[serde(rename = "trackIds")]
    pub track_ids: Vec<TrackIdRef>,
    #[serde(skip)]
    pub preview: Vec<ChartLine>,
}

impl Playlist {
    pub fn cover(&self) -> &str {
        if !self.cover_img_url.is_empty() {
            &self.cover_img_url
        } else {
            &self.pic_url
        }
    }
}

#[derive(Clone, Debug, Default, Serialize, Deserialize)]
#[serde(default)]
pub struct AlbumProfile {
    pub id: i64,
    pub name: String,
    #[serde(rename = "picUrl")]
    pub pic_url: String,
    pub artists: Vec<Artist>,
    #[serde(rename = "publishTime")]
    pub publish_time: i64,
    pub size: i32,
    pub description: String,
    #[serde(skip)]
    pub songs: Vec<Track>,
}

impl AlbumProfile {
    pub fn artist_names(&self) -> String {
        if self.artists.is_empty() {
            return "未知歌手".into();
        }
        self.artists
            .iter()
            .map(|a| a.name.as_str())
            .collect::<Vec<_>>()
            .join(", ")
    }
}

#[derive(Clone, Debug, Default, Serialize, Deserialize)]
#[serde(default)]
pub struct Profile {
    #[serde(rename = "userId")]
    pub user_id: i64,
    pub nickname: String,
    #[serde(rename = "avatarUrl")]
    pub avatar_url: String,
}

#[derive(Clone, Debug, Default)]
pub struct StreamInfo {
    pub url: String,
    pub size: i64,
    pub format: String,
    pub level: String,
    pub gain: f64,
    pub peak: f64,
}

impl StreamInfo {
    pub fn quality_label(&self) -> &'static str {
        match self.level.as_str() {
            "jymaster" => "超清母带",
            "hires" => "Hi-Res",
            "lossless" => "无损",
            "exhigh" => "极高",
            "higher" => "较高",
            _ => "标准",
        }
    }
}

#[derive(Clone, Debug, Default)]
pub struct LyricTexts {
    pub lrc: String,
    pub translation: String,
    pub yrc: String,
    pub roman: String,
}

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum SearchType {
    Songs = 1,
    Albums = 10,
    Artists = 100,
    Playlists = 1000,
}

#[derive(Clone, Debug, Default)]
pub struct SearchResult {
    pub songs: Vec<Track>,
    pub albums: Vec<AlbumProfile>,
    pub playlists: Vec<Playlist>,
    pub total: usize,
}

#[derive(Clone, Debug, PartialEq, Eq)]
pub enum QrStatus {
    Expired,
    Waiting,
    Scanned {
        nickname: String,
        avatar_url: String,
    },
    Confirmed,
    Error(i32, String),
}
