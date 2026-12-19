//! Pure Rust NetEase Cloud Music API client, EAPI encryption, QR login, and
//! local media cache for Cloudy-RS.
pub mod cache;
pub mod client;
pub mod eapi;
pub mod types;

pub use client::NeteaseClient;
pub use types::*;

pub type Result<T> = std::result::Result<T, Box<dyn std::error::Error + Send + Sync>>;
