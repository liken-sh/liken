//! `POST /stars`: the stars of a frame, and how wide they are.

use serde::{Deserialize, Serialize};

#[derive(Debug, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", deny_unknown_fields)]
pub struct Question {
    /// The path of the frame, relative to the directory of the frames.
    pub frame: String,
}

/// Where a star is, in pixels. The center of the first pixel of the file
/// is (0, 0), x is along `NAXIS1`, and y is along `NAXIS2`.
#[derive(Debug, Clone, Copy, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", deny_unknown_fields)]
pub struct Star {
    pub x: f64,
    pub y: f64,
    /// The sum, above the background, of the pixels that stand out from it,
    /// in the units of the frame. It leaves out the faint edge of the star,
    /// so it puts stars in order of brightness and measures none.
    pub flux: f64,
}

#[derive(Debug, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct Answer {
    /// The size of the frame, in pixels.
    pub width: usize,
    pub height: usize,
    /// How many stars the frame has, which can be more than `stars` lists.
    pub found: usize,
    /// The brightest stars, brightest first.
    pub stars: Vec<Star>,
    /// The median full width at half maximum of the stars, in pixels, and
    /// null when no star has a width. The width of a star out of focus
    /// includes its dark center.
    #[serde(rename = "medianFWHM", deserialize_with = "crate::nullable")]
    pub median_fwhm: Option<f64>,
}
