//! What the player container of a playback pod does before mpv runs: it builds
//! mpv's arguments from the environment that the operator set, and it writes one
//! timeline for each album.

pub mod album;
pub mod arguments;
pub mod blocks;
pub mod presentation;
pub mod subtitle_fonts;
pub mod timeline;
