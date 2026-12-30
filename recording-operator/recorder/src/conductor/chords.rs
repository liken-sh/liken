//! The chord loop: which chords each bar has.

use serde::{Deserialize, Serialize};

use crate::session::Invalid;

/// The most bars of a loop.
const MOST_BARS: usize = 32;

/// The last bar that a Bar Marker can name.
const LAST_BAR: i32 = 0x1FFE;

/// The root and the bass from 0 for C to 11 for B, and the third, the fifth, and
/// the seventh in half steps above the root. A 0 there is a note that the chord
/// doesn't have.
pub type Chord = [u8; 5];

/// The chords of one bar. The second one begins in its middle. Without any, the
/// chord before goes on.
type Chords = Vec<Chord>;

/// The loop that `follow-clock` reads in the Recorder. Without bars, there is none.
#[derive(Clone, Debug, Default, Deserialize, PartialEq, Serialize)]
#[serde(rename_all = "camelCase", deny_unknown_fields)]
pub struct Loop {
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub bars: Vec<Chords>,
    /// Where the first bar is. In any other run, it's bar 1.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub begins: Option<Begins>,
    /// The loop that somebody teaches. In its run, it takes the place of the other
    /// one from its first bar on.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub learn: Option<Learn>,
}

#[derive(Clone, Debug, Deserialize, PartialEq, Serialize)]
#[serde(deny_unknown_fields)]
pub struct Begins {
    pub run: String,
    pub bar: i32,
}

#[derive(Clone, Debug, Deserialize, PartialEq, Serialize)]
#[serde(deny_unknown_fields)]
pub struct Learn {
    pub run: String,
    pub bar: i32,
    /// How many bars the loop will have.
    pub length: u8,
    /// Its first bars, as far as somebody heard them.
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub heard: Vec<Chords>,
}

/// What a bar of the loop has.
#[derive(Clone, Copy, Debug, Default, PartialEq)]
pub struct LoopBar {
    pub bar: i32,
    /// From 1.
    pub place: u8,
    pub length: u8,
    /// How often the loop went around before, from 0 to 127 and then again.
    pub round: u8,
    /// Somebody teaches the loop, and the chords are what was heard so far.
    pub is_taught: bool,
    /// The beat from 1, and the chord. One that isn't there has the beat 0, and
    /// is the last.
    pub chords: [(u8, Chord); 2],
}

impl Loop {
    pub fn check(&self) -> Result<(), Invalid> {
        check_bars("bars", &self.bars, MOST_BARS)?;
        if let Some(begins) = &self.begins {
            check_first("begins", begins.bar)?;
        }
        let Some(learn) = &self.learn else {
            return Ok(());
        };
        check_first("learn", learn.bar)?;
        let length = usize::from(learn.length);
        if !(1..=MOST_BARS).contains(&length) {
            return Err(Invalid::new(format!(
                "learn.length: got {length}, want 1 to {MOST_BARS}"
            )));
        }
        check_bars("learn.heard", &learn.heard, length)
    }

    /// What a bar of a run has, when it has `beats` beats, or `None` when it's in
    /// no loop.
    pub fn at(&self, run: &str, bar: i32, beats: u8) -> Option<LoopBar> {
        if !(1..=LAST_BAR).contains(&bar) {
            return None;
        }
        if let Some(learn) = self.learn.as_ref()
            && learn.run == run
            && bar >= learn.bar
        {
            let is_taught = bar - learn.bar < i32::from(learn.length);
            // When nobody heard a chord, the loop of before goes on.
            if is_taught || learn.heard.iter().any(|chords| !chords.is_empty()) {
                let turns = Turns {
                    bars: &learn.heard,
                    length: learn.length,
                    is_taught,
                };
                return Some(turns.at(learn.bar, bar, beats));
            }
        }
        let first = match &self.begins {
            Some(begins) if begins.run == run => begins.bar,
            _ => 1,
        };
        if self.bars.is_empty() || bar < first {
            return None;
        }
        let turns = Turns {
            bars: &self.bars,
            length: self.bars.len() as u8,
            is_taught: false,
        };
        Some(turns.at(first, bar, beats))
    }
}

/// Some bars that go around. The ones after the end of `bars` have no chords.
struct Turns<'a> {
    bars: &'a [Chords],
    length: u8,
    is_taught: bool,
}

