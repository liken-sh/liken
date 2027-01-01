//! The lines for the conductor. It knows no names, so `follow-clock` turns each chord of a
//! loop into the numbers that a Sequencer gets.

use chord::Chord;
use recording::{Clock, Tempo};
use serde::Serialize;

/// The command for no loop.
pub(super) const NO_LOOP: &str = r#"{"do":"loop"}"#;

#[derive(Clone, Debug, Default, PartialEq, Serialize)]
pub struct Command {
    #[serde(rename = "do")]
    pub act: &'static str,
    #[serde(skip_serializing_if = "String::is_empty")]
    pub run: String,
    #[serde(flatten)]
    pub tempo: Option<Tempo>,
    #[serde(skip_serializing_if = "std::ops::Not::not")]
    pub now: bool,
    /// The count-in of a start goes on until an `enter`.
    #[serde(skip_serializing_if = "std::ops::Not::not")]
    pub listen: bool,
    /// The beat of such a count-in with which the bar 1 begins.
    #[serde(skip_serializing_if = "Option::is_none")]
    pub beat: Option<i64>,
    #[serde(skip_serializing_if = "Vec::is_empty")]
    pub bars: Vec<BarChords>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub begins: Option<LoopRun>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub learn: Option<LoopLearn>,
}

/// The chords of one bar. Each has its root, its bass, its third, its fifth, and its
/// seventh, as the message to the Sequencers does. Words would make the longest loop longer
/// than a line can be.
type BarChords = Vec<[u8; 5]>;

#[derive(Clone, Debug, PartialEq, Serialize)]
pub struct LoopRun {
    run: String,
    bar: i64,
}

#[derive(Clone, Debug, PartialEq, Serialize)]
pub struct LoopLearn {
    #[serde(flatten)]
    start: LoopRun,
    length: i64,
    #[serde(skip_serializing_if = "Vec::is_empty")]
    heard: Vec<BarChords>,
}

/// Returns what the conductor has to know about a loop. Without bars and without `learn`,
/// there is none. The API server refuses a name that this can't read, so an error is about
/// an object from an older or a newer schema.
pub fn loop_command(clock: Option<&Clock>) -> Result<Command, String> {
    let none = Command {
        act: "loop",
        ..Command::default()
    };
    let Some(wanted) = clock.and_then(|clock| clock.chord_loop.as_ref()) else {
        return Ok(none);
    };
    let mut bars = chords_of("bars", &wanted.bars)?;
    if wanted.off {
        // Somebody can teach a new loop while the old one is off.
        bars.clear();
    }
    let begins = wanted.begins.as_ref().filter(|_| !bars.is_empty());
    let learn = match &wanted.learn {
        None => None,
        Some(learn) => Some(LoopLearn {
            start: LoopRun {
                run: learn.start_at.clone(),
                bar: learn.bar,
            },
            length: learn.length,
            heard: chords_of("learn.heard", &learn.heard)?,
        }),
    };
    Ok(Command {
        begins: begins.map(|begins| LoopRun {
            run: begins.start_at.clone(),
            bar: begins.bar,
        }),
        bars,
        learn,
        ..none
    })
}

fn chords_of(field: &str, bars: &[String]) -> Result<Vec<BarChords>, String> {
    let read = |(index, bar): (usize, &String)| {
        bar.split_whitespace()
            .map(|name| name.parse().map(Chord::numbers))
            .collect::<Result<BarChords, _>>()
            .map_err(|error| format!("reading spec.clock.loop.{field}[{index}]: {error}"))
    };
    bars.iter().enumerate().map(read).collect()
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::follow_clock::line_of;
    use recording::{Learn, Loop, LoopBegin};

    #[test]
    fn an_error_names_the_bar_and_the_chord() {
        let learn = Learn {
            heard: vec![String::new(), "C G x".into()],
            ..Learn::default()
        };
        let error = loop_command(Some(&Clock {
            chord_loop: Some(Loop {
                learn: Some(learn),
                ..Loop::default()
            }),
            ..Clock::default()
        }))
        .unwrap_err();
        assert!(
            error.starts_with(r#"reading spec.clock.loop.learn.heard[1]: "x" isn't a chord"#),
            "{error}"
        );
    }

    /// The conductor ends a connection at a line of more than 4096 bytes.
    #[test]
    fn the_longest_loop_is_a_line_that_the_conductor_takes() {
        let bars = vec!["Bmaj7/Bb Bmmaj7/Bb".to_string(); 32];
        let run = "2026-12-29T20:14:07.123456789+01:00".to_string();
        let command = loop_command(Some(&Clock {
            chord_loop: Some(Loop {
                bars: bars.clone(),
                begins: Some(LoopBegin {
                    start_at: run.clone(),
                    bar: 8190,
                    ..LoopBegin::default()
                }),
                learn: Some(Learn {
                    start_at: run,
                    bar: 8190,
                    length: 32,
                    heard: bars,
                    ..Learn::default()
                }),
                ..Loop::default()
            }),
            ..Clock::default()
        }))
        .unwrap();
        let line = line_of(&command);
        assert!(line.len() < 4096, "the line has {} bytes", line.len());
    }
}
