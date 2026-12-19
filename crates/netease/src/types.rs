//! Data structures for NetEase Cloud Music entities, matching `internal/netease`.
use cloudy_storage::session::SavedTrack;
use serde::{Deserialize, Serialize};
use std::collections::HashMap;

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
    #[serde(rename = "programId", default)]
    pub program_id: i64,
    #[serde(rename = "podcastId", default)]
    pub podcast_id: i64,
    #[serde(default)]
    pub description: String,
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

    pub fn primary_artist_id(&self) -> i64 {
        self.artists.first().map_or(0, |a| a.id)
    }

    pub fn playable(&self) -> bool {
        if self.program_id > 0 {
            return true;
        }
        if let Some(p) = &self.privilege {
            if p.cs {
                return true;
            }
            return p.st >= 0 && p.pl > 0;
        }
        self.fee != 1 && self.fee != 4
    }

    pub fn thread_id(&self) -> String {
        if self.program_id > 0 {
            format!("A_DJ_1_{}", self.program_id)
        } else {
            format!("R_SO_4_{}", self.id)
        }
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
            artist_id: self.primary_artist_id(),
            album_id: self.album.id,
            program_id: self.program_id,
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
pub struct ArtistProfile {
    pub id: i64,
    pub name: String,
    #[serde(rename = "picUrl")]
    pub pic_url: String,
    #[serde(rename = "img1v1Url")]
    pub img1v1_url: String,
    #[serde(rename = "briefDesc")]
    pub brief_desc: String,
    #[serde(rename = "musicSize")]
    pub music_size: i32,
    #[serde(rename = "albumSize")]
    pub album_size: i32,
    #[serde(skip)]
    pub songs: Vec<Track>,
    #[serde(skip)]
    pub albums: Vec<AlbumProfile>,
}

impl ArtistProfile {
    pub fn cover(&self) -> &str {
        if !self.pic_url.is_empty() {
            &self.pic_url
        } else {
            &self.img1v1_url
        }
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

#[derive(Clone, Debug, Default, Serialize, Deserialize)]
#[serde(default)]
pub struct CommentUser {
    #[serde(rename = "userId")]
    pub user_id: i64,
    pub nickname: String,
    #[serde(rename = "avatarUrl")]
    pub avatar_url: String,
}

#[derive(Clone, Debug, Default, Serialize, Deserialize)]
#[serde(default)]
pub struct CommentIp {
    pub location: String,
}

#[derive(Clone, Debug, Default, Serialize, Deserialize)]
#[serde(default)]
pub struct Comment {
    #[serde(rename = "commentId")]
    pub id: i64,
    pub user: CommentUser,
    pub content: String,
    pub time: i64,
    #[serde(rename = "timeStr")]
    pub time_str: String,
    #[serde(rename = "likedCount")]
    pub liked_count: i64,
    pub liked: bool,
    #[serde(rename = "ipLocation")]
    pub ip_location: CommentIp,
}

#[derive(Clone, Debug, Default, Serialize, Deserialize)]
#[serde(default)]
pub struct CommentsPage {
    #[serde(rename = "hotComments")]
    pub hot: Vec<Comment>,
    #[serde(rename = "comments")]
    pub latest: Vec<Comment>,
    pub total: i64,
    pub more: bool,
}

#[derive(Clone, Debug, Default, Serialize, Deserialize)]
#[serde(default)]
pub struct Podcast {
    pub id: i64,
    pub name: String,
    #[serde(rename = "picUrl")]
    pub pic_url: String,
    #[serde(rename = "desc")]
    pub description: String,
    pub category: String,
    pub dj: Profile,
    #[serde(rename = "programCount")]
    pub program_count: i32,
    #[serde(rename = "subCount")]
    pub sub_count: i64,
    #[serde(rename = "rcmdtext")]
    pub rcmd_text: String,
}

#[derive(Clone, Debug, Default, Serialize, Deserialize)]
#[serde(default)]
pub struct ProgramMainSong {
    pub id: i64,
}

#[derive(Clone, Debug, Default, Serialize, Deserialize)]
#[serde(default)]
pub struct Program {
    pub id: i64,
    pub name: String,
    #[serde(rename = "coverUrl")]
    pub cover_url: String,
    pub duration: u64,
    #[serde(rename = "createTime")]
    pub create_time: i64,
    pub description: String,
    #[serde(rename = "mainSong")]
    pub main_song: ProgramMainSong,
}

impl Program {
    pub fn to_track(&self, pod: &Podcast) -> Track {
        let cover = if self.cover_url.is_empty() {
            pod.pic_url.clone()
        } else {
            self.cover_url.clone()
        };
        let artists = if pod.dj.nickname.is_empty() {
            Vec::new()
        } else {
            vec![Artist {
                id: pod.dj.user_id,
                name: pod.dj.nickname.clone(),
            }]
        };
        Track {
            id: self.main_song.id,
            name: self.name.clone(),
            artists,
            album: Album {
                id: pod.id,
                name: pod.name.clone(),
                pic_url: cover,
                mark: 0,
            },
            duration_ms: self.duration,
            program_id: self.id,
            podcast_id: pod.id,
            description: self.description.clone(),
            ..Default::default()
        }
    }
}

#[derive(Clone, Debug, Default)]
pub struct CloudDrive {
    pub songs: Vec<Track>,
    pub used_bytes: i64,
    pub max_bytes: i64,
    pub file_ids: HashMap<i64, i64>,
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
    Podcasts = 1009,
}

#[derive(Clone, Debug, Default)]
pub struct SearchResult {
    pub songs: Vec<Track>,
    pub albums: Vec<AlbumProfile>,
    pub artists: Vec<ArtistProfile>,
    pub playlists: Vec<Playlist>,
    pub podcasts: Vec<Podcast>,
    pub total: usize,
}

#[derive(Clone, Debug, Default)]
pub struct SearchSuggestions {
    pub songs: Vec<String>,
    pub artists: Vec<String>,
    pub playlists: Vec<String>,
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
