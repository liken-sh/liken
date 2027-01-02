//! The metrics that only mpv's socket can give: the decoder, the dropped frames, and the
//! offset between sound and picture.

use metricsport::{Kind, Scrape};
use serde_json::Value;

/// A short name such as `h264`. mpv has no property for the codec alone, so this is a
/// field of the selected video track.
pub const CODEC: &str = "current-tracks/video/codec";
/// The name of the decoder in the GPU, such as `vaapi`, and `no` when the CPU decodes.
pub const HARDWARE: &str = "hwdec-current";
pub const DROPPED_FRAMES: &str = "frame-drop-count";
pub const DELAY: &str = "avsync";

#[derive(Debug, Default)]
pub struct Decode {
    codec: Option<String>,
    hardware: bool,
    dropped: u64,
    /// mpv's own count of the file that plays. mpv starts at 0 for each file, and a
    /// counter of Prometheus must not fall.
    counted: u64,
    delay: f64,
}

impl Decode {
    /// Takes a new value of a property. null, which mpv sends for a property that has
    /// no value yet, changes nothing.
    pub fn observe(&mut self, name: &str, value: &Value) {
        match name {
            CODEC => {
                if let Some(codec) = value.as_str() {
                    self.codec = Some(codec.to_string());
                }
            }
            HARDWARE => {
                if let Some(decoder) = value.as_str() {
                    self.hardware = !matches!(decoder, "" | "no");
                }
            }
            DROPPED_FRAMES => {
                if let Some(count) = value.as_u64() {
                    self.dropped += count.saturating_sub(self.counted);
                    self.counted = count;
                }
            }
            DELAY => {
                if let Some(seconds) = value.as_f64() {
                    self.delay = seconds;
                }
            }
            _ => {}
        }
    }

    /// Forgets what describes one file, when mpv goes to the next one or closes its
    /// socket.
    pub fn clear(&mut self) {
        *self = Self {
            dropped: self.dropped,
            ..Self::default()
        };
    }

    pub fn write(&self, scrape: &mut Scrape) {
        // The label `hardware` alone says nothing, so there is no series until mpv
        // names the codec.
        if let Some(codec) = &self.codec {
            let hardware = if self.hardware { "true" } else { "false" };
            scrape.family(
                "media_decode_info",
                Kind::Gauge,
                "The codec and whether hardware decodes it. Always 1 for the current combination.",
            );
            let labels = [("codec", codec.as_str()), ("hardware", hardware)];
            scrape.sample("media_decode_info", &labels, 1.0);
        }
        // A float holds each whole number up to 2^53.
        #[allow(clippy::cast_precision_loss)]
        let dropped = self.dropped as f64;
        scrape.single(
            "media_dropped_frames_total",
            Kind::Counter,
            "Frames mpv reports dropped, summed across every file this run has played.",
            dropped,
        );
        scrape.single(
            "media_av_delay_seconds",
            Kind::Gauge,
            "mpv's own audio-to-video offset. Positive is audio ahead of video.",
            self.delay,
        );
    }
}

#[cfg(test)]
mod tests {
    use serde_json::json;

    use super::*;

    fn samples(decode: &Decode) -> Vec<String> {
        let mut scrape = Scrape::default();
        decode.write(&mut scrape);
        let text = scrape.text();
        let samples = text.lines().filter(|line| !line.starts_with('#'));
        samples.map(str::to_string).collect()
    }

    #[test]
    fn the_series_follow_the_properties_of_the_file_that_plays() {
        let mut decode = Decode::default();
        decode.observe(HARDWARE, &json!("vaapi"));
        decode.observe(CODEC, &Value::Null);
        assert_eq!(
            samples(&decode),
            ["media_dropped_frames_total 0", "media_av_delay_seconds 0"]
        );
        decode.observe(CODEC, &json!("hevc"));
        decode.observe(DELAY, &json!(-0.25));
        decode.observe(DROPPED_FRAMES, &json!(3));
        decode.observe("volume", &json!(50));
        assert_eq!(
            samples(&decode),
            [
                r#"media_decode_info{codec="hevc",hardware="true"} 1"#,
                "media_dropped_frames_total 3",
                "media_av_delay_seconds -0.25",
            ]
        );
        decode.observe(HARDWARE, &json!("no"));
        assert_eq!(
            samples(&decode)[0],
            r#"media_decode_info{codec="hevc",hardware="false"} 1"#
        );
    }

    #[test]
    fn the_dropped_frames_of_each_file_add_up() {
        let mut decode = Decode::default();
        for count in [3, 5, 1, 2] {
            decode.observe(DROPPED_FRAMES, &json!(count));
        }
        decode.clear();
        decode.observe(DROPPED_FRAMES, &json!(4));
        assert_eq!(samples(&decode)[0], "media_dropped_frames_total 10");
    }
}
