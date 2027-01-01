//! The chords that somebody hears on the inputs that the Recorder names.

use std::collections::BTreeMap;
use std::sync::Arc;

use super::keyboard::{PlayedKey, chord_in, longest};
use crate::time::{Span, Time};

/// How long the chord finder can say nothing. It sends a line at least each second.
pub const CHORDS_SILENCE: Span = Span::seconds(3);

/// How long a name stays in the lit block when nobody is sure any more. Near each change of a
/// song that people hear at once, that is so for up to a second. A name that comes back within
/// that time was there all along.
pub(super) const CHORD_STAYS: Span = Span::millis(1300);

/// The chords of the inputs, in the order of `spec.chords.inputs`.
#[derive(Clone, Debug, Default, PartialEq)]
#[cfg_attr(test, derive(serde::Deserialize))]
pub struct HeardChords(pub Vec<SongChords>);

/// What somebody hears on one input, on the clock of `control`. A name is empty while
/// something sounds that nobody is sure of.
#[derive(Clone, Debug, Default, PartialEq)]
#[cfg_attr(
    test,
    derive(serde::Deserialize),
    serde(default, rename_all = "camelCase")
)]
pub struct SongChords {
    pub input: String,
    /// When the finder last said something about the input.
    pub heard_at: Time,
    /// The notes that play an instrument, if it has a keyboard. Without both, nobody hears the
    /// input.
    pub keys: Option<Arc<[PlayedKey]>>,
    pub now: String,
    /// When the chord of now began. It's missing while nothing sounds, and `sounded_at` is
    /// when something last did.
    pub from: Time,
    pub sounded_at: Time,
    /// It's empty when nobody is sure.
    pub next: String,
    pub at: Time,
    /// The sure chords before now, oldest first.
    pub past: Vec<PastChord>,
    pub form: Option<SongForm>,
    /// The sure chord that sounded last, until the finder has it among those it heard.
    pub held: PastChord,
    /// When somebody struck the strings in the last seconds, oldest first.
    pub strikes: Vec<Time>,
}

#[derive(Clone, Debug, Default, PartialEq)]
#[cfg_attr(test, derive(serde::Deserialize), serde(default))]
pub struct PastChord {
    pub name: String,
    pub from: Time,
    pub to: Time,
}

/// What comes around again, such as 12 bars. Each half of a bar has a name, or none when the
/// chord before goes on.
#[derive(Clone, Debug, Default, PartialEq)]
#[cfg_attr(test, derive(serde::Deserialize), serde(default))]
pub struct SongForm {
    pub halves: Vec<String>,
    pub began: Time,
    pub bar: Span,
    /// The part of a bar before its second half.
    pub middle: f64,
}

impl SongChords {
    /// Whether anybody hears the input, also while nobody plays.
    pub fn is_there(&self, now: Time) -> bool {
        self.keys.is_some() || !self.heard_at.is_never() && now - self.heard_at < CHORDS_SILENCE
    }

    /// Names the chord of the input in a time, and returns how long it sounded then. For keys,
    /// that is certain at once. The chord finder needs a while for a new chord, and then says
    /// when it began.
    pub fn within(&self, from: Time, to: Time, now: Time) -> (String, Span) {
        if let Some(keys) = &self.keys {
            return chord_in(keys, from, to);
        }
        let mut lasted: BTreeMap<String, Span> = BTreeMap::new();
        for each in self.played(now) {
            let during = each.to.min(to) - each.from.max(from);
            if during > Span::ZERO {
                *lasted.entry(each.name).or_default() += during;
            }
        }
        let (name, most) = longest(&lasted);
        if most < (to - from) / 4 {
            Default::default()
        } else {
            (name, most)
        }
    }

    /// The sure chords with the one of now at the end, oldest first. Two stretches of one
    /// chord with little time between them are one.
    pub(super) fn played(&self, now: Time) -> Vec<PastChord> {
        let sounds = !self.now.is_empty() && !self.from.is_never();
        let last = sounds.then(|| PastChord {
            name: self.now.clone(),
            from: self.from,
            to: now,
        });
        let mut played: Vec<PastChord> = Vec::new();
        for mut each in self.past.iter().cloned().chain(last) {
            if let Some(before) = played.last()
                && each.from - before.to < CHORD_STAYS
                && is_same(&before.name, &each.name)
            {
                each.from = before.from;
                played.pop();
            }
            played.push(each);
        }
        played
    }
}

/// Whether two names can be one chord. The third of a chord is often known after its root, or
/// not any more when the strings fade, and A5 is Am or A then.
pub(super) fn is_same(one: &str, other: &str) -> bool {
    if one == other {
        return true;
    }
    let (Ok(one), Ok(other)) = (one.parse::<chord::Chord>(), other.parse::<chord::Chord>()) else {
        return false;
    };
    let ([root, bass, one @ ..], [other_root, other_bass, other @ ..]) =
        (one.numbers(), other.numbers());
    // Only a root and a fifth.
    let open = [0, 7, 0];
    root == other_root && bass == other_bass && (one == open || other == open)
}

impl HeardChords {
    pub fn is_empty(&self) -> bool {
        self.0.is_empty()
    }

    /// Whether anybody hears one of the inputs.
    pub fn are_there(&self, now: Time) -> bool {
        self.0.iter().any(|each| each.is_there(now))
    }

    /// The chord of the first input that had one in a time. A chord that only rings on from
    /// the time before counts when no other input has one.
    pub fn within(&self, from: Time, to: Time, now: Time) -> (String, Span) {
        let mut best = (String::new(), Span::ZERO);
        for each in &self.0 {
            let found = each.within(from, to, now);
            if found.1 > (to - from) / 3 {
                return found;
            }
            if best.0.is_empty() {
                best = found;
            }
        }
        best
    }

    pub fn names(&self) -> String {
        let names: Vec<&str> = self.0.iter().map(|each| &*each.input).collect();
        match &names[..] {
            [] => String::new(),
            [one] => (*one).to_owned(),
            [others @ .., last] => format!("{} or {last}", others.join(", ")),
        }
    }
}
