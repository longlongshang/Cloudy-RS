//! Standalone playback for the Rust desktop application.
pub mod analysis;
mod decode;
mod metadata;
pub use analysis::{AnalysisSnapshot, SPECTRUM_BANDS};
pub use metadata::Metadata;
mod output;
mod player;
pub mod queue;
pub use decode::Track;
pub use output::Output;
pub use player::{Player, State};
mod render;
pub use cloudy_core::audio::effects::Settings;
pub use render::Renderer;
pub type Result<T> = std::result::Result<T, Box<dyn std::error::Error + Send + Sync>>;
