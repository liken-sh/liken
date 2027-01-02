//! The files of the volume, the items that each holds, and what is known of a video: its streams,
//! its marks, and the text of its dialogue.

use super::table::{Row, Statement, Stored, Table, rows_of};
use crate::cells;

pub static FILES: Table = Table::new(
    "files",
    &["path"],
    &[
        "container",
        "video_codec",
        "audio_codec",
        "width",
        "height",
        "size_bytes",
        "duration_ms",
        "bitrate",
        "probed",
        "trickplay",
        "present",
        "type",
        "role",
        "language",
        "modified",
        "arrived",
        "credits_chapter_ms",
        "intro_chapter_start_ms",
        "intro_chapter_end_ms",
        "dialogue",
        "events",
        "faceless_tail_ms",
    ],
    Some("file:"),
);
pub static FILE_ITEMS: Table = Table::new(
    "file_items",
    &["path", "item"],
    &["part", "parts"],
    Some("link:"),
);
pub static STREAMS: Table = Table::new(
    "streams",
    &["path", "ordinal"],
    &[
        "kind",
        "codec",
        "profile",
        "width",
        "height",
        "depth",
        "frame_rate",
        "color_primaries",
        "color_transfer",
        "color_space",
        "dolby_vision",
        "channels",
        "layout",
        "sample_rate",
        "bitrate",
        "language",
        "title",
        "is_default",
        "forced",
        "present",
        "events",
        "image_canvas_height",
        "image_line_height",
        "image_ink_bottom",
        "active_left",
        "active_top",
        "active_width",
        "active_height",
    ],
    None,
);
pub static MARKS: Table = Table::new(
    "marks",
    &["path", "ordinal"],
    &["kind", "start_ms", "end_ms", "source", "confidence"],
    None,
);
pub static DIALOGUE: Table = Table::new(
    "dialogue",
    &["path", "language"],
    &["text", "source", "modified"],
    Some("dialogue:"),
);

/// What kind of file it is, the column `type`.
pub const VIDEO: &str = "video";
pub const AUDIO: &str = "audio";
pub const SUBTITLE: &str = "subtitle";
pub const IMAGE: &str = "image";
pub const METADATA: &str = "metadata";
pub const TILES: &str = "trickplay";
pub const OTHER: &str = "other";

#[derive(Clone, Debug, Default, PartialEq)]
pub struct FileRow {
    pub path: String,
    pub container: String,
    pub video_codec: String,
    pub audio_codec: String,
    pub width: i64,
    pub height: i64,
    pub size_bytes: i64,
    pub duration_ms: i64,
    /// Bits for each second, from the probe.
    pub bitrate: i64,
    /// `modified` as it was when a probe last read the file, 0 where none did, and -1 where a probe
    /// read a file whose `modified` is 0. The probe's gap is where the two differ.
    pub probed: i64,
    pub trickplay: String,
    pub present: bool,
    /// The column `type`.
    pub category: &'static str,
    pub role: &'static str,
    pub language: String,
    pub modified: i64,
    /// From the arrival ledger, and 0 where it has no entry for the file, which is a gap.
    pub arrived: i64,
    pub credits_chapter_ms: i64,
    pub intro_chapter_start_ms: i64,
    pub intro_chapter_end_ms: i64,
    /// When the words of a text subtitle file are spoken, as JSON.
    pub dialogue: String,
    /// How many cues a text subtitle file has. None where the probe counted none.
    pub events: Option<i64>,
    /// Where the last part with no face begins, and 0 for none.
    pub faceless_tail_ms: i64,
    pub items: Vec<FileItem>,
}

/// One item of a file. The part counts from 1, and both numbers are 0 where the file holds the
/// whole item.
#[derive(Clone, Debug, Default, PartialEq)]
pub struct FileItem {
    pub item: String,
    pub part: i64,
    pub parts: i64,
}

impl FileItem {
    pub fn whole(item: &str) -> Self {
        Self {
            item: item.to_owned(),
            part: 0,
            parts: 0,
        }
    }
}

impl FileRow {
    /// The rows of the table `file_items`.
    pub fn links(&self, library: &str) -> Vec<Row> {
        let link = |link: &FileItem| {
            let key = cells![
                library.to_owned(),
                self.path.clone(),
                link.item.clone(),
                link.part,
                link.parts
            ];
            Row::new(&FILE_ITEMS, key)
        };
        self.items.iter().map(link).collect()
    }
}

impl Stored for FileRow {
    fn row(&self, library: &str) -> Row {
        Row::new(
            &FILES,
            cells![
                library.to_owned(),
                self.path.clone(),
                self.container.clone(),
                self.video_codec.clone(),
                self.audio_codec.clone(),
                self.width,
                self.height,
                self.size_bytes,
                self.duration_ms,
                self.bitrate,
                self.probed,
                self.trickplay.clone(),
                self.present,
                self.category.to_owned(),
                self.role.to_owned(),
                self.language.clone(),
                self.modified,
                self.arrived,
                self.credits_chapter_ms,
                self.intro_chapter_start_ms,
                self.intro_chapter_end_ms,
                self.dialogue.clone(),
                self.events,
                self.faceless_tail_ms,
            ],
        )
    }
}

