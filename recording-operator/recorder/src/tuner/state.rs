//! What the tuner heard last, and the line that says so.
//!
//! The line is a contract with `control`, the program of the operator that draws the screen.
//! Its tests and the ones here read the same examples, `testdata/tuner-state.jsonl`.
//!
//! A line has no time in it, because the tuner can be on a machine whose clock differs. Each
//! one is about the moment in which it was sent, so `control` counts from its arrival, and a
//! tuner that hears nothing new repeats no old pitch.

use std::io;
use std::time::{Duration, Instant};

use hearing::capture::{Link, Wait};
use serde::{Deserialize, Serialize};

use super::ear::Heard;

/// How old a pitch can be. `control` drops it after the same time.
const FRESH: Duration = Duration::from_millis(300);

/// How long a stream that is linked can deliver nothing, and how long PipeWire can take to
/// link it. A Source delivers sound all the time, also in a quiet room.
const SILENCE: Duration = Duration::from_secs(5);

/// How long sound that ended can take to come back before the tuner says that it failed. The
/// client opens a new stream in less.
const RETURN: Duration = Duration::from_secs(1);

/// A channel of the Source. Its number counts from 1.
#[derive(Clone, Debug, Deserialize, PartialEq, Serialize)]
pub struct Input {
    pub number: u32,
    pub name: String,
}

#[derive(Clone, Copy, Debug, Deserialize, Eq, PartialEq, Serialize)]
#[serde(rename_all = "lowercase")]
pub enum Stage {
    Starting,
    Listening,
    Failed,
}

/// One line of the stream.
#[derive(Clone, Debug, Deserialize, PartialEq, Serialize)]
#[serde(deny_unknown_fields)]
pub struct Line {
    pub source: String,
    pub state: Stage,
    /// Why the tuner failed. On the screen, "The tuner can't hear the mixer, because" comes
    /// before it.
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub message: String,
    /// Every channel that the tuner hears.
    pub channels: Vec<Tuned>,
    /// Somebody holds a note now.
    #[serde(default, skip_serializing_if = "is_false")]
    pub plays: bool,
}

/// A channel with its pitch, when it has one.
#[derive(Clone, Debug, Deserialize, PartialEq, Serialize)]
pub struct Tuned {
    #[serde(flatten)]
    pub input: Input,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub hertz: Option<f64>,
    /// This is the common pitch of some strings, below all of them, and no note that somebody
    /// plays.
    #[serde(default, skip_serializing_if = "is_false")]
    pub several: bool,
}

fn is_false(value: &bool) -> bool {
    !value
}

/// What the tuner heard last. Every method takes the time, and nothing here waits.
#[derive(Debug)]
pub struct Last {
    stage: Stage,
    message: String,
    heard: Heard,
    /// When the last block came, or when the tuner began to wait for the first one.
    at: Instant,
    /// Since when no sound came, with the reason for it.
    missing: Option<(Instant, Missing)>,
}

/// Why no sound comes.
#[derive(Clone, Copy, Debug, PartialEq)]
enum Missing {
    PipeWire,
    Source,
    Channels { has: u32 },
    Sound,
}

impl Last {
    pub fn new(now: Instant) -> Self {
        Self {
            stage: Stage::Starting,
            message: String::new(),
            heard: Heard::default(),
            at: now,
            missing: None,
        }
    }

    /// Takes the result of one block. Returns whether it's news for a reader. While somebody
    /// plays, each block is, because a reader has to know that the pitch is still there.
    pub fn hear(&mut self, heard: Heard, now: Instant) -> bool {
        let has_pitch = |heard: &Heard| heard.pitches.iter().any(Option::is_some);
        let is_news = self.stage != Stage::Listening || has_pitch(&self.heard) || has_pitch(&heard);
        *self = Self {
            stage: Stage::Listening,
            heard,
            ..Self::new(now)
        };
        is_news
    }

    /// Looks at the link when no block came. Returns whether there is news.
    pub fn miss(&mut self, link: &Link, inputs: &[Input], now: Instant) -> bool {
        let missing = match link {
            Link::Linked => Missing::Sound,
            Link::Waiting(Wait::SignalLost, _) => Missing::Source,
            Link::Waiting(Wait::ChannelMissing { has }, _) => Missing::Channels { has: *has },
            Link::Waiting(Wait::Connecting, _) | Link::SourceMissing(_) => Missing::PipeWire,
        };
        let since = match self.missing {
            Some((since, before)) if before == missing => since,
            _ => now,
        };
        self.missing = Some((since, missing));
        if now < self.lasts_until(since, missing) {
            return false;
        }
        let was_listening = self.stage == Stage::Listening;
        if was_listening {
            self.heard = Heard::default();
            self.stage = Stage::Starting;
            // What is missing has some time to come back.
            self.at = now;
            self.missing = Some((now, missing));
            return true;
        }
        let message = missing.says(inputs);
        let is_news = self.stage != Stage::Failed || self.message != message;
        (self.stage, self.message) = (Stage::Failed, message);
        is_news
    }

