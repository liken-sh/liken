//! Whose pitch the tuner shows. It has one place, and several people can
//! play at once.

use std::collections::BTreeMap;

use super::Sound;

/// How long another input has to be the loudest before it gets the place, in
/// seconds. Two people who play together take turns in being louder.
const PATIENCE: f64 = 1.0;

/// How much louder it has to be, in dB.
const MARGIN: f64 = 3.0;

/// A note counts as sounding for this long after its end, in seconds, so
/// that the gaps in a melody don't give the place away.
const BREATH: f64 = 0.5;

#[derive(Debug, Default)]
pub struct Turn {
    pub holder: Option<String>,
    challenger: Option<(String, f64)>,
}

/// How loud an input is whose pitch sounds now.
fn loudness(sound: &Sound, now: f64) -> Option<f64> {
    let sounds = sound.pitch.since.is_some() && now - sound.pitch.last() < BREATH;
    let peak = sound.highest(now - 1.0);
    sounds.then(|| peak.unwrap_or(f64::NEG_INFINITY))
}

impl Turn {
    pub(super) fn hear(&mut self, tracks: &BTreeMap<String, Sound>, now: f64) {
        let loudest = tracks
            .iter()
            .filter_map(|(name, sound)| Some((name, loudness(sound, now)?)))
            .max_by(|(_, a), (_, b)| a.total_cmp(b));
        let holder = self.holder.as_ref().and_then(|name| tracks.get(name));
        let Some((name, loud)) = loudest else {
            self.challenger = None;
            return;
        };
        if holder.is_none_or(|sound| sound.pitch.reading(now).is_none()) {
            self.holder = Some(name.clone());
            self.challenger = None;
            return;
        }
        let own = holder.and_then(|sound| loudness(sound, now));
        if own.is_some_and(|own| loud <= own + MARGIN) {
            self.challenger = None;
            return;
        }
        let since = match &self.challenger {
            Some((old, since)) if old == name => *since,
            _ => now,
        };
        if now - since >= PATIENCE - 0.001 {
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

    #[test]
    fn a_player_who_stops_gives_the_tuner_to_the_one_who_goes_on() {
        let both = [Some(-10.0), Some(-20.0)];
        let voice = [None, Some(-20.0)];
        assert_eq!(holder(&[(20, both), (15, voice)]).as_deref(), Some("horn"));
        assert_eq!(holder(&[(20, both), (40, voice)]).as_deref(), Some("voice"));
        assert_eq!(
            holder(&[(20, both), (90, [None, None])]).as_deref(),
            Some("horn")
        );
    }
}