/// One stream of a file, as the probe read it. Each kind leaves the columns of the others at 0.
#[derive(Clone, Debug, Default, PartialEq)]
pub struct StreamRow {
    pub path: String,
    pub ordinal: i64,
    pub kind: String,
    pub codec: String,
    pub profile: String,
    pub width: i64,
    pub height: i64,
    pub depth: i64,
    pub frame_rate: String,
    pub color_primaries: String,
    pub color_transfer: String,
    pub color_space: String,
    pub dolby_vision: bool,
    pub channels: i64,
    pub layout: String,
    pub sample_rate: i64,
    pub bitrate: i64,
    pub language: String,
    pub title: String,
    pub default: bool,
    pub forced: bool,
    pub present: bool,
    /// None where the probe counted none, which is not a count of 0.
    pub events: Option<i64>,
    /// The measurement of a subtitle stream of pictures, in rows of its canvas.
    pub image_canvas_height: Option<i64>,
    pub image_line_height: Option<i64>,
    pub image_ink_bottom: Option<i64>,
    /// The part of a picture without black bars, in its pixels.
    pub active_left: Option<i64>,
    pub active_top: Option<i64>,
    pub active_width: Option<i64>,
    pub active_height: Option<i64>,
}

impl Stored for StreamRow {
    fn row(&self, library: &str) -> Row {
        Row::new(
            &STREAMS,
            cells![
                library.to_owned(),
                self.path.clone(),
                self.ordinal,
                self.kind.clone(),
                self.codec.clone(),
                self.profile.clone(),
                self.width,
                self.height,
                self.depth,
                self.frame_rate.clone(),
                self.color_primaries.clone(),
                self.color_transfer.clone(),
                self.color_space.clone(),
                self.dolby_vision,
                self.channels,
                self.layout.clone(),
                self.sample_rate,
                self.bitrate,
                self.language.clone(),
                self.title.clone(),
                self.default,
                self.forced,
                self.present,
                self.events,
                self.image_canvas_height,
                self.image_line_height,
                self.image_ink_bottom,
                self.active_left,
                self.active_top,
                self.active_width,
                self.active_height,
            ],
        )
    }
}

/// The streams of each file that has one in the list, as one set for each file.
pub fn replace_streams(library: &str, streams: &[StreamRow]) -> Vec<Statement> {
    streams
        .chunk_by(|one, next| one.path == next.path)
        .flat_map(|of_a_file| {
            STREAMS.replace(library, &of_a_file[0].path, rows_of(library, of_a_file))
        })
        .collect()
}

/// A part of a video, such as its intro. An end that is None is that of the file.
#[derive(Clone, Debug, Default, PartialEq)]
pub struct MarkRow {
    pub path: String,
    pub ordinal: i64,
    pub kind: String,
    pub start: Option<i64>,
    pub end: Option<i64>,
    pub source: String,
    /// How sure the titles model was, from 0 to 1. None for every other source.
    pub confidence: Option<f64>,
}

impl Stored for MarkRow {
    fn row(&self, library: &str) -> Row {
        Row::new(
            &MARKS,
            cells![
                library.to_owned(),
                self.path.clone(),
                self.ordinal,
                self.kind.clone(),
                self.start,
                self.end,
                self.source.clone(),
                self.confidence,
            ],
        )
    }
}

/// The marks of every video in the list, with the ordinals from 0 on. A video loses those that it has
/// beyond its new ones. An ordinal below 0 is a mark that another program made from what it found, such
/// as an estimate, so it stays.
pub fn replace_marks(library: &str, files: &[FileRow], marks: &[MarkRow]) -> Vec<Statement> {
    videos(files)
        .flat_map(|video| {
            let own: Vec<&MarkRow> = marks
                .iter()
                .filter(|mark| mark.path == video.path)
                .collect();
            let others = Statement::new(
                "DELETE FROM marks WHERE library = ? AND path = ? AND ordinal >= ?",
                cells![library.to_owned(), video.path.clone(), own.len() as i64],
            );
            std::iter::once(others)
                .chain(own.into_iter().map(|mark| mark.row(library).into()))
                .collect::<Vec<_>>()
        })
        .collect()
}

/// The videos of a list.
pub fn videos(files: &[FileRow]) -> impl Iterator<Item = &FileRow> {
    files.iter().filter(|file| file.category == VIDEO)
}

/// Where the text of a dialogue is from.
pub const FROM_SIDECAR: &str = "sidecar";
pub const FROM_TRACK: &str = "track";

/// The words spoken in a video in one language, as a text file on the volume.
#[derive(Clone, Debug, Default, PartialEq)]
pub struct DialogueRow {
    pub path: String,
    pub language: String,
    /// The file with the text, relative to the root, and its own modified time.
    pub text: String,
    /// [`FROM_SIDECAR`] or [`FROM_TRACK`].
    pub source: &'static str,
    pub modified: i64,
}

impl Stored for DialogueRow {
    fn row(&self, library: &str) -> Row {
        Row::new(
            &DIALOGUE,
            cells![
                library.to_owned(),
                self.path.clone(),
                self.language.clone(),
                self.text.clone(),
                self.source.to_owned(),
                self.modified,
            ],
        )
    }
}

/// The texts of every video in the list, as one set for each.
pub fn replace_dialogue(library: &str, files: &[FileRow], texts: &[DialogueRow]) -> Vec<Statement> {
    videos(files)
        .flat_map(|video| {
            let own = texts.iter().filter(|text| text.path == video.path);
            DIALOGUE.replace(
                library,
                &video.path,
                own.map(|text| text.row(library)).collect(),
            )
        })
        .collect()
}