    /// Says that the client of PipeWire can't start. Another reader starts another one.
    pub fn fail(&mut self, error: &io::Error, now: Instant) {
        *self = Self {
            stage: Stage::Failed,
            message: format!("its PipeWire client can't start: {error}"),
            ..Self::new(now)
        };
    }

    /// When the state changes, if nothing else happens until then.
    pub fn deadline(&self) -> Option<Instant> {
        match self.missing {
            Some(_) if self.stage == Stage::Failed => None,
            Some((since, missing)) => Some(self.lasts_until(since, missing)),
            None => Some(self.at + SILENCE),
        }
    }

    /// Until when the state stays as it is although this is missing.
    fn lasts_until(&self, since: Instant, missing: Missing) -> Instant {
        match (self.stage, missing) {
            // A stream that is linked can still have a short pause, and the first
            // block after a new link needs a moment.
            (Stage::Listening, Missing::Sound) => self.at + SILENCE,
            (Stage::Listening, _) => since,
            (_, Missing::PipeWire | Missing::Sound) => since + SILENCE,
            _ => since + RETURN,
        }
    }

    /// The line now.
    pub fn line(&self, source: &str, inputs: &[Input], now: Instant) -> Line {
        let is_fresh = now.duration_since(self.at) <= FRESH;
        let pitch = |index: usize| {
            let pitch = self.heard.pitches.get(index).copied().flatten();
            pitch.filter(|_| is_fresh)
        };
        let tuned = |(index, input): (usize, &Input)| Tuned {
            input: input.clone(),
            hertz: pitch(index).map(|pitch| pitch.hertz),
            several: pitch(index).is_some_and(|pitch| pitch.several),
        };
        Line {
            source: source.to_owned(),
            state: self.stage,
            message: self.message.clone(),
            channels: inputs.iter().enumerate().map(tuned).collect(),
            plays: self.heard.plays && is_fresh,
        }
    }
}

impl Missing {
    fn says(self, inputs: &[Input]) -> String {
        match self {
            Self::PipeWire => "PipeWire doesn't answer".into(),
            Self::Source => "it is away. Turn it on and check its USB cable".into(),
            Self::Sound => "no sound arrives from it".into(),
            Self::Channels { has } => {
                let beyond = inputs.iter().find(|input| input.number > has);
                let number = beyond.map_or(has + 1, |input| input.number);
                format!("it has {has} channels, and the Studio names the channel {number}")
            }
        }
    }
}

#[cfg(test)]
mod tests {
    use super::super::ear::Pitch;
    use super::*;

    fn inputs() -> Vec<Input> {
        [(1, "kick"), (11, "vocal")]
            .map(|(number, name)| Input {
                number,
                name: name.into(),
            })
            .into()
    }

    fn note(hertz: f64) -> Heard {
        let pitch = Pitch {
            hertz,
            several: false,
        };
        Heard {
            pitches: vec![None, Some(pitch)],
            plays: true,
        }
    }

    fn quiet() -> Heard {
        Heard {
            pitches: vec![None, None],
            plays: false,
        }
    }

    /// The state of a tuner, and a clock that the test moves.
    struct Rig {
        last: Last,
        now: Instant,
    }

    impl Rig {
        fn new() -> Self {
            let now = Instant::now();
            Self {
                last: Last::new(now),
                now,
            }
        }

        fn after(&mut self, milliseconds: u64) -> &mut Self {
            self.now += Duration::from_millis(milliseconds);
            self
        }

        fn hear(&mut self, heard: Heard) -> bool {
            self.last.hear(heard, self.now)
        }

        fn miss(&mut self, link: &Link) -> bool {
            self.last.miss(link, &inputs(), self.now)
        }

        fn line(&self) -> Line {
            self.last.line("mixer", &inputs(), self.now)
        }

        fn shows(&self) -> (Stage, String) {
            let line = self.line();
            (line.state, line.message)
        }
    }

    fn away() -> Link {
        Link::Waiting(Wait::SignalLost, "PipeWire has no node".into())
    }

    fn connecting() -> Link {
        Link::Waiting(Wait::Connecting, "Waiting for PipeWire".into())
    }

