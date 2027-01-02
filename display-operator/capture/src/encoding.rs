//! The arguments of ffmpeg for a capture.

use crate::conversion::Graph;
use crate::region::Crop;
use crate::request::{Format, Request};

/// A clip that is wider than this becomes this wide, unless the request has a size, because the
/// memory limit of the container is that of a 1080p encode.
const CLIP_WIDTH: u32 = 1920;

/// One run of ffmpeg, which reads raw frames from its stdin and writes the encoded ones to its
/// stdout. A clip converts its pixels to nv12 on the GPU where the driver can, because the same
/// conversion on the CPU takes more time than a small node has.
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct Encoding {
    format: Format,
    width: u32,
    height: u32,
    pixels: &'static str,
    framerate: u32,
    quality: u32,
    scale: Scale,
    graph: Graph,
    device: String,
}

/// The size that ffmpeg scales to. The other axis is -2, which keeps the aspect ratio and rounds
/// to an even number, because nv12 has no odd size.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
enum Scale {
    None,
    Width(u32),
    Height(u32),
}

impl Encoding {
    /// The encoding of a request. `pixels` is ffmpeg's name of the format of the frames, and
    /// `device` is the render node.
    pub fn new(
        request: &Request,
        crop: Crop,
        pixels: &'static str,
        graph: Graph,
        device: &str,
    ) -> Self {
        // A size that isn't smaller than the frame changes nothing.
        let scale = match (request.width, request.height) {
            (_, Some(height)) if height < crop.height => Scale::Height(height),
            (Some(width), _) if width < crop.width => Scale::Width(width),
            // A still has no such limit, because one frame fits into the memory.
            (None, _) if !request.format.is_still() && crop.width > CLIP_WIDTH => {
                Scale::Width(CLIP_WIDTH)
            }
            _ => Scale::None,
        };
        Encoding {
            format: request.format,
            width: crop.width,
            height: crop.height,
            pixels,
            framerate: request.framerate.unwrap_or(0),
            quality: request.quality.unwrap_or(0),
            scale,
            graph,
            device: device.to_string(),
        }
    }

    /// The media type with its parameters. A client chooses its decoder from them before the
    /// first byte.
    pub fn content_type(&self) -> String {
        match self.format {
            Format::Mp4 => format!("video/mp4; codecs=\"{}\"", self.level().codecs()),
            // ffmpeg writes the boundary `ffmpeg` between two pictures.
            Format::Mjpeg => "multipart/x-mixed-replace; boundary=ffmpeg".to_string(),
            still => still.media_type().to_string(),
        }
    }

    fn level(&self) -> Level {
        let scaled = |side: u32, to: u32, of: u32| {
            u32::try_from(u64::from(side) * u64::from(to) / u64::from(of.max(1))).unwrap_or(side)
        };
        let (width, height) = match self.scale {
            Scale::None => (self.width, self.height),
            Scale::Width(to) => (to, scaled(self.height, to, self.width)),
            Scale::Height(to) => (scaled(self.width, to, self.height), to),
        };
        Level::of(width, height, self.framerate)
    }

    /// The arguments of ffmpeg.
    pub fn arguments(&self) -> Vec<String> {
        let mut arguments = Arguments(self.input());
        match self.format {
            Format::Png => {
                arguments.add(&self.still_scale());
                arguments.line("-frames:v 1 -c:v png -f image2pipe pipe:1");
            }
            Format::Jpg => {
                arguments.add(&self.still_scale());
                arguments.line("-frames:v 1 -c:v mjpeg");
                arguments.add(&["-q:v", &jpeg_scale(self.quality).to_string()]);
                arguments.line("-f image2pipe pipe:1");
            }
            // The fragments have one second, and each one leaves as soon as it is complete. So a
            // clip plays while it is captured. The profile and the level are fixed, because the
            // Content-Type names them before the encode starts.
            Format::Mp4 => {
                arguments.add(&self.hardware());
                arguments.line("-c:v h264_vaapi -profile:v high");
                arguments.add(&["-level", self.level().name()]);
                arguments.add(&["-g", &self.framerate.to_string()]);
                arguments.line("-bf 0 -flush_packets 1 -f mp4");
                arguments.line("-movflags frag_keyframe+empty_moov+default_base_moof");
                arguments.line("-frag_duration 1000000 pipe:1");
            }
            Format::Mjpeg => {
                arguments.add(&self.hardware());
                arguments.line("-c:v mjpeg_vaapi");
                arguments.add(&["-global_quality", &self.quality.to_string()]);
                arguments.line("-jfif 1");
                arguments.add(&["-g", &self.framerate.to_string()]);
                arguments.line("-bf 0 -flush_packets 1 -f mpjpeg pipe:1");
            }
        }
        arguments.0
    }

