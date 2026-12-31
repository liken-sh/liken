//! `GET /chords` of the chord finder, the chords of one take of a song in layers.
//!
//! `control` asks for them right after the take, and the finder reads its sound from the outbox.
//! It then has all of the sound and the beats of the song, so it names the chords better than
//! while somebody plays.
//!
//! The outbox is mounted read-only, and only the names of chords leave this program. A reader
//! names a session and its tracks, and no name leads out of the outbox.

use std::io::ErrorKind;
use std::path::Path;
use std::sync::Arc;
use std::time::Instant;

use chord_ear::net::Model;
use serde::{Deserialize, Serialize};

use super::count;
use super::folder::Folder;
use super::job::is_name;
use super::stretch::{self, Failure, Grid, Placed};
use super::track::{Fault, Stretch};

/// Far more than anybody plays, and it keeps a sum of places in range.
const LONGEST_TAKE: i64 = 1 << 40;

/// What the inputs of a take can have (`deploy/songs-crd.yaml`).
const MOST_TRACKS: usize = 64;

/// The body of the answer. The places count from the start of the files.
#[derive(Clone, Debug, Deserialize, PartialEq, Serialize)]
#[serde(deny_unknown_fields)]
pub struct TakeAnswer {
    pub chords: Vec<TakeChord>,
}

#[derive(Clone, Debug, Deserialize, PartialEq, Serialize)]
#[serde(deny_unknown_fields)]
pub struct TakeChord {
    /// Absent where something sounds whose name isn't sure.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub name: Option<String>,
    pub from: i64,
    pub frames: i64,
}

/// A take that somebody asks about.
#[derive(Clone, Debug, PartialEq)]
pub struct Question {
    /// The uid of the Recording, which is the name of its directory in the outbox.
    pub uid: String,
    pub stretch: Stretch,
    pub grid: Option<Grid>,
}

/// Why there is no answer, with the status.
#[derive(Debug, PartialEq)]
pub struct NoAnswer {
    pub status: &'static str,
    pub message: String,
}

impl NoAnswer {
    fn missing(message: String) -> Self {
        Self {
            status: "404 Not Found",
            message,
        }
    }

    /// A file that still grows has the end of the take a moment later.
    fn for_now(message: String) -> Self {
        Self {
            status: "503 Service Unavailable",
            message,
        }
    }

    /// `control` doesn't ask again after this one.
    pub fn bug() -> Self {
        Self {
            status: "500 Internal Server Error",
            message: "a bug ended the work on this take, and the log of the chord finder has it"
                .into(),
        }
    }

    pub fn no_outbox() -> Self {
        Self::missing(
            "this chord finder has no outbox, because the Recorder has no spec.layers or the outbox can't be shared"
                .into(),
        )
    }
}

impl Question {
    /// Reads the names and values of a query.
    pub fn read(query: &[(String, String)]) -> Result<Self, String> {
        let value = |name: &str| {
            let mut pairs = query.iter();
            let pair = pairs.find(|pair| pair.0 == name);
            pair.map(|pair| pair.1.as_str())
        };
        let text = |name| value(name).unwrap_or_default();
        let number = |name, least: i64, most: i64| {
            let number = text(name).parse().ok();
            number
                .filter(|number| (least..=most).contains(number))
                .ok_or_else(|| {
                    let text = text(name);
                    format!("{name} is {text:?}, want a number from {least} to {most}")
                })
        };
        let uid = text("recording").to_owned();
        if !is_name(&uid.to_ascii_lowercase()) {
            return Err(format!("recording is {uid:?}, want the uid of a Recording"));
        }
        let tracks = query.iter().filter(|(name, _)| name == "track");
        let tracks: Vec<String> = tracks.map(|(_, track)| track.clone()).collect();
        if tracks.is_empty() || tracks.len() > MOST_TRACKS {
            let count = tracks.len();
            return Err(format!(
                "there are {count} values of track, want 1 to {MOST_TRACKS}"
            ));
        }
        if !tracks.iter().all(|track| is_name(track)) {
            return Err(format!("track is {tracks:?}, want the names of tracks"));
        }
        let rate = number("rate", 8000, 192_000)?;
        let stretch = Stretch {
            tracks,
            rate: rate as u32,
            from: number("from", 0, LONGEST_TAKE)? as u64,
            frames: number("frames", 1, LONGEST_TAKE)? as u64,
        };
        let has_grid = ["beat", "beatFrames", "beats"]
            .into_iter()
            .any(|name| value(name).is_some());
        let grid = if has_grid {
            // 20 to 1000 beats a minute.
            let sensible = rate as f64 * 0.06..=rate as f64 * 3.0;
            let length = text("beatFrames").parse().ok();
            Some(Grid {
                length: length.filter(|length| sensible.contains(length)).ok_or_else(|| {
                    let text = text("beatFrames");
                    format!("beatFrames is {text:?}, want the length of a beat from 0.06 to 3 seconds in frames")
                })?,
                first: number("beat", -LONGEST_TAKE, LONGEST_TAKE)?,
                meter: number("beats", 1, 64)? as u32,
            })
        } else {
            None
        };
        Ok(Self { uid, stretch, grid })
    }

