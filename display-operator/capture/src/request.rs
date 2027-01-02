//! The request of display-api, which has read the one of its own caller and filled in each
//! default. The server refuses a field that it doesn't know, and checks each limit again. It
//! alone knows the size of the screen now.

use crate::failure::{Failure, Reason};
use crate::region::{Crop, Region};
use serde::Deserialize;
use std::time::Duration;

/// The longest wait for the begin, which is how long a request can hold a screen before its
/// first frame.
const BEGIN_MAX: f64 = 60.0;

/// What a capture is encoded as.
#[derive(Clone, Copy, Debug, PartialEq, Eq, Deserialize)]
#[serde(rename_all = "lowercase")]
pub enum Format {
    /// One frame as PNG.
    Png,
    /// One frame as JPEG.
    Jpg,
    /// A clip in H.264, as fragmented MP4.
    Mp4,
    /// One JPEG after the other.
    Mjpeg,
}

impl Format {
    /// Every format, in the order of the metrics.
    pub const ALL: [Format; 4] = [Format::Png, Format::Jpg, Format::Mp4, Format::Mjpeg];

    /// The name in a request.
    pub fn name(self) -> &'static str {
        match self {
            Format::Png => "png",
            Format::Jpg => "jpg",
            Format::Mp4 => "mp4",
            Format::Mjpeg => "mjpeg",
        }
    }

    /// The media type, which a metric's label has.
    pub fn media_type(self) -> &'static str {
        match self {
            Format::Png => "image/png",
            Format::Jpg => "image/jpeg",
            Format::Mp4 => "video/mp4",
            Format::Mjpeg => "multipart/x-mixed-replace",
        }
    }

    /// Whether it is one frame.
    pub fn is_still(self) -> bool {
        matches!(self, Format::Png | Format::Jpg)
    }

    fn has_quality(self) -> bool {
        matches!(self, Format::Jpg | Format::Mjpeg)
    }
}

/// The body of a `POST /capture`.
#[derive(Clone, Debug, PartialEq, Deserialize)]
#[serde(deny_unknown_fields, rename_all = "camelCase")]
pub struct Request {
    /// The output, by the name of its connector, as the compositor has it.
    pub connector: String,
    /// What to encode it as.
    pub format: Format,
    begin_seconds: f64,
    end_seconds: Option<f64>,
    region: Option<Region>,
    /// The size of the picture on one axis. The other axis keeps the aspect ratio.
    pub width: Option<u32>,
    /// See `width`.
    pub height: Option<u32>,
    /// Frames in a second, for a clip and a stream.
    pub framerate: Option<u32>,
    /// From 1 to 100, for the formats with JPEG pictures.
    pub quality: Option<u32>,
}

/// The size of an output now, as its compositor says.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub struct ScreenSize {
    /// Columns of the frame.
    pub width: u32,
    /// Rows of the frame.
    pub height: u32,
    /// Frames in a second, or 0 when the compositor doesn't say.
    pub refresh: u32,
}

fn invalid<T>(why: String) -> Result<T, Failure> {
    Err(Failure::new(Reason::Invalid, why))
}

impl Request {
    /// Reads a request and checks what needs no screen.
    pub fn read(body: &[u8]) -> Result<Self, Failure> {
        let request: Request = match serde_json::from_slice(body) {
            Ok(request) => request,
            Err(error) => return invalid(format!("the request isn't one of this server: {error}")),
        };
        request.check()?;
        Ok(request)
    }

    fn check(&self) -> Result<(), Failure> {
        let format = self.format.name();
        let still = self.format.is_still();
        if self.connector.is_empty() {
            return invalid("the connector is empty".to_string());
        }
        match (self.width, self.height) {
            (Some(width), Some(height)) => {
                return invalid(format!(
                    "width={width} and height={height} are both set, and a request may set only one of them"
                ));
            }
            (Some(0), None) => return invalid("width=0 is not a size".to_string()),
            (None, Some(0)) => return invalid("height=0 is not a size".to_string()),
            _ => {}
        }
        let begin = self.begin_seconds;
        if !(0.0..=BEGIN_MAX).contains(&begin) {
            return invalid(format!(
                "beginSeconds={begin} is not between 0 and {BEGIN_MAX}"
            ));
        }
        match self.end_seconds {
            Some(end) if still => {
                return invalid(format!(
                    "endSeconds={end} doesn't apply to {format}, which is a single frame"
                ));
            }
            Some(end) if end <= begin => {
                return invalid(format!(
                    "endSeconds={end} is not after beginSeconds={begin}"
                ));
            }
            _ => {}
        }
        match self.framerate {
            Some(rate) if still => {
                return invalid(format!(
                    "framerate={rate} doesn't apply to {format}, which is a single frame"
                ));
            }
            Some(0) => return invalid("framerate=0 is not a rate".to_string()),
            None if !still => return invalid(format!("{format} needs a framerate")),
            _ => {}
        }
        match self.quality {
            Some(quality) if !self.format.has_quality() => {
                return invalid(format!("quality={quality} doesn't apply to {format}"));
            }
            Some(quality) if !(1..=100).contains(&quality) => {
                return invalid(format!("quality={quality} is not between 1 and 100"));
            }
            None if self.format.has_quality() => {
                return invalid(format!("{format} needs a quality"));
            }
            _ => {}
        }
        self.region.as_ref().map_or(Ok(()), Region::check)
    }

