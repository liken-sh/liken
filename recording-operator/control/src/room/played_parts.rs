//! Which parts of an instrument have a row. A synthesizer in its Performance mode can have 16
//! parts, and most of them are silent. With so many, the screen has only the ones that
//! something plays.

use std::collections::BTreeMap;
use std::sync::Arc;

use recording::Sequencer;
use screen_contract::Instrument;

use super::live_view::small;
use crate::time::{Span, Time};

/// So many parts always have a row each.
const FEW: usize = 4;

/// How long a part keeps its row after its last note.
const KEEPS_ROW: Span = Span::minutes(5);

/// When somebody last played each MIDI channel of the instruments.
#[derive(Clone, Debug, Default)]
pub struct PlayedParts(BTreeMap<String, BTreeMap<u8, Time>>);

/// The Sequencers that can play an instrument of the room.
pub struct Players<'a> {
    pub sequencers: &'a [Arc<Sequencer>],
    /// Says whether a Sequencer keeps its channel at the tempo of the room's clock. One that somebody
    /// has to repair doesn't.
    pub holds: &'a dyn Fn(&Sequencer) -> bool,
}

/// Says whether a Sequencer can play a synthesizer.
pub fn can_play(sequencer: &Sequencer, synthesizer: &str) -> bool {
    let plays = &sequencer.spec.plays;
    !plays.selector.is_empty() || !plays.synthesizer.is_empty() && plays.synthesizer == synthesizer
}

impl PlayedParts {
    /// Says which parts nobody plays. The channel of a Sequencer has a row also while it's
    /// silent. While somebody has to repair the Sequencer, its channel has one only when a
    /// person plays it. The first part has one when nothing else does. While `keep` is true, no
    /// row goes away, because that would move the others under the hands of somebody who plays.
    pub fn mark(
        &mut self,
        drawn: &mut Instrument,
        synthesizer: &str,
        players: &Players<'_>,
        keep: bool,
        now: Time,
    ) {
        let played = self.0.entry(drawn.name.clone()).or_default();
        for channel in drawn.channels.iter().filter(|each| !each.notes.is_empty()) {
            played.insert(channel.channel, now);
        }
        played.retain(|_, last| now - *last < KEEPS_ROW);
        if keep {
            played.values_mut().for_each(|last| *last = now);
        }
        if drawn.parts.len() <= FEW {
            return;
        }
        let players: Vec<_> = players
            .sequencers
            .iter()
            .filter(|each| can_play(each, synthesizer))
            .map(|each| (small(each.spec.plays.channel), (players.holds)(each)))
            .collect();
        // Each of them has a row of its own.
        let mut shows = !players.is_empty();
        for part in &mut drawn.parts {
            part.idle =
                !played.contains_key(&part.channel) && !players.contains(&(part.channel, true));
            shows |= !part.idle;
        }
        drawn.parts[0].idle &= shows;
    }
}

#[cfg(test)]
mod tests {
    use screen_contract::{Channel, Part};
    use serde_json::{from_value, json};

    use super::*;

    fn instrument(parts: u8, played: &[u8]) -> Instrument {
        let part = |number| Part {
            number,
            channel: number,
            ..Part::default()
        };
        let channel = |channel: &u8| -> Channel {
            from_value(json!({"channel": channel, "notes": [[60, 100, 0, 0]]}))
                .expect("it is a channel")
        };
        Instrument {
            name: "synth".into(),
            parts: (1..=parts).map(part).collect(),
            channels: played.iter().map(channel).collect(),
            ..Instrument::default()
        }
    }

    fn shown(instrument: &Instrument) -> Vec<u8> {
        instrument.played().iter().map(|part| part.number).collect()
    }

    /// Returns the parts with a row at the end. The people play at the start only.
    fn rows(played: &[u8], minutes: i64, plays: &[(i64, &str, bool)], keep: bool) -> Vec<u8> {
        let sequencers: Vec<_> = plays
            .iter()
            .map(|(channel, synthesizer, holds)| {
                let mut each = Sequencer::default();
                each.spec.plays.channel = *channel;
                each.spec.muted = !holds;
                match *synthesizer {
                    "" => each.spec.plays.selector = "true".into(),
                    name => each.spec.plays.synthesizer = name.into(),
                }
                Arc::new(each)
            })
            .collect();
        let players = Players {
            sequencers: &sequencers,
            // This test marks the ones that somebody has to repair with a mute.
            holds: &|each| !each.spec.muted,
        };
        let start = Time::from_nanoseconds(1_797_883_200_000_000_000);
        let mut parts = PlayedParts::default();
        let mut first = instrument(16, played);
        parts.mark(&mut first, "sound-module", &players, keep, start);
        for minute in 1..=minutes {
            let at = start + Span::minutes(minute);
            first = instrument(16, &[]);
            parts.mark(&mut first, "sound-module", &players, keep, at);
        }
        shown(&first)
    }

    #[test]
    fn only_the_parts_that_something_plays_have_a_row() {
        let drums = (10, "sound-module", true);
        let broken = (2, "sound-module", false);
        for (name, played, minutes, plays, keep, want) in [
            ("nothing plays", &[][..], 0, &[][..], false, &[1][..]),
            ("a keyboard", &[3, 5], 0, &[], false, &[3, 5]),
            ("a keyboard, a while ago", &[3], 4, &[], false, &[3]),
            ("a keyboard, long ago", &[3], 6, &[], false, &[1]),
            ("the same in a session", &[3], 6, &[], true, &[3]),
            ("a Sequencer", &[], 0, &[drums], false, &[10]),
            ("it and a keyboard", &[1], 0, &[drums], false, &[1, 10]),
            (
                "one elsewhere",
                &[],
                0,
                &[(10, "another", true)],
                false,
                &[1],
            ),
            ("one by a selector", &[], 0, &[(9, "", true)], false, &[9]),
            // Its own row says why it doesn't play, and its channel is free for a person.
            ("one to repair", &[], 0, &[broken], true, &[]),
            ("a person in place of it", &[2], 0, &[broken], true, &[2]),
            (
                "it and one that plays",
                &[],
                0,
                &[drums, broken],
                true,
                &[10],
            ),
        ] {
            assert_eq!(rows(played, minutes, plays, keep), want, "{name}");
        }
    }

    #[test]
    fn an_instrument_with_few_parts_shows_them_all() {
        let mut few = instrument(4, &[3]);
        let players = Players {
            sequencers: &[],
            holds: &|_| true,
        };
        let now = Time::from_nanoseconds(1_797_883_200_000_000_000);
        PlayedParts::default().mark(&mut few, "sound-module", &players, false, now);
        assert_eq!(shown(&few), [1, 2, 3, 4]);
    }
}
