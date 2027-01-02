//! The answer of ffprobe, as the record of the ledger and as the stream details of the `.nfo` file.

use std::borrow::Cow;
use std::fmt;

use nfo::{AudioStream, FileInfo, SubtitleStream, VideoStream};
use serde::Deserialize;
use serde::de::{Deserializer, IgnoredAny, MapAccess, Visitor};
use volume::ledger::{Chapter, Probe, StreamColor};

use crate::catalog::files::{AUDIO, IMAGE, SUBTITLE, VIDEO};

/// The kind of a stream that is no picture, no sound, and no subtitle.
const DATA: &str = "data";

/// The side data of a video with Dolby Vision.
const DOLBY_VISION: &str = "DOVI configuration record";

/// The record of an answer. The path, the time, the size, and the modification time are the caller's.
pub fn read(answer: &[u8]) -> Result<Probe, serde_json::Error> {
    let answer: Answer = serde_json::from_str(&text(answer))?;
    Ok(answer.record())
}

/// A title in an old encoding is not UTF-8, and ffprobe writes its bytes as they are. Each byte that
/// can't be read is one mark.
fn text(answer: &[u8]) -> Cow<'_, str> {
    if let Ok(text) = str::from_utf8(answer) {
        return text.into();
    }
    let mut text = String::with_capacity(answer.len());
    for chunk in answer.utf8_chunks() {
        text.push_str(chunk.valid());
        text.extend(chunk.invalid().iter().map(|_| char::REPLACEMENT_CHARACTER));
    }
    text.into()
}

/// Reads a part that is `null` as one that is not there.
fn or_default<'de, D: Deserializer<'de>, T: Deserialize<'de> + Default>(
    from: D,
) -> Result<T, D::Error> {
    Option::deserialize(from).map(Option::unwrap_or_default)
}

#[derive(Default, Deserialize)]
#[serde(default)]
struct Answer {
    #[serde(deserialize_with = "or_default")]
    streams: Vec<Stream>,
    #[serde(deserialize_with = "or_default")]
    chapters: Vec<ChapterAnswer>,
    #[serde(deserialize_with = "or_default")]
    format: Format,
}

#[derive(Default, Deserialize)]
#[serde(default)]
struct Format {
    duration: String,
    bit_rate: String,
}

#[derive(Default, Deserialize)]
#[serde(default)]
struct ChapterAnswer {
    start_time: String,
    end_time: String,
    #[serde(deserialize_with = "or_default")]
    tags: Tags,
}

#[derive(Default, Deserialize)]
#[serde(default)]
struct Stream {
    codec_type: String,
    codec_name: String,
    profile: String,
    width: i64,
    height: i64,
    pix_fmt: String,
    bits_per_raw_sample: String,
    avg_frame_rate: String,
    r_frame_rate: String,
    color_primaries: String,
    color_transfer: String,
    color_space: String,
    channels: i64,
    channel_layout: String,
    sample_rate: String,
    bit_rate: String,
    duration: String,
    #[serde(deserialize_with = "or_default")]
    disposition: Disposition,
    #[serde(deserialize_with = "or_default")]
    side_data_list: Vec<SideData>,
    #[serde(deserialize_with = "or_default")]
    tags: Tags,
}

#[derive(Default, Deserialize)]
#[serde(default)]
struct Disposition {
    default: i64,
    forced: i64,
    attached_pic: i64,
}

#[derive(Default, Deserialize)]
#[serde(default)]
struct SideData {
    side_data_type: String,
}

/// The tags of a stream or a chapter. Containers write their names in any case.
///
/// The header of a Matroska stream has no bit rate. mkvmerge writes it in the tag `BPS`, and the
/// number of the frames beside it. Its older releases add `-eng` to both names.
#[derive(Default)]
struct Tags {
    language: String,
    title: String,
    rate: String,
    rate_in_english: String,
    frames: String,
    frames_in_english: String,
}

impl Tags {
    fn named(&mut self, name: &str) -> Option<&mut String> {
        let tags = [
            ("language", &mut self.language),
            ("title", &mut self.title),
            ("BPS", &mut self.rate),
            ("BPS-eng", &mut self.rate_in_english),
            ("NUMBER_OF_FRAMES", &mut self.frames),
            ("NUMBER_OF_FRAMES-eng", &mut self.frames_in_english),
        ];
        tags.into_iter()
            .find(|(tag, _)| tag.eq_ignore_ascii_case(name))
            .map(|(_, value)| value)
    }
}

