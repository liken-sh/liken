//! What passes between `control` and the player. PLAYER.md describes each
//! field, and the files `testdata/play-*` are complete examples.

use std::collections::{BTreeMap, BTreeSet};

use serde::{Deserialize, Serialize};

use crate::session::{Invalid, is_directory, is_label};

/// The body of `PUT /load`.
#[derive(Clone, Debug, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase", deny_unknown_fields)]
pub struct Load {
    pub song: String,
    pub generation: i64,
    pub sample_rate: u32,
    pub recordings: Vec<Recording>,
    pub layers: Vec<Layer>,
}

/// A session whose files the layers use.
#[derive(Clone, Debug, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase", deny_unknown_fields)]
pub struct Recording {
    pub uid: String,
    pub sample_rate: u32,
    /// The player never reads a frame after these.
    pub frames: u64,
    /// Below the archive.
    #[serde(default)]
    pub directory: Option<String>,
}

#[derive(Clone, Debug, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase", deny_unknown_fields)]
pub struct Layer {
    pub id: String,
    pub pieces: Vec<Piece>,
}

/// A stretch of a session's files, and its place in the song.
#[derive(Clone, Debug, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase", deny_unknown_fields)]
pub struct Piece {
    pub recording: String,
    pub tracks: Vec<Track>,
    pub from: u64,
    pub frames: u64,
    pub at: i64,
}

#[derive(Clone, Debug, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase", deny_unknown_fields)]
pub struct Track {
    pub name: String,
    pub left: f32,
    pub right: f32,
}

/// The body of `PUT /mix`.
#[derive(Clone, Debug, Default, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase", deny_unknown_fields)]
pub struct Mix {
    pub layers: BTreeMap<String, f32>,
    #[serde(default)]
    pub click: Option<Click>,
}

#[derive(Clone, Copy, Debug, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase", deny_unknown_fields)]
pub struct Click {
    pub beats_per_minute: f64,
    pub beats: u32,
    pub unit: u32,
    pub muted: bool,
}

/// The body of `PUT /play`.
#[derive(Clone, Debug, Deserialize, PartialEq)]
#[serde(
    tag = "do",
    rename_all = "camelCase",
    rename_all_fields = "camelCase",
    deny_unknown_fields
)]
pub enum Command {
    Listen {
        run: String,
        from: i64,
        beat_one: i64,
    },
    Jump {
        run: String,
        from: i64,
        beat_one: i64,
    },
    Take {
        run: String,
        from: i64,
        at: i64,
        beat_one: i64,
        #[serde(default)]
        silent: Option<String>,
    },
    Stop {
        run: String,
    },
}

/// One line of `GET /state`.
#[derive(Clone, Debug, Deserialize, PartialEq, Serialize)]
#[serde(rename_all = "camelCase", deny_unknown_fields)]
pub struct State {
    /// `CLOCK_MONOTONIC` in milliseconds.
    pub now: f64,
    pub state: Phase,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub message: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub song: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub generation: Option<i64>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub missing: Vec<Missing>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub run: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub at: Option<i64>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub anchors: Vec<Anchor>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub dropouts: Vec<Dropout>,
}

#[derive(Clone, Copy, Debug, Deserialize, Eq, PartialEq, Serialize)]
#[serde(rename_all = "camelCase")]
pub enum Phase {
    Idle,
    Loading,
    Ready,
    Listening,
    CountIn,
    LeadIn,
    Taking,
    Stopped,
    Failed,
}

/// A layer that can't play all of its pieces.
#[derive(Clone, Debug, Deserialize, PartialEq, Serialize)]
#[serde(rename_all = "camelCase", deny_unknown_fields)]
pub struct Missing {
    pub layer: String,
    pub message: String,
}

/// Where a place of the song is on the clock of the inputs.
#[derive(Clone, Copy, Debug, Deserialize, PartialEq, Serialize)]
#[serde(rename_all = "camelCase", deny_unknown_fields)]
pub struct Anchor {
    pub at: i64,
    pub id: u32,
    pub cookie: u32,
    pub position: u64,
    /// In milliseconds.
    pub doubt: f64,
}

/// A stretch of the song that nobody heard. Without a layer, it is all of
/// them and the click.
#[derive(Clone, Debug, Deserialize, PartialEq, Serialize)]
#[serde(rename_all = "camelCase", deny_unknown_fields)]
pub struct Dropout {
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub layer: Option<String>,
    pub from: i64,
    pub to: i64,
    pub cause: Cause,
}

#[derive(Clone, Copy, Debug, Deserialize, Eq, PartialEq, Serialize)]
#[serde(rename_all = "camelCase")]
pub enum Cause {
    FileLate,
    FileMissing,
    Underrun,
    ClockChanged,
}

