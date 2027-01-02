//! What is in a media file, as ffprobe found it.

pub mod active_area;
pub mod answer;
pub mod chapters;
pub mod commands;

/// The milliseconds of a time that ffprobe has in seconds.
pub fn milliseconds(seconds: f64) -> i64 {
    (seconds * 1000.0).round() as i64
}