    /// `control` reads the same lines in its tests.
    #[test]
    fn the_lines_that_control_reads() {
        for line in include_str!("../../testdata/tuner-state.jsonl").lines() {
            let read: Line = serde_json::from_str(line).unwrap();
            assert_eq!(serde_json::to_string(&read).unwrap(), line);
        }
    }

    #[test]
    fn each_block_of_a_held_note_is_news_and_so_is_its_end() {
        let mut rig = Rig::new();
        assert!(rig.hear(quiet()), "the first block");
        assert!(!rig.after(50).hear(quiet()), "a quiet block");
        assert!(rig.after(50).hear(note(220.0)), "a note");
        assert!(rig.after(50).hear(note(220.0)), "the same note");
        assert!(rig.after(50).hear(quiet()), "the end of the note");
        assert!(!rig.after(50).hear(quiet()), "a quiet block");
    }

    #[test]
    fn a_quiet_line_has_no_word_about_pitches() {
        let mut rig = Rig::new();
        rig.hear(quiet());
        let want = r#"{"source":"mixer","state":"listening","channels":[{"number":1,"name":"kick"},{"number":11,"name":"vocal"}]}"#;
        assert_eq!(serde_json::to_string(&rig.line()).unwrap(), want);
    }

    #[test]
    fn an_old_pitch_is_not_repeated() {
        let mut rig = Rig::new();
        rig.hear(note(220.0));
        let line = rig.after(300).line();
        assert_eq!((line.channels[1].hertz, line.plays), (Some(220.0), true));
        let line = rig.after(1).line();
        assert_eq!((line.channels[1].hertz, line.plays), (None, false));
    }

    #[test]
    fn a_mixer_that_goes_away_is_named_after_a_second() {
        let mut rig = Rig::new();
        rig.hear(note(220.0));
        assert!(rig.after(10).miss(&away()));
        assert_eq!(rig.shows(), (Stage::Starting, String::new()));
        assert_eq!(rig.line().channels[1].hertz, None);
        assert!(!rig.after(999).miss(&away()));
        assert_eq!(
            rig.last.deadline(),
            Some(rig.now + Duration::from_millis(1))
        );
        assert!(rig.after(1).miss(&away()));
        let message = "it is away. Turn it on and check its USB cable".to_owned();
        assert_eq!(rig.shows(), (Stage::Failed, message));
        assert_eq!(rig.last.deadline(), None);
        assert!(!rig.after(60_000).miss(&away()), "the same again");
        assert!(rig.hear(quiet()), "the mixer is back");
        assert_eq!(rig.shows(), (Stage::Listening, String::new()));
    }

    #[test]
    fn a_new_link_that_takes_a_moment_is_no_failure() {
        let mut rig = Rig::new();
        rig.hear(quiet());
        assert!(rig.after(10).miss(&connecting()));
        assert!(!rig.after(4_000).miss(&connecting()));
        rig.hear(quiet());
        assert_eq!(rig.shows(), (Stage::Listening, String::new()));
    }

    #[test]
    fn why_a_tuner_that_starts_hears_nothing() {
        let linked = Link::Linked;
        let broken = Link::SourceMissing("The PipeWire client can't start".into());
        let few = Link::Waiting(Wait::ChannelMissing { has: 2 }, String::new());
        for (link, limit, want) in [
            (
                away(),
                1_000,
                "it is away. Turn it on and check its USB cable",
            ),
            (
                few,
                1_000,
                "it has 2 channels, and the Studio names the channel 11",
            ),
            (linked, 5_000, "no sound arrives from it"),
            (connecting(), 5_000, "PipeWire doesn't answer"),
            (broken, 5_000, "PipeWire doesn't answer"),
        ] {
            let mut rig = Rig::new();
            assert!(!rig.miss(&link));
            assert!(!rig.after(limit - 1).miss(&link), "{want}");
            assert!(rig.after(1).miss(&link), "{want}");
            assert_eq!(rig.shows(), (Stage::Failed, want.to_owned()));
        }
    }

    #[test]
    fn a_stream_that_says_nothing_for_five_seconds_ends() {
        let mut rig = Rig::new();
        rig.hear(note(220.0));
        assert!(!rig.after(4_999).miss(&Link::Linked));
        assert_eq!(rig.shows().0, Stage::Listening);
        assert!(rig.after(1).miss(&Link::Linked));
        assert_eq!(rig.shows().0, Stage::Starting);
        assert!(rig.after(5_000).miss(&Link::Linked));
        assert_eq!(rig.shows().1, "no sound arrives from it");
    }
}
