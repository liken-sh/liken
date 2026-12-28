//! `GET /overview`: the whole session at a glance, with one value for each
//! second.
//!
//! [`Tracks`] has how loud each track was, and [`Notes`] which keys were
//! down. The recorder also appends both to a [`journal`](crate::journal) in
//! the outbox, so they survive a restart. The archive keeps that file, because
//! a program that opens an old session needs it at once, and reading all of the
//! audio takes minutes.

mod notes;
mod tracks;

use std::io::{self, Write};
use std::sync::{Mutex, MutexGuard, PoisonError};

use serde::{Deserialize, Serialize};

pub use notes::Notes;
pub use tracks::Tracks;

/// The name of the journal in the session's outbox directory.
pub const FILE_NAME: &str = "overview.jsonl";

/// One line of the journal. A later line of the same second replaces an
/// earlier one.
#[derive(Clone, Debug, Deserialize, PartialEq, Serialize)]
#[serde(rename_all = "camelCase", deny_unknown_fields)]
pub enum Line {
    Tracks {
        second: u32,
        peaks: Vec<Option<f64>>,
        means: Vec<Option<f64>>,
    },
    Notes {
        second: u32,
        instrument: String,
        channel: u8,
        /// Each note, and for how many milliseconds of this second it was
        /// down.
        down: Vec<(u8, u16)>,
    },
}

/// Takes a lock that no thread holds for longer than it needs to copy some
/// memory.
pub(crate) fn lock<T>(mutex: &Mutex<T>) -> MutexGuard<'_, T> {
    mutex.lock().unwrap_or_else(PoisonError::into_inner)
}

/// Writes the document. It copies one track or one channel at a time, so a
/// client that reads slowly never holds a lock, and never needs much memory.
pub fn write(
    out: &mut impl Write,
    names: &[String],
    tracks: &Mutex<Tracks>,
    notes: &Mutex<Notes>,
) -> io::Result<()> {
    let (seconds, gaps, tracks_until) = {
        let tracks = lock(tracks);
        (tracks.seconds(), tracks.gaps().to_vec(), tracks.until())
    };
    out.write_all(b"{\"from\":0,\"tracks\":[")?;
    for (index, name) in names.iter().enumerate() {
        let (peaks, means) = lock(tracks).copy(index, seconds);
        write!(out, "{}{{\"name\":", comma(index))?;
        serde_json::to_writer(&mut *out, name)?;
        out.write_all(b",\"peaks\":")?;
        serde_json::to_writer(&mut *out, &peaks)?;
        out.write_all(b",\"means\":")?;
        serde_json::to_writer(&mut *out, &means)?;
        out.write_all(b"}")?;
    }
    out.write_all(b"],\"instruments\":[")?;
    let instruments = lock(notes).instruments().to_vec();
    for (index, name) in instruments.iter().enumerate() {
        write!(out, "{}{{\"name\":", comma(index))?;
        serde_json::to_writer(&mut *out, name)?;
        out.write_all(b",\"channels\":[")?;
        let channels = lock(notes).channels(index);
        for (position, channel) in channels.into_iter().enumerate() {
            let rows = lock(notes).copy(index, channel);
            write!(
                out,
                "{}{{\"channel\":{channel},\"seconds\":",
                comma(position)
            )?;
            serde_json::to_writer(&mut *out, &rows)?;
            out.write_all(b"}")?;
        }
        out.write_all(b"]}")?;
    }
    out.write_all(b"],\"gaps\":")?;
    serde_json::to_writer(&mut *out, &gaps)?;
    let until = [tracks_until, lock(notes).until()].into_iter().flatten();
    if let Some(until) = until.min() {
        write!(out, ",\"until\":{until}")?;
    }
    out.write_all(b"}\n")
}