    /// The arguments that describe the frames. ../smoke/display-capture.sh runs the ffmpeg of the
    /// image with them, because a new release can refuse one.
    fn input(&self) -> Vec<String> {
        let mut arguments = Arguments(Vec::new());
        arguments.line("-hide_banner -nostdin -f rawvideo");
        arguments.add(&["-pixel_format", self.pixels]);
        arguments.add(&["-video_size", &format!("{}x{}", self.width, self.height)]);
        if self.framerate > 0 {
            // Without the clock, ffmpeg gives each frame the time that -framerate has for it. A
            // node that falls behind sends fewer frames, and then the clip would play too fast.
            arguments.add(&["-framerate", &self.framerate.to_string()]);
            arguments.line("-use_wallclock_as_timestamps 1");
        }
        arguments.line("-i pipe:0");
        arguments.0
    }

    /// The render node and the filters of a clip. Each graph ends on the GPU, because the
    /// encoders take only its frames.
    fn hardware(&self) -> Vec<String> {
        let size = self.size();
        let filters = match (self.graph, size.as_str()) {
            (Graph::Vaapi, "") => "hwupload,scale_vaapi=format=nv12".to_string(),
            (Graph::Vaapi, size) => format!("hwupload,scale_vaapi={size}:format=nv12"),
            (Graph::Software, "") => "format=nv12,hwupload".to_string(),
            (Graph::Software, size) => format!("scale={size},format=nv12,hwupload"),
        };
        let mut arguments = Arguments(Vec::new());
        arguments.add(&["-init_hw_device", &format!("vaapi=gpu:{}", self.device)]);
        arguments.add(&["-filter_hw_device", "gpu", "-vf", &filters]);
        arguments.0
    }

    /// The filter of a still, which the CPU scales. One frame costs less than the start of the
    /// GPU.
    fn still_scale(&self) -> Vec<String> {
        match self.size().as_str() {
            "" => Vec::new(),
            size => vec!["-vf".to_string(), format!("scale={size}")],
        }
    }

    fn size(&self) -> String {
        match self.scale {
            Scale::None => String::new(),
            Scale::Width(to) => format!("w={to}:h=-2"),
            Scale::Height(to) => format!("h={to}:w=-2"),
        }
    }
}

struct Arguments(Vec<String>);

impl Arguments {
    fn add<S: AsRef<str>>(&mut self, arguments: &[S]) {
        let arguments = arguments
            .iter()
            .map(|argument| argument.as_ref().to_string());
        self.0.extend(arguments);
    }

    /// Adds arguments that have no space in them.
    fn line(&mut self, arguments: &str) {
        self.0.extend(arguments.split(' ').map(str::to_string));
    }
}

/// The level of H.264 that a clip has.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
enum Level {
    /// Up to 1920x1080 at 60 frames in a second.
    FourOne,
    /// More than that.
    FiveOne,
}

impl Level {
    fn of(width: u32, height: u32, framerate: u32) -> Self {
        match width > 1920 || height > 1080 || framerate > 60 {
            true => Level::FiveOne,
            false => Level::FourOne,
        }
    }

