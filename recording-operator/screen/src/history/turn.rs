//! Whose note or chord the tuner shows. It has one place, and several people can
//! play at once.

use std::collections::BTreeMap;

use super::Sound;

/// How long another input has to be the loudest before it gets the place, in
/// seconds. Two people who play together take turns in being louder.
const PATIENCE: f64 = 1.0;

/// How much louder it has to be, in dB.
const MARGIN: f64 = 3.0;

/// How long another input has to hold a note while the first one is silent,
/// in seconds. The gaps in a melody are shorter.
const REST: f64 = 0.5;

#[derive(Debug, Default)]
pub struct Turn {
    pub holder: Option<String>,
    challenger: Option<(String, f64)>,
}

/// How loud an input is whose note or chord sounds now.
fn loudness(sound: &Sound, now: f64) -> Option<f64> {
    let peak = sound.highest(now - 1.0);
    let since = sound.tuned_since();
    since.map(|_| peak.unwrap_or(f64::NEG_INFINITY))
}

impl Turn {
    pub(super) fn hear(&mut self, tracks: &BTreeMap<String, Sound>, now: f64) {
        let loudest = tracks
            .iter()
            .filter_map(|(name, sound)| {
                let began = sound.tuned_since()?;
                Some((name, loudness(sound, now)?, began))
            })
            .max_by(|(_, a, _), (_, b, _)| a.total_cmp(b));
        let holder = self.holder.as_ref().and_then(|name| tracks.get(name));
        let Some((name, loud, began)) = loudest else {
            self.challenger = None;
            return;
        };
        let patience = match holder {
            Some(sound) if !sound.has_reading(now) => 0.0,
            None => 0.0,
            Some(sound) => match loudness(sound, now) {
                Some(own) if loud <= own + MARGIN => {
                    self.challenger = None;
                    return;
                }
                Some(_) => PATIENCE,
                None => REST,
            },
        };
        let since = match &self.challenger {
            Some((old, since)) if old == name => *since,
            _ => now,
        };
        let since = match holder.and_then(|sound| sound.untuned_for(now)) {
            // The other one can have begun first, or while this one played.
            Some(quiet) if patience == REST => since.min(began).max(now - quiet),
            _ => since,
        };
        if now - since >= patience - 0.001 {
            self.holder = Some(name.clone());
            self.challenger = None;
        } else {
            self.challenger = Some((name.clone(), since));
        }
    }
}

#[cfg(test)]
mod tests {
    use crate::{stream::Heard, studio::Studio};

