//! `GET /state` of the chord finder, a stream of JSON lines.
//!
//! A line comes at each change, and at least once a second. `control` reads it. It looks like
//! this:
//!
//! ```json
//! {"time":1798671600000000000,"inputs":[
//!  {"name":"phone","beat":500000000,
//!   "now":{"name":"Am","from":1798671598200000000,"sure":true},
//!   "next":{"name":"F","at":1798671600200000000,"sure":true},
//!   "heard":[{"name":"G","from":1798671596200000000,"to":1798671598200000000,"sure":true}]},
//!  {"name":"guitar","beat":0,"strikes":[1798671592100000000,1798671599850000000]}]}
//! ```
//!
//! The inputs are always all there, in the order of `spec.chords.inputs`. Every time is in
//! nanoseconds of the wall clock of this machine, and the moment at which somebody hears the
//! sound. `time` is when the line was sent, so that a reader on another machine can translate the
//! others.

use chord_ear::{Heard, State};
use serde::{Deserialize, Serialize};

use super::later::{HeardLater, Span};
use super::sound::{InputSound, Song};
use super::{MILLISECOND, Nanos, SECOND};

/// How long the next chord can be late before nobody knows when it comes.
const NEXT_OVERDUE: Nanos = 500 * MILLISECOND;

/// How long a strike is in the lines.
const STRIKES_LAST: Nanos = 10 * SECOND;

#[derive(Clone, Debug, Default, Deserialize, PartialEq, Serialize)]
#[serde(deny_unknown_fields)]
pub struct Line {
    pub time: i64,
    pub inputs: Vec<ChordsOfInput>,
}

/// What the finder knows of one input.
#[derive(Clone, Debug, Default, Deserialize, PartialEq, Serialize)]
#[serde(deny_unknown_fields)]
pub struct ChordsOfInput {
    pub name: String,
    /// The length of a beat, and 0 while nobody knows it.
    pub beat: i64,
    /// Absent while nothing sounds, and while nobody knows what a player hears.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub now: Option<Now>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub next: Option<Next>,
    /// The chords before `now`, the oldest first.
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub heard: Vec<Past>,
    /// When somebody struck strings or keys in the last 10 seconds, the oldest first.
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub strikes: Vec<i64>,
}

impl ChordsOfInput {
    /// Whether a reader has to know this at once. A strike that is too old for the line is no news.
    pub fn is_news(&self, before: &Self) -> bool {
        let newest = self.strikes.last();
        let strikes = newest.is_some() && newest != before.strikes.last();
        strikes
            || self.name != before.name
            || self.beat != before.beat
            || self.now != before.now
            || self.next != before.next
            || self.heard != before.heard
    }
}

#[derive(Clone, Debug, Deserialize, PartialEq, Serialize)]
#[serde(deny_unknown_fields)]
pub struct Now {
    pub name: String,
    pub from: i64,
    /// Something sounds in any case. When this is false, its name isn't known.
    pub sure: bool,
}

#[derive(Clone, Debug, Deserialize, PartialEq, Serialize)]
#[serde(deny_unknown_fields)]
pub struct Next {
    pub name: String,
    pub at: i64,
    pub sure: bool,
}

#[derive(Clone, Debug, Deserialize, PartialEq, Serialize)]
#[serde(deny_unknown_fields)]
pub struct Past {
    pub name: String,
    pub from: i64,
    pub to: i64,
    pub sure: bool,
}

/// The present, on both clocks.
#[derive(Clone, Copy, Debug)]
pub struct Moment {
    pub monotonic: Nanos,
    pub wall: Nanos,
}

impl Moment {
    /// Returns a time on the wall clock, to a millisecond. A finer one would change in each line,
    /// because the two clocks are never read at the same moment.
    fn stamp(&self, at: Nanos) -> i64 {
        let exact = self.wall + (at - self.monotonic);
        (exact + MILLISECOND / 2).div_euclid(MILLISECOND) * MILLISECOND
    }
}

