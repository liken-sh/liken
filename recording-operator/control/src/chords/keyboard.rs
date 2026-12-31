//! The chords that somebody plays on a keyboard.

use std::collections::BTreeMap;
use std::sync::Arc;

use super::{PastChord, SURELY_HELD, SongChords};
use crate::time::{Span, Time};

/// How long keys have to be down together for the live view, which has no bars to compare them
/// with. Two notes of a melody overlap for a shorter time.
const CHORD_HELD: Span = Span::millis(150);

/// How old a key can be that the live view needs. Its line has two chords of the past.
const CHORDS_ON_LINE: Span = Span::seconds(15);

/// A note of a keyboard, with the time that the pedal adds.
#[derive(Clone, Debug, Default, PartialEq)]
#[cfg_attr(test, derive(serde::Deserialize), serde(default))]
pub struct PlayedKey {
    pub port: String,
    pub key: u8,
    pub start: Time,
    pub end: Time,
    /// It still sounds.
    pub down: bool,
}

/// The chords of an instrument from the keys that play it. Keys that are down together for a
/// while are a chord, and everything else sounds without a name.
pub fn chords_of_keys(input: &str, keys: Vec<PlayedKey>, now: Time) -> SongChords {
    struct Move {
        at: Time,
        key: u8,
        down: bool,
    }
    let mut moves = Vec::new();
    for each in &keys {
        let end = each.end.min(now);
        if now - end < CHORDS_ON_LINE {
            moves.push(Move {
                at: each.start,
                key: each.key,
                down: true,
            });
            moves.push(Move {
                at: end,
                key: each.key,
                down: false,
            });
        }
    }
    moves.sort_by_key(|each| (each.at, each.down));

    let mut heard = SongChords {
        input: input.to_owned(),
        keys: Some(Arc::from(keys)),
        ..SongChords::default()
    };
    let mut down = [0_i32; 128];
    let mut stretches: Vec<PastChord> = Vec::new();
    let mut joins = false;
    for (index, each) in moves.iter().enumerate() {
        down[usize::from(each.key & 127)] += if each.down { 1 } else { -1 };
        let until = moves.get(index + 1).map_or(now, |next| next.at);
        if until <= each.at {
            continue;
        }
        let together: chord::Keys = (0..128).filter(|key| down[usize::from(*key)] > 0).collect();
        if together.is_empty() {
            joins = false;
            continue;
        }
        let name = together
            .chord()
            .filter(|_| together.notes() > 1)
            .map_or_else(String::new, |found| found.to_string());
        heard.sounded_at = until;
        match stretches.last_mut() {
            Some(last) if joins && last.to == each.at && last.name == name => last.to = until,
            _ => stretches.push(PastChord {
                name,
                from: each.at,
                to: until,
            }),
        }
        joins = true;
    }
    let last = stretches.len().saturating_sub(1);
    for (index, mut each) in stretches.into_iter().enumerate() {
        if each.to - each.from < CHORD_HELD {
            each.name.clear();
        }
        if index == last && each.to == now {
            (heard.now, heard.from) = (each.name, each.from);
        } else if !each.name.is_empty() {
            heard.past.push(each);
        }
    }
    heard
}

/// Names the chord that somebody held for most of a time, and returns how long that was. The
/// name is empty when there was none.
///
/// Notes have to sound together, because one after the other is a melody. Three together say
/// more than two. Two of them count when they sound for a good part of the time, or when
/// hardly a note was alone: in a melody, a note often begins before the last one ends.
pub fn chord_in(keys: &[PlayedKey], from: Time, to: Time) -> (String, Span) {
    let within: Vec<_> = keys
        .iter()
        .filter(|each| each.start < to && each.end > from)
        .collect();
    let mut edges: Vec<Time> = within
        .iter()
        .flat_map(|each| [each.start.max(from), each.end.min(to)])
        .collect();
    edges.sort_unstable();

    // Each name has the time that it sounded.
    let mut pairs = BTreeMap::new();
    let mut chords = BTreeMap::new();
    let mut alone = Span::ZERO;
    for edge in edges.windows(2) {
        let (begin, end) = (edge[0], edge[1]);
        if end <= begin {
            continue;
        }
        let down: chord::Keys = within
            .iter()
            .filter(|each| each.start <= begin && each.end >= end)
            .map(|each| each.key)
            .collect();
        match (down.notes(), down.chord()) {
            (1, _) => alone += end - begin,
            (2, Some(found)) => *pairs.entry(found.to_string()).or_default() += end - begin,
            (_, Some(found)) => *chords.entry(found.to_string()).or_default() += end - begin,
            _ => {}
        }
    }
    let whole = to - from;
    let (name, lasted) = longest(&chords);
    if lasted >= whole / 10 || lasted >= SURELY_HELD {
        return (name, lasted);
    }
    let (pair, together) = longest(&pairs);
    if together >= SURELY_HELD && (together >= whole / 4 || together >= alone) {
        return (pair, together);
    }
    (String::new(), Span::ZERO)
}

/// The name with the most time. Of two with the same time, it's the first one in the alphabet,
/// so that the page doesn't jump between them.
pub(super) fn longest(held: &BTreeMap<String, Span>) -> (String, Span) {
    let mut best: Option<(&String, Span)> = None;
    for (name, lasted) in held {
        if best.is_none_or(|(_, most)| *lasted > most) {
            best = Some((name, *lasted));
        }
    }
    best.map_or_else(Default::default, |(name, lasted)| (name.clone(), lasted))
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn the_chord_that_somebody_played() {
        let begin = Time::from_nanoseconds(1_797_883_200_000_000_000);
        for (name, keys, want) in [
            ("nothing", &[][..], ""),
            (
                "most of the time",
                &[
                    (57, 0, 300),
                    (60, 0, 1000),
                    (64, 0, 300),
                    (53, 300, 1000),
                    (57, 301, 1000),
                ],
                "F",
            ),
            (
                "a bass note before it",
                &[
                    (45, 0, 1000),
                    (57, 700, 1000),
                    (60, 700, 1000),
                    (64, 700, 1000),
                ],
                "Am",
            ),
            (
                "one key after the other",
                &[(48, 0, 240), (52, 250, 490), (55, 500, 740)],
                "",
            ),
            ("one low note", &[(45, 0, 900)], ""),
            ("two short notes", &[(45, 0, 120), (52, 0, 120)], "A5"),
            (
                "a low melody",
                &[(45, 0, 400), (52, 300, 700), (48, 650, 1000)],
                "",
            ),
            ("two notes", &[(45, 0, 900), (52, 0, 900)], "A5"),
            (
                "before and after the half bar",
                &[(45, -500, 0), (48, 1000, 1500)],
                "",
            ),
        ] {
            let keys: Vec<_> = keys
                .iter()
                .map(|&(key, from, to)| PlayedKey {
                    port: "keys".into(),
                    key,
                    start: begin + Span::millis(from),
                    end: begin + Span::millis(to),
                    down: false,
                })
                .collect();
            assert_eq!(
                chord_in(&keys, begin, begin + Span::seconds(1)).0,
                want,
                "{name}"
            );
        }
    }
}