impl<'de> Deserialize<'de> for Tags {
    fn deserialize<D: Deserializer<'de>>(from: D) -> Result<Self, D::Error> {
        struct Read;

        impl<'de> Visitor<'de> for Read {
            type Value = Tags;

            fn expecting(&self, text: &mut fmt::Formatter) -> fmt::Result {
                text.write_str("the tags of a stream")
            }

            fn visit_map<A: MapAccess<'de>>(self, mut map: A) -> Result<Tags, A::Error> {
                let mut tags = Tags::default();
                while let Some(name) = map.next_key::<String>()? {
                    match tags.named(&name) {
                        // With a name in two cases, the last one is the value.
                        Some(tag) => *tag = map.next_value()?,
                        None => drop(map.next_value::<IgnoredAny>()?),
                    }
                }
                Ok(tags)
            }
        }

        from.deserialize_map(Read)
    }
}

impl Answer {
    fn record(self) -> Probe {
        let mut duration = decimal(&self.format.duration);
        if duration == 0.0 {
            // Some containers have no duration of their own.
            let video = self
                .streams
                .iter()
                .find(|stream| stream.codec_type == VIDEO);
            duration = video
                .map(|video| decimal(&video.duration))
                .unwrap_or_default();
        }
        let chapter = |chapter: ChapterAnswer| Chapter {
            start: decimal(&chapter.start_time),
            end: decimal(&chapter.end_time),
            title: chapter.tags.title,
        };
        Probe {
            duration,
            bitrate: whole(&self.format.bit_rate),
            counted: true,
            streams: self.streams.into_iter().map(Stream::record).collect(),
            chapters: self.chapters.into_iter().map(chapter).collect(),
            ..Probe::default()
        }
    }
}

impl Stream {
    fn record(self) -> volume::ledger::Stream {
        let kind = self.kind();
        let mut stream = volume::ledger::Stream {
            kind: kind.to_owned(),
            depth: self.depth(kind),
            sample_rate: small(&self.sample_rate),
            bitrate: self.bitrate(),
            default: self.disposition.default == 1,
            forced: self.disposition.forced == 1,
            width: self.width,
            height: self.height,
            channels: self.channels,
            ..Default::default()
        };
        if kind == SUBTITLE {
            stream.events = self.events();
        }
        if kind == VIDEO {
            stream.frame_rate = self.frame_rate().to_owned();
            stream.dolby_vision = self
                .side_data_list
                .iter()
                .any(|side| side.side_data_type == DOLBY_VISION);
            stream.color = StreamColor {
                primaries: self.color_primaries,
                transfer: self.color_transfer,
                space: self.color_space,
            };
        }
        volume::ledger::Stream {
            codec: self.codec_name,
            profile: self.profile,
            layout: self.channel_layout,
            language: self.tags.language,
            title: self.tags.title,
            ..stream
        }
    }

    /// The kind of the stream. The cover of an album is an image, so a file of music has no video.
    fn kind(&self) -> &'static str {
        match self.codec_type.as_str() {
            "video" if self.disposition.attached_pic == 1 => IMAGE,
            "video" => VIDEO,
            "audio" => AUDIO,
            "subtitle" => SUBTITLE,
            _ => DATA,
        }
    }

    /// The bits of a sample. Where ffprobe has none, the format of the pixels says it for a picture.
    fn depth(&self, kind: &str) -> i64 {
        match small(&self.bits_per_raw_sample) {
            0 if kind != VIDEO && kind != IMAGE => 0,
            0 if self.pix_fmt.contains("10") => 10,
            0 if self.pix_fmt.contains("12") => 12,
            0 => 8,
            depth => depth,
        }
    }

    fn frame_rate(&self) -> &str {
        let rates = [&self.avg_frame_rate, &self.r_frame_rate];
        rates
            .into_iter()
            .find(|rate| !rate.is_empty() && *rate != "0/0")
            .map_or("", String::as_str)
    }

    fn bitrate(&self) -> i64 {
        let rates = [&self.bit_rate, &self.tags.rate, &self.tags.rate_in_english];
        rates
            .into_iter()
            .map(|rate| whole(rate))
            .find(|rate| *rate > 0)
            .unwrap_or_default()
    }

    /// How many events a subtitle stream has. None where no tag says it, because 0 is the count of
    /// an empty track.
    fn events(&self) -> Option<i64> {
        let count = if self.tags.frames.is_empty() {
            &self.tags.frames_in_english
        } else {
            &self.tags.frames
        };
        count.trim().parse().ok().filter(|count| *count >= 0)
    }
}