/// Says what somebody hears of an input now.
///
/// `starting` means that the splitter says that a song is on its way and nobody hears it yet.
pub fn of_input(
    name: &str,
    sound: &InputSound,
    later: &HeardLater,
    starting: bool,
    now: Moment,
    known: &mut State,
) -> ChordsOfInput {
    let mut line = ChordsOfInput {
        name: name.to_owned(),
        ..ChordsOfInput::default()
    };
    let mut hears = later.at(now.monotonic);
    if let Some((span, sent)) = hears {
        if let Some(song) = sound.at(sent) {
            tell(&mut line, later, song, span, sent, now, known);
        }
        if starting && let Some(now) = line.now.take() {
            // The delay is only about right, so this chord is still the next one.
            line.next = Some(Next {
                name: now.name,
                at: now.from,
                sure: now.sure,
            });
        }
    } else {
        hears = later.soon(now.monotonic).map(|span| (span, span.from));
    }
    if let Some((span, sent)) = hears
        && line.now.is_none()
        && line.next.is_none()
    {
        line.next = after(sound, sent, span, now, known);
    }
    // As when the splitter needs longer to start than it said.
    let overdue = now.stamp(now.monotonic - NEXT_OVERDUE);
    line.next = line.next.filter(|next| next.at >= overdue);
    line.strikes = strikes(sound, later, now);
    line
}

/// Returns when somebody heard the strikes of the last seconds.
fn strikes(sound: &InputSound, later: &HeardLater, now: Moment) -> Vec<i64> {
    let mut strikes = Vec::new();
    for song in &sound.songs {
        for place in song.ear.strikes() {
            let sent = song.sent(place);
            let heard = later.heard(sent, sent + 1).map(|(from, _)| from);
            let is_shown = |at: &Nanos| (0..STRIKES_LAST).contains(&(now.monotonic - at));
            strikes.extend(heard.filter(is_shown).map(|at| now.stamp(at)));
        }
    }
    strikes
}

/// Writes what an ear knows about the place in a song that somebody hears now.
fn tell(
    line: &mut ChordsOfInput,
    later: &HeardLater,
    song: &Song,
    span: Span,
    sent: Nanos,
    now: Moment,
    known: &mut State,
) {
    song.ear.at(song.place(sent), known);
    line.beat = known.beat;
    if let Some(chord) = &known.now {
        let heard = later.heard(song.sent(chord.from), sent + 1);
        line.now = Some(Now {
            name: chord.chord.name().to_owned(),
            from: now.stamp(heard.map_or(sent + span.delay, |(from, _)| from)),
            sure: chord.sure,
        });
    }
    if let Some(chord) = &known.next {
        line.next = next_in(span, song, chord, now);
    }
    let past = known.past.iter().filter_map(|chord| {
        let (from, to) = later.heard(song.sent(chord.from), song.sent(chord.to))?;
        Some(Past {
            name: chord.chord.name().to_owned(),
            from: now.stamp(from),
            to: now.stamp(to),
            sure: chord.sure,
        })
    });
    line.heard = past.collect();
}

/// Returns `None` for a chord that nobody will hear with this delay.
fn next_in(span: Span, song: &Song, chord: &Heard, now: Moment) -> Option<Next> {
    let sent = song.sent(chord.from);
    let is_heard = span.to.is_none_or(|to| sent < to);
    is_heard.then(|| Next {
        name: chord.chord.name().to_owned(),
        at: now.stamp(sent + span.delay),
        sure: chord.sure,
    })
}

/// Returns the first chord that a player hears after a silence, when the finder has heard it
/// already.
fn after(
    sound: &InputSound,
    sent: Nanos,
    span: Span,
    now: Moment,
    known: &mut State,
) -> Option<Next> {
    for song in &sound.songs {
        if !song.over && song.ear.heard() == 0 || song.ended_before(sent) {
            continue;
        }
        let place = song.place(sent);
        song.ear.at(place, known);
        if let Some(first) = known.now.as_mut().filter(|now| now.sure) {
            first.from = first.from.max(place);
            return next_in(span, song, first, now);
        }
        if let Some(next) = &known.next {
            return next_in(span, song, next, now);
        }
    }
    None
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_stamp_is_the_same_in_the_next_line() {
        let stamp = |later: Nanos| {
            let now = Moment {
                monotonic: 5_000_000_123 + later,
                wall: 1_798_671_600_000_400_000 + later + later % 777,
            };
            now.stamp(4_000_000_123)
        };
        assert_eq!(stamp(0), 1_798_671_599_000_000_000);
        assert_eq!(stamp(50_123_456), stamp(0));
    }
}
