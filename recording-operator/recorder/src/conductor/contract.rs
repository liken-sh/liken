//! What the conductor and `follow-clock` say to each other: one JSON object in
//! each line, in both directions.

use serde::{Deserialize, Serialize};

use crate::conductor::chords::{Begins, Chord, Learn, Loop};
use crate::session::Invalid;

/// How fast the clock goes, and in which meter.
#[derive(Clone, Copy, Debug, Deserialize, PartialEq, Serialize)]
#[serde(rename_all = "camelCase")]
pub struct Tempo {
    /// Counts the beats of the meter, so it counts eighths in 6/8.
    pub beats_per_minute: f64,
    pub beats: u8,
    pub unit: u8,
}

/// The slowest tempo has 4 ticks in a second when a beat is a sixteenth. A
/// follower takes a clock for gone that sends nothing for half a second.
const TEMPOS: std::ops::RangeInclusive<f64> = 40.0..=480.0;

const MOST_BEATS: u8 = 32;

impl Tempo {
    pub fn meter(&self) -> (u8, u8) {
        (self.beats, self.unit)
    }

    /// The ticks in one beat. A quarter note has 24.
    pub fn ticks(&self) -> u32 {
        96 / u32::from(self.unit)
    }

    fn check(&self) -> Result<(), Invalid> {
        if !TEMPOS.contains(&self.beats_per_minute) {
            return Err(Invalid::new(format!(
                "beatsPerMinute: got {}, want 40 to 480",
                self.beats_per_minute
            )));
        }
        if !(1..=MOST_BEATS).contains(&self.beats) || !matches!(self.unit, 2 | 4 | 8 | 16) {
            return Err(Invalid::new(format!(
                "beats and unit: got {}/{}, want 1 to {MOST_BEATS} beats, and the unit 2, 4, 8, or 16",
                self.beats, self.unit
            )));
        }
        Ok(())
    }
}

/// A line from `follow-clock`.
#[derive(Clone, Debug, PartialEq)]
pub enum Command {
    Start { run: String, tempo: Tempo },
    Change { tempo: Tempo },
    Stop { now: bool },
    Loop(Loop),
}

/// The same as JSON. serde can't refuse unknown fields beside a flattened
/// [`Tempo`].
#[derive(Deserialize)]
#[serde(
    tag = "do",
    rename_all = "camelCase",
    rename_all_fields = "camelCase",
    deny_unknown_fields
)]
enum Line {
    Start {
        run: String,
        beats_per_minute: f64,
        beats: u8,
        unit: u8,
    },
    Change {
        beats_per_minute: f64,
        beats: u8,
        unit: u8,
    },
    Stop {
        #[serde(default)]
        now: bool,
    },
    Loop {
        #[serde(default)]
        bars: Vec<Vec<Chord>>,
        begins: Option<Begins>,
        learn: Option<Learn>,
    },
}

impl Command {
    pub fn parse(json: &[u8]) -> Result<Self, Invalid> {
        let line = serde_json::from_slice(json).map_err(|error| Invalid::new(error.to_string()))?;
        let command = match line {
            Line::Start {
                run,
                beats_per_minute,
                beats,
                unit,
            } => Self::Start {
                run,
                tempo: Tempo {
                    beats_per_minute,
                    beats,
                    unit,
                },
            },
            Line::Change {
                beats_per_minute,
                beats,
                unit,
            } => Self::Change {
                tempo: Tempo {
                    beats_per_minute,
                    beats,
                    unit,
                },
            },
            Line::Stop { now } => Self::Stop { now },
            Line::Loop {
                bars,
                begins,
                learn,
            } => Self::Loop(Loop {
                bars,
                begins,
                learn,
            }),
        };
        match &command {
            Self::Start { run, .. } if run.is_empty() => Err(Invalid::new("run: want a name")),
            Self::Start { tempo, .. } | Self::Change { tempo } => tempo.check().map(|()| command),
            Self::Stop { .. } => Ok(command),
            Self::Loop(chords) => chords.check().map(|()| command),
        }
    }
}

/// A line from the conductor, for each change and for each bar.
#[derive(Clone, Debug, Default, Deserialize, PartialEq, Serialize)]
#[serde(rename_all = "camelCase")]
pub struct State {
    pub state: Phase,
    /// The last start, also one that failed.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub run: Option<String>,
    /// Why the clock isn't running, when nobody stopped it.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub reason: Option<Reason>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub message: Option<String>,
    /// The conductor has a chord loop, for this run or the next one.
    #[serde(rename = "loop", default, skip_serializing_if = "std::ops::Not::not")]
    pub has_loop: bool,
    #[serde(flatten, default, skip_serializing_if = "Option::is_none")]
    pub tempo: Option<Tempo>,
    /// The bar that plays, or the last one.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub bar: Option<Bar>,
    /// Each start, each change, each new clock of the Sink, and each end, with the
    /// newest one last.
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub changes: Vec<Entry>,
}

#[derive(Clone, Copy, Debug, Default, Deserialize, Eq, PartialEq, Serialize)]
#[serde(rename_all = "camelCase")]
pub enum Phase {
    #[default]
    Stopped,
    /// The stream to the Sink opens.
    Starting,
    Running,
    /// The clock runs until the end of the bar.
    Stopping,
}

#[derive(Clone, Copy, Debug, Deserialize, Eq, PartialEq, Serialize)]
pub enum Reason {
    SinkMissing,
    SinkLost,
    DeviceFailed,
    DeviceFull,
    Late,
    Ending,
}