    /// How long after the request the capture begins.
    pub fn begins(&self) -> Duration {
        Duration::from_secs_f64(self.begin_seconds)
    }

    /// How long after the request it ends, or nothing when it runs until its client closes the
    /// connection. An end that no clock reaches counts as no end.
    pub fn ends(&self) -> Option<Duration> {
        Duration::try_from_secs_f64(self.end_seconds?).ok()
    }

    /// Checks the request against the screen, and returns the part of it that the capture shows.
    pub fn of(&self, screen: ScreenSize) -> Result<Crop, Failure> {
        let ScreenSize {
            width,
            height,
            refresh,
        } = screen;
        if let Some(asked) = self.width.filter(|asked| *asked > width) {
            return invalid(format!(
                "width={asked} is larger than the screen's width of {width}"
            ));
        }
        if let Some(asked) = self.height.filter(|asked| *asked > height) {
            return invalid(format!(
                "height={asked} is larger than the screen's height of {height}"
            ));
        }
        if let Some(asked) = self
            .framerate
            .filter(|asked| refresh > 0 && *asked > refresh)
        {
            return invalid(format!(
                "framerate={asked} is above the screen's refresh rate of {refresh}"
            ));
        }
        let crop = match &self.region {
            None => Crop {
                x: 0,
                y: 0,
                width,
                height,
            },
            Some(region) => region.of(width, height)?,
        };
        if let Some(asked) = self.width.filter(|asked| *asked > crop.width) {
            return invalid(format!("width={asked} over the region's {}", crop.width));
        }
        if let Some(asked) = self.height.filter(|asked| *asked > crop.height) {
            return invalid(format!("height={asked} over the region's {}", crop.height));
        }
        Ok(crop)
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::fs;

    /// A file of ../testdata/capture/refused.
    #[derive(Deserialize)]
    struct Refused {
        request: serde_json::Value,
        screen: Screen,
        message: String,
    }

    #[derive(Deserialize)]
    struct Screen {
        width: u32,
        height: u32,
        refresh: u32,
    }

    #[test]
    fn each_request_that_is_wrong_is_refused() {
        let folder = concat!(env!("CARGO_MANIFEST_DIR"), "/../testdata/capture/refused");
        let mut read = 0;
        for file in fs::read_dir(folder).expect("the folder") {
            let path = file.expect("a file").path();
            let case: Refused =
                serde_json::from_slice(&fs::read(&path).expect("reading")).expect("a case");
            let Screen {
                width,
                height,
                refresh,
            } = case.screen;
            let request = Request::read(case.request.to_string().as_bytes());
            let result = request.and_then(|read| {
                read.of(ScreenSize {
                    width,
                    height,
                    refresh,
                })
            });
            let failure = result.expect_err(&path.display().to_string());
            assert_eq!(failure.reason, Reason::Invalid);
            let (got, want) = (failure.message, case.message);
            assert!(
                got.contains(&want),
                "{}: {got}, want {want}",
                path.display()
            );
            read += 1;
        }
        assert!(read > 0);
    }

    #[test]
    fn an_end_that_no_clock_reaches_is_no_end() {
        let body = br#"{"connector":"DP-1","format":"mp4","beginSeconds":0,"endSeconds":1e300,"framerate":15}"#;
        assert_eq!(Request::read(body).expect("a request").ends(), None);
    }

    #[test]
    fn a_screen_with_no_refresh_rate_takes_each_framerate() {
        let body = br#"{"connector":"DP-1","format":"mp4","beginSeconds":0,"framerate":500}"#;
        let screen = ScreenSize {
            width: 8,
            height: 4,
            refresh: 0,
        };
        let crop = Request::read(body).expect("a request").of(screen);
        assert_eq!(
            crop,
            Ok(Crop {
                x: 0,
                y: 0,
                width: 8,
                height: 4
            })
        );
    }
}