    fn name(self) -> &'static str {
        match self {
            Level::FourOne => "4.1",
            Level::FiveOne => "5.1",
        }
    }

    /// The codecs parameter of RFC 6381: avc1, and then the bytes of the High profile, of no
    /// constraint, and of the level.
    fn codecs(self) -> &'static str {
        match self {
            Level::FourOne => "avc1.640029",
            Level::FiveOne => "avc1.640033",
        }
    }
}

/// The codecs parameter of a clip of the whole screen with no options.
pub fn codecs_of_a_screen(width: u32, height: u32) -> &'static str {
    let (width, height) = match width > CLIP_WIDTH {
        true => (
            CLIP_WIDTH,
            u64::from(height) * u64::from(CLIP_WIDTH) / u64::from(width),
        ),
        false => (width, u64::from(height)),
    };
    Level::of(width, u32::try_from(height).unwrap_or(u32::MAX), 15).codecs()
}

/// Converts a quality from 1 to 100, where higher is better, to the one of ffmpeg's JPEG encoder
/// from 31 to 2, where lower is better.
fn jpeg_scale(quality: u32) -> u32 {
    (31 - quality.saturating_sub(1) * 29 / 99).clamp(2, 31)
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::request::ScreenSize;
    use serde::Deserialize;
    use std::fs;

    /// A file of ../testdata/capture/requests. The tests of display-api read the same files.
    #[derive(Deserialize)]
    #[serde(rename_all = "camelCase")]
    struct Case {
        request: serde_json::Value,
        screen: Screen,
        /// The left, the top, the width, and the height.
        crop: [u32; 4],
        encodes: Vec<Encode>,
        content_type: String,
    }

    #[derive(Deserialize)]
    struct Screen {
        width: u32,
        height: u32,
        refresh: u32,
        fourcc: String,
    }

    #[derive(Deserialize)]
    struct Encode {
        conversion: String,
        arguments: String,
    }

    #[test]
    fn each_request_has_its_arguments_and_its_type() {
        let folder = concat!(env!("CARGO_MANIFEST_DIR"), "/../testdata/capture/requests");
        let mut read = 0;
        for file in fs::read_dir(folder).expect("the folder") {
            let path = file.expect("a file").path();
            let name = path.display();
            let case: Case =
                serde_json::from_slice(&fs::read(&path).expect("reading")).expect("a case");
            let Screen {
                width,
                height,
                refresh,
                fourcc,
            } = case.screen;
            let request = Request::read(case.request.to_string().as_bytes()).expect("a request");
            let crop = request
                .of(ScreenSize {
                    width,
                    height,
                    refresh,
                })
                .expect("a part");
            assert_eq!(
                [crop.x, crop.y, crop.width, crop.height],
                case.crop,
                "{name}"
            );
            let pixels = match fourcc.as_str() {
                "XR24" => "bgr0",
                "AR24" => "bgra",
                "XB24" => "rgb0",
                _ => "rgba",
            };
            for encode in case.encodes {
                let graph = match encode.conversion.as_str() {
                    "vaapi" => Graph::Vaapi,
                    _ => Graph::Software,
                };
                let encoding = Encoding::new(&request, crop, pixels, graph, "/dev/dri/renderD128");
                assert_eq!(encoding.arguments().join(" "), encode.arguments, "{name}");
                assert_eq!(encoding.content_type(), case.content_type, "{name}");
            }
            read += 1;
        }
        assert!(read > 0);
    }

    /// The smoke check runs the ffmpeg of the image with the arguments that describe the frames.
    #[test]
    fn the_smoke_check_describes_the_frames_in_the_same_way() {
        let body = br#"{"connector":"DP-1","format":"mp4","beginSeconds":0,"framerate":15}"#;
        let request = Request::read(body).expect("a request");
        let crop = Crop {
            x: 0,
            y: 0,
            width: 64,
            height: 64,
        };
        let input = Encoding::new(&request, crop, "bgra", Graph::Vaapi, "")
            .input()
            .join(" ");
        let script = concat!(env!("CARGO_MANIFEST_DIR"), "/../smoke/display-capture.sh");
        let script = fs::read_to_string(script).expect("the script");
        assert!(script.contains(&input), "the script has no `{input}`");
    }
}