    pub fn answer(
        &self,
        outbox: &Path,
        model: &Arc<Model>,
        goes_on: impl Fn() -> bool,
    ) -> Result<TakeAnswer, NoAnswer> {
        let began = Instant::now();
        let outbox = Folder::open(outbox)
            .map_err(|error| NoAnswer::for_now(format!("opening the outbox: {error}")))?;
        let session = outbox.folder(&self.uid).map_err(|error| {
            let message = format!("opening the session {}: {error}", self.uid);
            match error.kind() {
                ErrorKind::NotFound => NoAnswer::missing(message),
                _ => NoAnswer::for_now(message),
            }
        })?;
        let chords = stretch::chords(&session, &self.stretch, self.grid, model, goes_on);
        let chords = chords.map_err(|failure| match failure {
            Failure::Track(error) => match &error.fault {
                Fault::NoTrack(_) => NoAnswer::missing(error.to_string()),
                Fault::Volume(cause) if cause.kind() == ErrorKind::NotFound => {
                    NoAnswer::missing(error.to_string())
                }
                _ => NoAnswer::for_now(error.to_string()),
            },
            Failure::Ear(message) => NoAnswer::for_now(message),
            Failure::Stopped => NoAnswer::for_now("the client is gone".into()),
        })?;
        let seconds = self.stretch.frames as f64 / f64::from(self.stretch.rate);
        eprintln!(
            "chords: found {} in a take of {seconds:.0} s in {:.3} s",
            count(chords.len(), "chord"),
            began.elapsed().as_secs_f64()
        );
        Ok(TakeAnswer {
            chords: settled(&chords, self.stretch.rate),
        })
    }
}

/// Leaves out what isn't sure for less than a second. That is most often the ring of two chords at
/// a change.
fn settled(chords: &[Placed], rate: u32) -> Vec<TakeChord> {
    let is_settled = |chord: &&Placed| chord.name.is_some() || chord.frames >= i64::from(rate);
    let taken = |chord: &Placed| TakeChord {
        name: chord.name.map(str::to_owned),
        from: chord.from,
        frames: chord.frames,
    };
    chords.iter().filter(is_settled).map(taken).collect()
}

#[cfg(test)]
mod tests {
    use super::*;

    /// The ear isn't sure for a moment at many changes. That is no chord of its own.
    #[test]
    fn a_moment_without_a_sure_name_is_left_out() {
        let chord = |name, from, frames| Placed { name, from, frames };
        let heard = [
            chord(Some("Am"), 0, 32000),
            chord(None, 32000, 8000),
            chord(Some("F"), 40000, 16000),
            chord(None, 64000, 16000),
            chord(Some("C"), 80000, 8000),
        ];
        let answer = TakeAnswer {
            chords: settled(&heard, 16000),
        };
        assert_eq!(
            serde_json::to_string(&answer).unwrap(),
            concat!(
                r#"{"chords":[{"name":"Am","from":0,"frames":32000},"#,
                r#"{"name":"F","from":40000,"frames":16000},{"from":64000,"frames":16000},"#,
                r#"{"name":"C","from":80000,"frames":8000}]}"#
            )
        );
    }
}