/// One line of `GET /waves`.
#[derive(Clone, Debug, Deserialize, PartialEq, Serialize)]
#[serde(rename_all = "camelCase", deny_unknown_fields)]
pub struct Waves {
    pub layer: String,
    pub from: i64,
    pub step: u32,
    pub peaks: Vec<Option<f64>>,
}

/// What `recorder measure` writes into its report.
#[derive(Clone, Debug, Deserialize, PartialEq, Serialize)]
#[serde(rename_all = "camelCase", deny_unknown_fields)]
pub struct Measured {
    pub round_trip: String,
    pub bursts: u32,
    pub spread: String,
}

impl Load {
    /// The uids, the directories, and the names of the tracks become paths, so
    /// none of them can lead out of its directory.
    pub fn parse(json: &[u8]) -> Result<Self, Invalid> {
        let load: Self =
            serde_json::from_slice(json).map_err(|error| Invalid::new(error.to_string()))?;
        if !RATES.contains(&load.sample_rate) {
            return Err(Invalid::new("sampleRate: want 8000 to 384000"));
        }
        for from in &load.recordings {
            let named = is_label(&from.uid.to_ascii_lowercase())
                && from.directory.as_deref().is_none_or(is_directory);
            if !named || !RATES.contains(&from.sample_rate) {
                return Err(Invalid::new(format!(
                    "recordings: {:?} has a wrong uid, directory, or sampleRate",
                    from.uid
                )));
            }
        }
        let mut ids = BTreeSet::new();
        for layer in &load.layers {
            if !ids.insert(&layer.id) {
                return Err(Invalid::new(format!(
                    "layers: {:?} is there twice",
                    layer.id
                )));
            }
            load.validate_pieces(layer)?;
        }
        Ok(load)
    }

    fn validate_pieces(&self, layer: &Layer) -> Result<(), Invalid> {
        let wrong = |why: &str| Err(Invalid::new(format!("layers: {:?} {why}", layer.id)));
        let mut end = i64::MIN;
        for piece in &layer.pieces {
            let Some(from) = self.recordings.iter().find(|r| r.uid == piece.recording) else {
                return wrong("has a piece whose recording isn't in recordings");
            };
            let loudness = 0.0..=1.0;
            let known = |track: &Track| {
                is_label(&track.name)
                    && loudness.contains(&track.left)
                    && loudness.contains(&track.right)
            };
            if piece.tracks.is_empty() || !piece.tracks.iter().all(known) {
                return wrong("has a piece without a track, or with a wrong one");
            }
            if piece.frames == 0 || piece.at < end {
                return wrong("has a piece without a frame, or pieces that overlap");
            }
            let ratio = f64::from(self.sample_rate) / f64::from(from.sample_rate);
            let length = (piece.frames as f64 * ratio).round_ties_even() as i64;
            // Two pieces at another rate can be one frame closer.
            end = piece.at.saturating_add(length.saturating_sub(1));
        }
        Ok(())
    }
}

const RATES: std::ops::RangeInclusive<u32> = 8_000..=384_000;

impl Mix {
    pub fn parse(json: &[u8]) -> Result<Self, Invalid> {
        let mix: Self =
            serde_json::from_slice(json).map_err(|error| Invalid::new(error.to_string()))?;
        if let Some((layer, _)) = mix.layers.iter().find(|(_, l)| !(0.0..=1.0).contains(*l)) {
            return Err(Invalid::new(format!("layers: {layer:?} isn't from 0 to 1")));
        }
        if mix.click.is_some_and(|click| !click.is_playable()) {
            return Err(Invalid::new(
                "click: want 40 to 480 beatsPerMinute, and 2/4, 3/4, 4/4, or 6/8",
            ));
        }
        Ok(mix)
    }
}

impl Click {
    fn is_playable(self) -> bool {
        (40.0..=480.0).contains(&self.beats_per_minute)
            && matches!((self.beats, self.unit), (2..=4, 4) | (6, 8))
    }
}

impl Command {
    pub fn parse(json: &[u8]) -> Result<Self, Invalid> {
        let command: Self =
            serde_json::from_slice(json).map_err(|error| Invalid::new(error.to_string()))?;
        match &command {
            Self::Take { from, at, .. } if from > at => {
                Err(Invalid::new("from: a take can't begin after its place"))
            }
            _ if command.run().is_empty() => Err(Invalid::new("run: want a name")),
            _ => Ok(command),
        }
    }

