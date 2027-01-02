//! The `fileinfo` element: what a document says about the video file itself.

use crate::case;
use crate::error::Error;
use crate::fields::{Fields, Wanted};
use crate::tokens::{Tokens, allowed};

/// The picture and the sound of a file, from its first video stream and its
/// first audio stream.
#[derive(Clone, Debug, Default, PartialEq, Eq)]
pub struct Stream {
    pub width: i64,
    pub height: i64,
    pub video_codec: String,
    pub audio_codec: String,
    pub duration_ms: i64,
}

impl Stream {
    /// Whether the document said anything about the file.
    pub fn present(&self) -> bool {
        self.width > 0
            || self.height > 0
            || !self.video_codec.is_empty()
            || !self.audio_codec.is_empty()
            || self.duration_ms > 0
    }

    /// The running time in whole seconds.
    pub fn seconds(&self) -> i64 {
        self.duration_ms / 1000
    }

    pub(crate) fn first(fields: &Fields) -> Stream {
        let mut stream = Stream::default();
        if let Some(video) = fields.video.first() {
            stream.width = video.width;
            stream.height = video.height;
            stream.video_codec = case::lower(video.codec.trim());
            let length = video.seconds * 1000.0;
            if length > 0.0 {
                stream.duration_ms = whole_milliseconds(length);
            }
        }
        if let Some(codec) = fields.audio_codecs.first() {
            stream.audio_codec = case::lower(codec.trim());
        }
        stream
    }
}

/// The stream details of a document with any root element. The `.nfo` file
/// beside a video has a `movie` or an `episodedetails` element.
pub fn read_stream(document: &[u8]) -> Result<Stream, Error> {
    let wanted = Wanted {
        root: None,
        elements: &["fileinfo"],
    };
    let fields = wanted.read(&mut Tokens::new(document))?;
    Ok(Stream::first(&fields))
}

// A length that is out of range becomes the smallest number, which every reader
// takes as none.
fn whole_milliseconds(length: f64) -> i64 {
    match length < i64::MAX as f64 {
        true => length as i64,
        false => i64::MIN,
    }
}

// A running time in minutes as seconds.
pub(crate) fn minutes(minutes: i64) -> i64 {
    minutes.max(0).wrapping_mul(60)
}

/// Every stream of a file, as the `fileinfo` element lists them for Kodi and
/// Jellyfin.
#[derive(Clone, Debug, Default, PartialEq, Eq)]
pub struct FileInfo {
    pub video: Vec<VideoStream>,
    pub audio: Vec<AudioStream>,
    pub subtitles: Vec<SubtitleStream>,
}

/// An empty text or a 0 writes no element, except for the codec and the
/// running time.
#[derive(Clone, Debug, Default, PartialEq, Eq)]
pub struct VideoStream {
    pub codec: String,
    pub aspect: String,
    pub width: i64,
    pub height: i64,
    pub seconds: i64,
    pub hdr_type: String,
}

#[derive(Clone, Debug, Default, PartialEq, Eq)]
pub struct AudioStream {
    pub codec: String,
    pub channels: i64,
    pub language: String,
}

#[derive(Clone, Debug, Default, PartialEq, Eq)]
pub struct SubtitleStream {
    pub language: String,
}

/// The `fileinfo` element, indented as a child of the root element.
pub fn file_info_element(info: &FileInfo) -> String {
    let mut streams = String::new();
    for video in &info.video {
        streams += &stream_element(
            "video",
            &[
                Some(("codec", video.codec.clone())),
                filled("aspect", &video.aspect),
                counted("width", video.width),
                counted("height", video.height),
                Some(("durationinseconds", video.seconds.to_string())),
                filled("hdrtype", &video.hdr_type),
            ],
        );
    }
    for audio in &info.audio {
        streams += &stream_element(
            "audio",
            &[
                Some(("codec", audio.codec.clone())),
                counted("channels", audio.channels),
                filled("language", &audio.language),
            ],
        );
    }
    for subtitle in &info.subtitles {
        streams += &stream_element("subtitle", &[filled("language", &subtitle.language)]);
    }
    if !streams.is_empty() {
        streams += "\n    ";
    }
    format!("  <fileinfo>\n    <streamdetails>{streams}</streamdetails>\n  </fileinfo>")
}

type Value = Option<(&'static str, String)>;

fn filled(name: &'static str, value: &str) -> Value {
    (!value.is_empty()).then(|| (name, value.to_owned()))
}

fn counted(name: &'static str, value: i64) -> Value {
    (value != 0).then(|| (name, value.to_string()))
}

fn stream_element(name: &str, values: &[Value]) -> String {
    let mut inner = String::new();
    for (value_name, value) in values.iter().flatten() {
        let value = escaped(value);
        inner += &format!("\n        <{value_name}>{value}</{value_name}>");
    }
    if !inner.is_empty() {
        inner += "\n      ";
    }
    format!("\n      <{name}>{inner}</{name}>")
}

/// The text with every character escaped that has a meaning anywhere in a
/// document. A character that a document can't hold becomes the sign for that.
pub(crate) fn escaped(text: &str) -> String {
    let mut escaped = String::with_capacity(text.len());
    for character in text.chars() {
        match character {
            '"' => escaped += "&#34;",
            '\'' => escaped += "&#39;",
            '&' => escaped += "&amp;",
            '<' => escaped += "&lt;",
            '>' => escaped += "&gt;",
            '\t' => escaped += "&#x9;",
            '\n' => escaped += "&#xA;",
            '\r' => escaped += "&#xD;",
            _ if allowed(character) => escaped.push(character),
            _ => escaped.push(char::REPLACEMENT_CHARACTER),
        }
    }
    escaped
}
