//! The marks of a video: its intro, its recap, its credits, and what comes after them.

pub mod derive;
pub mod estimate;
pub mod question;

pub const INTRO: &str = "intro";
pub const RECAP: &str = "recap";
pub const CREDITS: &str = "credits";
pub const PREVIEW: &str = "preview";
pub const POST_CREDITS: &str = "post-credits";

/// Where the titles model places the end titles.
pub const CREDITS_PLACEMENT: &str = "credits-placement";
/// The ordinal of that placement. Ordinals below 0 are for the marks that no provider gave, so the
/// walk, which writes the marks of a ledger from 0, leaves them.
pub const PLACEMENT_ORDINAL: i64 = -3;
