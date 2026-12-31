//! `chords.yaml`, the chords of a session that is in the archive, beside `session.yaml`.

use std::io::{self, Write};

use serde::Deserialize;

use super::folder::Folder;
use super::scalar::scalar;
use super::stretch::Placed;
use crate::summary::CHORDS_FILE_NAME;

const EXPLANATION: &str = "\
# The chords that recording-operator heard in the tracks of this session.
# offsetFrames counts the samples from the start of every file, and offset
# is the same as hours, minutes, and seconds. Between two chords, nothing
# played or the name wasn't sure. A name with a 5, as in A5, is a chord
# whose third wasn't clear.
";

/// What this program needs of `session.yaml`.
#[derive(Clone, Debug, Default, Deserialize, PartialEq)]
#[serde(default, rename_all = "camelCase")]
pub struct Session {
    pub recording: String,
    pub uid: String,
    pub sample_rate: u32,
    pub frames: u64,
}

/// A name of `spec.chords.inputs` with the tracks that have its sound.
#[derive(Clone, Debug, PartialEq)]
pub struct Input {
    pub name: String,
    pub tracks: Vec<String>,
}

pub struct ChordFile {
    pub session: Session,
    pub model: String,
    pub inputs: Vec<(Input, Vec<Placed>)>,
}

impl ChordFile {
    /// Returns the file, with one line for each chord, so that a person can read it, and grep too.
    pub fn text(&self) -> String {
        let session = &self.session;
        let mut text = format!(
            "{EXPLANATION}recording: {}\nuid: {}\nsampleRate: {}\nframes: {}\nmodel: {}\ninputs:\n",
            scalar(&session.recording),
            scalar(&session.uid),
            session.sample_rate,
            session.frames,
            scalar(&self.model),
        );
        for (input, chords) in &self.inputs {
            text += &format!("- name: {}\n  tracks:\n", scalar(&input.name));
            for track in &input.tracks {
                text += &format!("  - {}\n", scalar(track));
            }
            // A gap in the file says the same as a chord without a name.
            let mut named = chords
                .iter()
                .filter_map(|chord| Some((chord.name?, chord)))
                .peekable();
            if named.peek().is_none() {
                text += "  chords: []\n";
                continue;
            }
            text += "  chords:\n";
            for (name, chord) in named {
                text += &format!(
                    "  - {{offset: {}, offsetFrames: {}, length: {}, lengthFrames: {}, chord: {}}}\n",
                    self.time(chord.from),
                    chord.from,
                    self.time(chord.frames),
                    chord.frames,
                    scalar(name)
                );
            }
        }
        text
    }

    /// Writes a number of frames as `session.yaml` does.
    fn time(&self, frames: i64) -> String {
        let rate = i64::from(self.session.sample_rate);
        let seconds = frames / rate;
        let milliseconds = frames % rate * 1000 / rate;
        let (hours, minutes) = (seconds / 3600, seconds / 60 % 60);
        format!("{hours}:{minutes:02}:{:02}.{milliseconds:03}", seconds % 60)
    }

    /// Gives the file its name only when the archive has all of it.
    pub fn write(&self, folder: &Folder) -> io::Result<()> {
        let partial = format!(".{CHORDS_FILE_NAME}.partial");
        let mut file = folder.create(&partial)?;
        file.write_all(self.text().as_bytes())?;
        file.sync_all()?;
        folder.rename(&partial, CHORDS_FILE_NAME)
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    /// The operator's tests, and the ones of the summary, read the same example.
    #[test]
    fn the_example_of_a_chord_file() {
        let input = |name: &str, tracks: &[&str]| Input {
            name: name.into(),
            tracks: tracks.iter().map(|&track| track.into()).collect(),
        };
        let chord = |name, from, frames| Placed { name, from, frames };
        let file = ChordFile {
            session: Session {
                recording: "tuesday-practice".into(),
                uid: "6f1c8a52-3f0e-4c5b-9a57-0d5b8f0c7e21".into(),
                sample_rate: 48000,
                frames: 354_780_000,
            },
            model: "own-1".into(),
            inputs: vec![
                (
                    input("vocal", &["vocal"]),
                    vec![
                        chord(Some("Am"), 3_000_000, 96_000),
                        chord(Some("C/G"), 3_096_000, 96_000),
                        chord(None, 3_192_000, 96_000),
                    ],
                ),
                (
                    input("drums", &["kick", "overhead-left", "overhead-right"]),
                    vec![],
                ),
            ],
        };
        assert_eq!(file.text(), include_str!("../../testdata/chords.yaml"));
    }
}