impl Turns<'_> {
    fn at(&self, first: i32, bar: i32, beats: u8) -> LoopBar {
        let length = i32::from(self.length);
        let (round, place) = ((bar - first) / length, (bar - first) % length);
        // In a meter without a middle, the second chord begins at the next beat
        // after it. A bar of one beat has none.
        let middle = beats.div_ceil(2) + 1;
        let most = if middle > beats { 1 } else { 2 };
        let chords_of = |place: i32| {
            let chords = self.bars.get(place as usize).map_or(&[][..], Vec::as_slice);
            &chords[..chords.len().min(most)]
        };
        let now = chords_of(place);
        // The chord before goes on, also over the end of the loop. In a bar that
        // nobody heard yet, it's unknown.
        let is_known = !self.is_taught || (place as usize) < self.bars.len();
        let held = (0..place)
            .rev()
            .chain((place..length).rev().filter(|_| round > 0))
            .find_map(|place| chords_of(place).last())
            .filter(|_| is_known);
        let mut chords = [(0, Chord::default()); 2];
        if let Some(chord) = now.first().or(held) {
            chords[0] = (1, *chord);
        }
        if let Some(chord) = now.get(1) {
            chords[1] = (middle, *chord);
        }
        LoopBar {
            bar,
            place: place as u8 + 1,
            length: self.length,
            round: (round % 128) as u8,
            is_taught: self.is_taught,
            chords,
        }
    }
}

fn check_first(what: &str, bar: i32) -> Result<(), Invalid> {
    match (1..=LAST_BAR).contains(&bar) {
        true => Ok(()),
        false => Err(Invalid::new(format!(
            "{what}.bar: got {bar}, want 1 to {LAST_BAR}"
        ))),
    }
}

fn check_bars(what: &str, bars: &[Chords], most: usize) -> Result<(), Invalid> {
    if bars.len() > most {
        return Err(Invalid::new(format!(
            "{what}: got {} bars, want at most {most}",
            bars.len()
        )));
    }
    for (index, chords) in bars.iter().enumerate() {
        if chords.len() > 2 {
            return Err(Invalid::new(format!(
                "{what}[{index}]: got {} chords, want at most 2",
                chords.len()
            )));
        }
        // A higher number would be another message in the middle of ours.
        if let Some(number) = chords.iter().flatten().find(|number| **number > 11) {
            return Err(Invalid::new(format!(
                "{what}[{index}]: got {number} in a chord, want 0 to 11"
            )));
        }
    }
    Ok(())
}

#[cfg(test)]
mod tests {
    use super::*;

    const C: Chord = [0, 0, 4, 7, 0];
    const G: Chord = [7, 7, 4, 7, 0];
    const AM: Chord = [9, 9, 3, 7, 0];

    fn bars(bars: &[&[Chord]]) -> Vec<Chords> {
        bars.iter().map(|chords| chords.to_vec()).collect()
    }

    fn beats(of: Option<LoopBar>) -> Vec<(u8, Chord)> {
        let chords = of.unwrap().chords.into_iter();
        chords.filter(|(beat, _)| *beat != 0).collect()
    }

    #[test]
    fn the_second_chord_begins_in_the_middle_or_at_the_next_beat() {
        let of = Loop {
            bars: bars(&[&[C, G], &[]]),
            ..Loop::default()
        };
        for (meter, middle) in [(2, 2), (3, 3), (4, 3), (5, 4), (6, 4), (7, 5), (32, 17)] {
            assert_eq!(beats(of.at("r1", 1, meter)), [(1, C), (middle, G)]);
            assert_eq!(beats(of.at("r1", 2, meter)), [(1, G)]);
        }
        // A bar of one beat has room for one chord.
        assert_eq!(beats(of.at("r1", 1, 1)), [(1, C)]);
        assert_eq!(beats(of.at("r1", 2, 1)), [(1, C)]);
    }

    #[test]
    fn a_bar_without_a_chord_has_the_one_before_also_over_the_end_of_the_loop() {
        let of = Loop {
            bars: bars(&[&[], &[AM], &[], &[C, G], &[]]),
            ..Loop::default()
        };
        let heard: Vec<_> = (1..=7).map(|bar| beats(of.at("r1", bar, 4))).collect();
        let want: [&[_]; 7] = [
            &[],
            &[(1, AM)],
            &[(1, AM)],
            &[(1, C), (3, G)],
            &[(1, G)],
            &[(1, G)],
            &[(1, AM)],
        ];
        assert_eq!(heard, want);
        let silent = Loop {
            bars: bars(&[&[], &[]]),
            ..Loop::default()
        };
        assert_eq!(beats(silent.at("r1", 5, 4)), []);
    }