    pub fn run(&self) -> &str {
        match self {
            Self::Listen { run, .. }
            | Self::Jump { run, .. }
            | Self::Take { run, .. }
            | Self::Stop { run } => run,
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use serde::de::DeserializeOwned;
    use serde_json::{Value, json};

    const LOAD: &[u8] = include_bytes!("../../testdata/play-load.json");
    const STATE: &str = include_str!("../../testdata/play-state.jsonl");
    const WAVES: &str = include_str!("../../testdata/play-waves.jsonl");
    const MIX: &str = include_str!("../../testdata/play-mix.jsonl");
    const COMMANDS: &str = include_str!("../../testdata/play-commands.jsonl");
    const MEASURED: &str = include_str!("../../testdata/report-measure.json");

    fn is_what_the_player_writes<T: DeserializeOwned + Serialize>(example: &str) {
        for line in example.lines() {
            let read: T = serde_json::from_str(line).unwrap();
            let written = serde_json::to_value(&read).unwrap();
            assert_eq!(written, serde_json::from_str::<Value>(line).unwrap());
        }
    }

    #[test]
    fn the_examples_are_what_the_player_writes() {
        is_what_the_player_writes::<State>(STATE);
        is_what_the_player_writes::<Waves>(WAVES);
        is_what_the_player_writes::<Measured>(MEASURED);
    }

    #[test]
    fn the_example_has_a_line_for_each_state() {
        let states = STATE
            .lines()
            .map(|line| serde_json::from_str::<State>(line).unwrap());
        let phases: Vec<Phase> = states.map(|state| state.state).collect();
        for phase in [
            Phase::Idle,
            Phase::Loading,
            Phase::Ready,
            Phase::Listening,
            Phase::CountIn,
            Phase::LeadIn,
            Phase::Taking,
            Phase::Stopped,
            Phase::Failed,
        ] {
            assert!(phases.contains(&phase), "{phase:?}");
        }
    }

    #[test]
    fn the_examples_can_be_played() {
        let load = Load::parse(LOAD).unwrap();
        assert_eq!((load.layers.len(), load.layers[0].pieces.len()), (3, 3));
        assert_eq!(load.layers[1].pieces[0].at, -48_000);
        let mixes: Vec<Mix> = MIX
            .lines()
            .map(|l| Mix::parse(l.as_bytes()).unwrap())
            .collect();
        assert_eq!(mixes[2], Mix::default());
        let commands = COMMANDS
            .lines()
            .map(|l| Command::parse(l.as_bytes()).unwrap());
        let runs: Vec<String> = commands.map(|command| command.run().into()).collect();
        assert_eq!(runs, ["r1", "r1", "r1", "r2", "r3", "r4"]);
    }

    #[test]
    fn a_song_that_the_player_cannot_play_is_refused() {
        for (field, value) in [
            ("/sampleRate", json!(0)),
            ("/tempo", json!(96)),
            ("/recordings/0/uid", json!("../../etc")),
            ("/recordings/1/directory", json!("../other")),
            ("/recordings/1/sampleRate", json!(0)),
            ("/layers/1/id", json!("l1")),
            ("/layers/0/pieces/0/recording", json!("nobody")),
            ("/layers/0/pieces/0/tracks", json!([])),
            ("/layers/0/pieces/0/tracks/0/name", json!("../kick")),
            ("/layers/0/pieces/0/tracks/0/left", json!(1.5)),
            ("/layers/0/pieces/0/frames", json!(0)),
            ("/layers/0/pieces/1/at", json!(959_000)),
        ] {
            let mut load: Value = serde_json::from_slice(LOAD).unwrap();
            match load.pointer_mut(field) {
                Some(held) => *held = value,
                None => load[&field[1..]] = value,
            }
            let refused = Load::parse(load.to_string().as_bytes());
            assert!(refused.is_err(), "{field}: {refused:?}");
        }
    }

    #[test]
    fn a_mix_or_a_command_that_makes_no_sense_is_refused() {
        let click = |bpm, beats, unit| json!({"layers": {}, "click": {"beatsPerMinute": bpm, "beats": beats, "unit": unit, "muted": false}});
        for mix in [
            json!({"layers": {"l1": 2}}),
            json!({}),
            click(39, 4, 4),
            click(481, 6, 8),
            click(96, 6, 4),
        ] {
            assert!(Mix::parse(mix.to_string().as_bytes()).is_err(), "{mix}");
        }
        assert!(Mix::parse(click(480, 6, 8).to_string().as_bytes()).is_ok());
        for command in [
            json!({"do": "rewind", "run": "r1"}),
            json!({"do": "stop", "run": ""}),
            json!({"do": "listen", "run": "r1", "from": 0}),
            json!({"do": "stop", "run": "r1", "from": 0}),
            json!({"do": "take", "run": "r1", "from": 1, "at": 0, "beatOne": 0}),
        ] {
            assert!(
                Command::parse(command.to_string().as_bytes()).is_err(),
                "{command}"
            );
        }
    }
}