fn comma(index: usize) -> &'static str {
    if index == 0 { "" } else { "," }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::gaps::{Cause, Gap};
    use serde_json::{Value, json};

    pub const EXAMPLE: &str = include_str!("../testdata/overview.json");

    #[test]
    fn the_example_of_the_journal_is_what_the_recorder_writes() {
        for line in include_str!("../testdata/overview.jsonl").lines() {
            let read: Line = serde_json::from_str(line).unwrap();
            assert_eq!(serde_json::to_string(&read).unwrap(), line);
        }
    }

    /// Four seconds of two tracks at 1000 Hz, with half a second missing.
    fn tracks() -> Tracks {
        let mut tracks = Tracks::new(2);
        let gap = Gap {
            offset: 1500,
            frames: 500,
            cause: Cause::Overrun,
            exact: true,
        };
        tracks.begin(0, 1000, &[]);
        let mut hear = |offset, first: f32, second: f32| {
            let samples: Vec<f32> = [vec![first; 500], vec![second; 500]].concat();
            tracks.hear(offset, 1000, 500, &samples);
        };
        hear(0, 0.5, 0.0);
        hear(500, 0.0, 0.0);
        hear(1000, 0.1, 0.0);
        hear(gap.end(), 1.0, -0.25);
        tracks
    }

    fn notes() -> Notes {
        let mut notes = Notes::new(vec!["synth".into(), "pads".into()]);
        notes.press(0, 0, 1, 60, 500);
        notes.press(0, 0, 1, 64, 750);
        notes.release(0, 0, 1, 60, 1200);
        notes.press(0, 0, 10, 36, 2000);
        notes.release(0, 0, 10, 36, 2000);
        notes.advance(2100);
        notes
    }

    fn document(tracks: Tracks, notes: Notes) -> String {
        let names = ["kick".to_owned(), "vocal".to_owned()];
        let mut out = Vec::new();
        write(&mut out, &names, &Mutex::new(tracks), &Mutex::new(notes)).unwrap();
        String::from_utf8(out).unwrap()
    }

    #[test]
    fn the_example_is_what_the_recorder_writes() {
        assert_eq!(document(tracks(), notes()), EXAMPLE);
        let value: Value = serde_json::from_str(EXAMPLE).unwrap();
        assert_eq!(value["gaps"], json!([[1, 1]]));
    }

    #[test]
    fn a_later_recorder_restores_the_overview_and_goes_on() {
        let mut lines = Vec::new();
        let (mut before, mut played) = (tracks(), notes());
        lines.extend(before.unsaved());
        lines.extend(played.unsaved());
        let (mut tracks, mut notes) = (
            Tracks::new(2),
            Notes::new(vec!["synth".into(), "pads".into()]),
        );
        let gaps = [Gap {
            offset: 1500,
            frames: 500,
            cause: Cause::Overrun,
            exact: true,
        }];
        tracks.begin(2500, 1000, &gaps);
        for line in &lines {
            let json = serde_json::to_string(line).unwrap();
            let line = serde_json::from_str(&json).unwrap();
            tracks.restore(&line);
            notes.restore(&line);
        }
        assert_eq!(document(tracks, notes), EXAMPLE);
    }

    #[test]
    fn a_session_too_long_for_the_memory_says_where_the_overview_ends() {
        let mut tracks = Tracks::new(1).with_room_for(2);
        for second in 0..3 {
            tracks.hear(second * 10, 10, 10, &[0.5; 10]);
        }
        let mut notes = Notes::new(vec!["synth".into()]).with_room_for(2);
        notes.press(0, 0, 1, 60, 0);
        notes.advance(9000);
        let value: Value = serde_json::from_str(&document(tracks, notes)).unwrap();
        assert_eq!(value["until"], json!(2));
        assert_eq!(value["tracks"][0]["peaks"], json!([-6.0, -6.0]));
        let seconds = &value["instruments"][0]["channels"][0]["seconds"];
        assert_eq!(*seconds, json!([[0, [[60, 1000]]], [1, [[60, 1000]]]]));
    }
}