    #[test]
    fn the_loop_begins_at_its_bar_in_its_run_and_at_bar_1_in_any_other() {
        let of = Loop {
            bars: bars(&[&[C], &[G], &[AM]]),
            begins: Some(Begins {
                run: "r1".into(),
                bar: 7,
            }),
            learn: None,
        };
        let place = |run, bar| of.at(run, bar, 4).map(|bar| (bar.place, bar.round));
        assert_eq!(place("r1", 6), None);
        assert_eq!(place("r1", 7), Some((1, 0)));
        assert_eq!(place("r1", 12), Some((3, 1)));
        assert_eq!(place("r2", 7), Some((1, 2)));
        assert_eq!(place("r2", 1 + 3 * 128), Some((1, 0)));
        assert_eq!(place("r2", 0), None);
        assert_eq!(place("r2", 8_190), Some((3, (2_729 % 128) as u8)));
        assert_eq!(place("r2", 8_191), None);
        assert_eq!(Loop::default().at("r1", 1, 4), None);
    }

    #[test]
    fn the_new_loop_plays_right_after_somebody_taught_it() {
        let mut of = Loop {
            bars: bars(&[&[C], &[G]]),
            begins: None,
            learn: Some(Learn {
                run: "r1".into(),
                bar: 4,
                length: 3,
                heard: bars(&[&[AM], &[]]),
            }),
        };
        let place = |of: &Loop, run, bar| {
            let at = of.at(run, bar, 4).unwrap();
            (at.place, at.length, at.round, at.is_taught)
        };
        assert_eq!(place(&of, "r1", 3), (1, 2, 1, false));
        assert_eq!(place(&of, "r1", 4), (1, 3, 0, true));
        assert_eq!(place(&of, "r1", 6), (3, 3, 0, true));
        assert_eq!(place(&of, "r1", 7), (1, 3, 1, false));
        assert_eq!(place(&of, "r2", 4), (2, 2, 1, false));
        // Somebody went on with the chord in the second bar. Nobody knows the third.
        assert_eq!(beats(of.at("r1", 5, 4)), [(1, AM)]);
        assert_eq!(beats(of.at("r1", 6, 4)), []);
        assert_eq!(beats(of.at("r1", 9, 4)), [(1, AM)]);

        // The write that moves it to the bars changes nothing.
        let written = Loop {
            bars: bars(&[&[AM], &[], &[]]),
            begins: Some(Begins {
                run: "r1".into(),
                bar: 4,
            }),
            learn: None,
        };
        for bar in 7..50 {
            assert_eq!(of.at("r1", bar, 4), written.at("r1", bar, 4));
        }

        // Nobody played anything, so the loop of before goes on in its place.
        of.learn.as_mut().unwrap().heard = bars(&[&[]]);
        assert_eq!(place(&of, "r1", 5), (2, 3, 0, true));
        assert_eq!(place(&of, "r1", 7), (1, 2, 3, false));
    }

    #[test]
    fn a_loop_that_no_message_can_say_is_refused() {
        let check = |of: &str| {
            let of: Result<Loop, _> = serde_json::from_str(of);
            of.map_err(|error| error.to_string())
                .and_then(|of| of.check().map_err(|error| error.to_string()))
        };
        assert_eq!(check("{}"), Ok(()));
        let many = format!("{{\"bars\":[{}]}}", ["[]"; 33].join(","));
        for (of, why) in [
            (many.as_str(), "bars: got 33 bars, want at most 32"),
            (
                r#"{"bars":[[],[[0,0,4,7,0],[0,0,4,7,0],[0,0,4,7,0]]]}"#,
                "bars[1]: got 3 chords, want at most 2",
            ),
            (
                r#"{"bars":[[[0,0,4,7,128]]]}"#,
                "bars[0]: got 128 in a chord, want 0 to 11",
            ),
            (r#"{"bars":[[[0,0,4,7]]]}"#, "invalid length 4"),
            (r#"{"bars":["Am"]}"#, "invalid type"),
            (r#"{"off":true}"#, "unknown field `off`"),
            (
                r#"{"begins":{"run":"r1","bar":0}}"#,
                "begins.bar: got 0, want 1 to 8190",
            ),
            (
                r#"{"learn":{"run":"r1","bar":8191,"length":4}}"#,
                "learn.bar: got 8191, want 1 to 8190",
            ),
            (
                r#"{"learn":{"run":"r1","bar":1,"length":0}}"#,
                "learn.length: got 0, want 1 to 32",
            ),
            (
                r#"{"learn":{"run":"r1","bar":1,"length":1,"heard":[[],[]]}}"#,
                "learn.heard: got 2 bars, want at most 1",
            ),
        ] {
            let refused = check(of).unwrap_err();
            assert!(refused.contains(why), "{of}: {refused}");
        }
    }
}