/// ffprobe writes a number as text, and `N/A` for one that it doesn't know. That is a 0 here.
fn decimal(value: &str) -> f64 {
    value
        .trim()
        .parse()
        .ok()
        .filter(|number: &f64| number.is_finite() && *number > 0.0)
        .unwrap_or_default()
}

fn whole(value: &str) -> i64 {
    value.trim().parse().unwrap_or(0_i64).max(0)
}

/// A number that is never large, such as a sample rate. A larger one is a 0.
fn small(value: &str) -> i64 {
    i64::from(value.trim().parse().unwrap_or(0_i32).max(0))
}

/// The stream details of the `.nfo` file: each video, audio, and subtitle stream.
pub fn file_info(record: &Probe) -> FileInfo {
    let mut info = FileInfo::default();
    for stream in &record.streams {
        match stream.kind.as_str() {
            VIDEO => info.video.push(VideoStream {
                codec: stream.codec.clone(),
                aspect: aspect(stream.width, stream.height),
                width: stream.width,
                height: stream.height,
                seconds: (record.duration + 0.5) as i64,
                hdr_type: hdr_type(stream).to_owned(),
            }),
            AUDIO => info.audio.push(AudioStream {
                codec: stream.codec.clone(),
                channels: stream.channels,
                language: stream.language.clone(),
            }),
            SUBTITLE => info.subtitles.push(SubtitleStream {
                language: stream.language.clone(),
            }),
            _ => {}
        }
    }
    info
}

/// The width over the height, as Kodi writes it.
fn aspect(width: i64, height: i64) -> String {
    if width <= 0 || height <= 0 {
        return String::new();
    }
    format!("{:.2}", width as f64 / height as f64)
}

/// Kodi's word for the kind of HDR. A video with Dolby Vision has HDR10 below it, so Dolby Vision is
/// first.
fn hdr_type(stream: &volume::ledger::Stream) -> &'static str {
    match stream.color.transfer.as_str() {
        _ if stream.dolby_vision => "dolbyvision",
        "smpte2084" => "hdr10",
        "arib-std-b67" => "hlg",
        _ => "",
    }
}

#[cfg(test)]
mod tests {
    use volume::Ledger;
    use volume::Time;

    use super::*;
    use crate::probe::chapters;
    use crate::recorded;
    use crate::subtitles::Span;

    #[derive(Deserialize)]
    struct Case {
        answer: String,
        failed: bool,
        ledger: String,
        element: String,
        credits: i64,
        intro: Span,
    }

    #[test]
    fn an_answer_reads_as_recorded() {
        recorded::each("probe/answers.jsonl", |case: Case| {
            let record = read(case.answer.as_bytes());
            assert_eq!(
                record.is_err(),
                case.failed,
                "{record:?} of {}",
                case.answer
            );
            let Ok(record) = record else { return };
            assert_eq!(
                nfo::file_info_element(&file_info(&record)),
                case.element,
                "{}",
                case.answer
            );
            assert_eq!(chapters::credits(&record), case.credits, "{}", case.answer);
            assert_eq!(chapters::intro(&record), case.intro, "{}", case.answer);
            // 2027-01-02T03:04:05Z
            let at = Time::from_unix(1_798_859_045);
            let probes = vec![Probe {
                path: "film.mkv".to_owned(),
                at,
                ..record
            }];
            assert_eq!(
                Ledger {
                    probes,
                    ..Ledger::default()
                }
                .to_yaml(),
                case.ledger,
                "{}",
                case.answer
            );
        });
    }

    #[test]
    fn each_byte_that_is_not_utf_8_is_one_mark() {
        let record = read(b"{\"streams\":[{\"tags\":{\"title\":\"a\xe3\x83b\"}}]}").unwrap();

        assert_eq!(record.streams[0].title, "a\u{fffd}\u{fffd}b");
    }
}
