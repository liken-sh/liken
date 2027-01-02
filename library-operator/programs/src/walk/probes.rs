//! What the probe wrote about a file, as the columns of its row and the rows of its streams.

use std::path::Path;

use volume::identity::{identity_of, lazy_change_time};
use volume::ledger::{Probe, Speech, Stream};

use super::listing::name_of;
use super::reading::{Reading, describe};
use crate::catalog::files::{AUDIO, FileRow, StreamRow, VIDEO};
use crate::probe::chapters::{credits, intro};
use crate::subtitles::Span;
use crate::subtitles::quiet::Dialogue;

/// The column `probed` of a file that the probe has to read. The gap is where it differs from the
/// modified time, which some release groups set to 0.
fn unread(modified: i64) -> i64 {
    if modified == 0 { -1 } else { 0 }
}

impl Reading<'_> {
    /// Fills the row from the record of the probe. Without one, the row keeps what the `.nfo` file
    /// and the name say.
    ///
    /// A record of another size is of an earlier file at this path. The row then takes nothing from
    /// it, and nothing from the `.nfo` file, which somebody wrote for that file too. A record of
    /// another time fills only the column `probed`. A record that lacks something that the probe
    /// writes now is still true, so it fills every column, and the gap is open.
    pub(super) fn fill(&mut self, row: &mut FileRow, record: Option<&Probe>, path: &Path) {
        let Some(record) = record else {
            row.probed = unread(row.modified);
            return;
        };
        let identity = identity_of(record, row.size_bytes, row.modified, lazy_change_time(path));
        let (size_changed, incomplete) = (identity.size_changed, identity.incomplete);
        self.identities.insert(row.path.clone(), identity);
        if size_changed {
            row.probed = unread(row.modified);
            describe(row, &name_of(path), None);
            return;
        }
        row.probed = record.modified;
        if record.modified != row.modified {
            return;
        }
        if incomplete {
            row.probed = unread(row.modified);
        }
        let first = |kind: &str| {
            record
                .streams
                .iter()
                .find(|stream| stream.kind == kind)
                .cloned()
                .unwrap_or_default()
        };
        let video = first(VIDEO);
        row.bitrate = record.bitrate;
        row.duration_ms = (record.duration * 1000.0).round() as i64;
        row.video_codec = video.codec;
        (row.width, row.height) = (video.width, video.height);
        row.audio_codec = first(AUDIO).codec;
        row.credits_chapter_ms = credits(record);
        let intro = intro(record);
        (row.intro_chapter_start_ms, row.intro_chapter_end_ms) = (intro.start, intro.end);
        row.dialogue = record.dialogue.as_ref().map(column_of).unwrap_or_default();
        row.events = record.events;
        // An earlier version of the measurement can be wrong, and then the player puts the
        // subtitles where the disc had them.
        let measured = !record.earlier_images();
        let streams = (0..)
            .zip(&record.streams)
            .map(|(ordinal, stream)| row_of(&row.path, ordinal, stream, measured));
        self.rows.streams.extend(streams);
    }
}

/// The dialogue of a file as its column has it.
fn column_of(speech: &Speech) -> String {
    let gaps = speech.gaps.iter().map(|gap| Span {
        start: gap.start,
        end: gap.end,
    });
    let dialogue = Dialogue {
        first: speech.first,
        last: speech.last,
        gaps: gaps.collect(),
    };
    serde_json::to_string(&dialogue).unwrap_or_default()
}

fn row_of(path: &str, ordinal: i64, stream: &Stream, measured: bool) -> StreamRow {
    let image = stream.image.as_ref().filter(|_| measured);
    let area = stream.active_area.as_ref();
    StreamRow {
        path: path.to_owned(),
        ordinal,
        kind: stream.kind.clone(),
        codec: stream.codec.clone(),
        profile: stream.profile.clone(),
        width: stream.width,
        height: stream.height,
        depth: stream.depth,
        frame_rate: stream.frame_rate.clone(),
        color_primaries: stream.color.primaries.clone(),
        color_transfer: stream.color.transfer.clone(),
        color_space: stream.color.space.clone(),
        dolby_vision: stream.dolby_vision,
        channels: stream.channels,
        layout: stream.layout.clone(),
        sample_rate: stream.sample_rate,
        bitrate: stream.bitrate,
        language: stream.language.clone(),
        title: stream.title.clone(),
        default: stream.default,
        forced: stream.forced,
        present: true,
        events: stream.events,
        image_canvas_height: image.map(|image| image.canvas_height),
        image_line_height: image.map(|image| image.line_height),
        image_ink_bottom: image.map(|image| image.ink_bottom),
        active_left: area.map(|area| area.left),
        active_top: area.map(|area| area.top),
        active_width: area.map(|area| area.width),
        active_height: area.map(|area| area.height),
    }
}
