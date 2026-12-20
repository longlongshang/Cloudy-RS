//! Pure Rust NetEase Cloud Music API client, EAPI encryption, QR login, and
//! local media cache for Cloudy-RS.
pub mod cache;
pub mod client;
pub mod cloud_upload;
pub mod eapi;
pub mod recognize;
pub mod types;
pub mod wordlyrics;

pub use client::NeteaseClient;
pub use cloud_upload::CloudUploadMeta;
pub use recognize::RecognizedSong;
pub use types::*;

pub type Result<T> = std::result::Result<T, Box<dyn std::error::Error + Send + Sync>>;