/// The first tick of a bar.
#[derive(Clone, Copy, Debug, Deserialize, PartialEq, Serialize)]
#[serde(rename_all = "camelCase", deny_unknown_fields)]
pub struct Bar {
    /// 0 is the count-in.
    pub number: i32,
    /// The frame of the tick on the Sink's clock.
    pub position: u64,
    /// The same moment on `CLOCK_MONOTONIC`.
    pub nanoseconds: u64,
}

/// A beat from which on the clock has another tempo or another meter, or counts
/// other frames.
#[derive(Clone, Debug, Deserialize, PartialEq, Serialize)]
#[serde(rename_all = "camelCase")]
pub struct Change {
    pub run: String,
    pub bar: i32,
    /// From 1.
    pub beat: u32,
    pub position: u64,
    pub nanoseconds: u64,
    /// The rate of the frames.
    pub sample_rate: u32,
    /// The Sink's clock began anew after the entry before.
    #[serde(default, skip_serializing_if = "std::ops::Not::not")]
    pub new_clock: bool,
    #[serde(flatten)]
    pub tempo: Tempo,
}

/// The end of a run that had a tick.
#[derive(Clone, Debug, Deserialize, PartialEq, Serialize)]
#[serde(deny_unknown_fields)]
pub struct RunEnd {
    pub run: String,
    /// Always true. It tells a reader that this is no [`Change`].
    pub end: bool,
    /// The run has no tick at this frame or after it. The frame is on the same
    /// clock as the entry before.
    pub position: u64,
    pub nanoseconds: u64,
}

/// One entry of the list of changes.
#[derive(Clone, Debug, Deserialize, PartialEq, Serialize)]
#[serde(untagged)]
pub enum Entry {
    Change(Change),
    End(RunEnd),
}

/// The conductor's answer to a line that it doesn't understand.
#[derive(Debug, Deserialize, PartialEq, Serialize)]
#[serde(deny_unknown_fields)]
pub struct Refusal {
    pub refused: String,
    /// What the line wanted, when it said that. A refused loop is no refused start.
    #[serde(rename = "do", default, skip_serializing_if = "Option::is_none")]
    pub command: Option<String>,
}

impl Refusal {
    pub fn new(line: &[u8], why: &Invalid) -> Self {
        #[derive(Deserialize)]
        struct Wish {
            r#do: String,
        }
        let wish = serde_json::from_slice::<Wish>(line);
        Self {
            refused: why.to_string(),
            command: wish.ok().map(|wish| wish.r#do),
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use serde_json::Value;

    const COMMANDS: &str = include_str!("../../testdata/conduct-commands.jsonl");
    const STATES: &str = include_str!("../../testdata/conduct-state.jsonl");

    #[test]
    fn the_examples_are_what_the_conductor_reads_and_writes() {
        let commands: Vec<Command> = COMMANDS
            .lines()
            .map(|line| Command::parse(line.as_bytes()).unwrap())
            .collect();
        assert_eq!(commands[2], Command::Stop { now: false });
        assert_eq!(commands[3], Command::Stop { now: true });
        for (command, line) in commands[4..].iter().zip(COMMANDS.lines().skip(4)) {
            let Command::Loop(chords) = command else {
                panic!("{line} is {command:?}");
            };
            let mut written = serde_json::to_value(chords).unwrap();
            written["do"] = "loop".into();
            assert_eq!(written, serde_json::from_str::<Value>(line).unwrap());
        }
        for line in STATES.lines() {
            let value: Value = serde_json::from_str(line).unwrap();
            let written = match serde_json::from_str::<Refusal>(line) {
                Ok(refusal) => serde_json::to_value(refusal),
                Err(_) => serde_json::to_value(serde_json::from_str::<State>(line).unwrap()),
            };
            assert_eq!(written.unwrap(), value);
        }
    }

    #[test]
    fn a_line_that_makes_no_sense_is_refused_with_the_reason() {
        for (line, why) in [
            ("start", "expected value"),
            (r#"{"do":"rewind"}"#, "unknown variant"),
            (r#"{"do":"stop","when":"now"}"#, "unknown field"),
            (
                r#"{"do":"start","run":"","beatsPerMinute":96,"beats":4,"unit":4}"#,
                "run: want a name",
            ),
            (
                r#"{"do":"change","beatsPerMinute":39,"beats":4,"unit":4}"#,
                "beatsPerMinute: got 39, want 40 to 480",
            ),
            (
                r#"{"do":"change","beatsPerMinute":481,"beats":6,"unit":8}"#,
                "beatsPerMinute: got 481, want 40 to 480",
            ),
            (
                r#"{"do":"change","beatsPerMinute":96,"beats":4,"unit":3}"#,
                "beats and unit: got 4/3",
            ),
            (
                r#"{"do":"change","beatsPerMinute":96,"beats":0,"unit":4}"#,
                "beats and unit: got 0/4",
            ),
            (
                r#"{"do":"loop","bars":[[[12,9,3,7,0]]]}"#,
                "bars[0]: got 12 in a chord, want 0 to 11",
            ),
        ] {
            let error = Command::parse(line.as_bytes()).unwrap_err();
            let refusal = Refusal::new(line.as_bytes(), &error);
            assert!(refusal.refused.contains(why), "{line}: {refusal:?}");
            let wanted = line.split('"').nth(3).map(str::to_owned);
            assert_eq!(refusal.command, wanted);
        }
        let fastest = br#"{"do":"change","beatsPerMinute":480,"beats":6,"unit":8}"#;
        assert!(Command::parse(fastest).is_ok());
    }
}