    /// Who has the tuner after these spans of lines at 20 Hz. A span has its
    /// length and the peaks of `horn` and `voice`. An input without a peak
    /// has no pitch.
    fn holder(spans: &[(u32, [Option<f64>; 2])]) -> Option<String> {
        let mut studio = Studio::default();
        let mut now = 0;
        for (lines, peaks) in spans {
            for _ in 0..*lines {
                let tracks: Vec<String> = ["horn", "voice"]
                    .iter()
                    .zip(peaks)
                    .map(|(name, peak)| match peak {
                        Some(peak) => format!(
                            r#"{{"name":"{name}","peak":{peak},"pitch":{{"note":60,"cents":0}}}}"#
                        ),
                        None => format!(r#"{{"name":"{name}","peak":-70}}"#),
                    })
                    .collect();
                let line = format!(
                    r#"{{"state":"ready","live":true,"now":{now},"tracks":[{}]}}"#,
                    tracks.join(",")
                );
                studio.hear(&Heard::Line(line), f64::from(now) / 1000.0);
                now += 50;
            }
        }
        studio.history.turn.holder.clone()
    }

    #[test]
    fn the_loudest_player_has_the_tuner_and_keeps_it_for_a_second() {
        let horn = [Some(-10.0), Some(-20.0)];
        let voice = [Some(-30.0), Some(-10.0)];
        let cases = [
            ("nobody holds a note", vec![(5, horn)], None),
            ("the louder one is first", vec![(20, horn)], Some("horn")),
            ("a moment", vec![(20, horn), (25, voice)], Some("horn")),
            ("a while", vec![(20, horn), (50, voice)], Some("voice")),
            (
                "taking turns",
                [(20, horn), (12, voice), (12, horn)].repeat(4),
                Some("horn"),
            ),
            (
                "hardly louder",
                vec![(20, horn), (60, [Some(-10.0), Some(-8.0)])],
                Some("horn"),
            ),
        ];
        for (name, spans, want) in cases {
            assert_eq!(holder(&spans).as_deref(), want, "{name}");
        }
    }

    /// Who has the tuner, and with which chord, after these lines of `horn` and `guitar`.
    fn shown(spans: &[(u32, &str, &str)]) -> (Option<String>, Option<String>) {
        let mut studio = Studio::default();
        let mut now = 0;
        for (lines, horn, guitar) in spans {
            for _ in 0..*lines {
                let line = format!(
                    r#"{{"state":"ready","live":true,"now":{now},"tracks":[
                    {{"name":"horn",{horn}}},{{"name":"guitar",{guitar}}}]}}"#
                );
                studio.hear(&Heard::Line(line), f64::from(now) / 1000.0);
                now += 50;
            }
        }
        let holder = studio.history.turn.holder.clone();
        let sound = holder.as_ref().map(|name| &studio.history.tracks[name]);
        let chord = sound.and_then(|sound| sound.chord.as_ref());
        (holder, chord.map(|chord| chord.name.clone()))
    }

    #[test]
    fn a_chord_has_the_place_of_the_tuner_as_a_note_has_it() {
        const QUIET: &str = r#""peak":-70"#;
        const NOTE: &str = r#""peak":-20,"pitch":{"note":60,"cents":0}"#;
        const AM: &str = r#""peak":-20,"chord":{"name":"Am"}"#;
        const LOUD: &str = r#""peak":-10,"chord":{"name":"C"}"#;
        const OVER: &str = r#""peak":-40,"chord":{"name":"Am","over":true}"#;
        const WRONG: &str = r#""peak":-20,"chord":"Am""#;
        for (name, spans, want) in [
            (
                "at once",
                vec![(1, QUIET, AM)],
                (Some("guitar"), Some("Am")),
            ),
            ("no name", vec![(9, QUIET, WRONG)], (None, None)),
            (
                "a louder one",
                vec![(20, NOTE, QUIET), (30, NOTE, LOUD)],
                (Some("guitar"), Some("C")),
            ),
            (
                "a moment",
                vec![(20, NOTE, QUIET), (10, NOTE, LOUD)],
                (Some("horn"), None),
            ),
            (
                "a chord that is over",
                vec![(20, QUIET, AM), (5, QUIET, OVER)],
                (Some("guitar"), Some("Am")),
            ),
            (
                "after it, a note",
                vec![(20, QUIET, AM), (14, NOTE, OVER)],
                (Some("horn"), None),
            ),
        ] {
            let (holder, chord) = shown(&spans);
            assert_eq!((holder.as_deref(), chord.as_deref()), want, "{name}");
        }
    }

    #[test]
    fn a_player_who_stops_gives_the_tuner_to_the_one_who_goes_on() {
        let both = [Some(-10.0), Some(-20.0)];
        let (horn, voice) = ([Some(-10.0), None], [None, Some(-20.0)]);
        let nobody = [None, None];
        for (name, spans, want) in [
            ("a gap in a melody", vec![(20, both), (9, voice)], "horn"),
            ("half a second", vec![(20, both), (12, voice)], "voice"),
            (
                "the other one has just begun",
                vec![(20, horn), (12, nobody), (8, voice)],
                "horn",
            ),
            (
                "and holds a note",
                vec![(20, horn), (12, nobody), (12, voice)],
                "voice",
            ),
            (
                "the reading of the first is gone",
                vec![(20, both), (62, nobody), (12, voice)],
                "voice",
            ),
            ("nobody goes on", vec![(20, both), (90, nobody)], "horn"),
        ] {
            assert_eq!(holder(&spans).as_deref(), Some(want), "{name}");
        }
    }
}
