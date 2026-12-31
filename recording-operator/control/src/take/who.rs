//! Which input somebody played. Nothing but the levels of the tracks can say it, because the
//! tuner has no answer for drums and chords.
//!
//! The rule:
//!
//!  1. An input was played when it got at least 12 dB louder than it is in a quiet room.
//!  2. Of those, the one that rose most is the take: how far it rose, added up over the whole
//!     attempt. It is compared with what it had while the song played and nobody recorded,
//!     because a microphone also hears the loudspeakers.
//!  3. Somebody who sings and plays at once is in the take with both. An input that was nearly
//!     as loud as the first one for some seconds belongs to it.
//!  4. An input that has the notes of an earlier layer hears the loudspeakers. It loses against
//!     any other one. One whose sound was certainly a Sequencer's all the time loses against one
//!     that somebody played for some seconds. A noise is shorter.
//!
//! The key I repairs a wrong answer, so a doubt never loses a take.

use std::cell::RefCell;

use super::tally::{HeardSecond, Tally};
use crate::inputs::InputRow;
use crate::numbers::real;
use crate::time::Span;

/// An input belongs to the take with the first one when it isn't this many decibels quieter, for
/// this many seconds or for a fifth of a shorter take. The first one is measured by its usual
/// loud second, which four of five aren't above. In real sessions, a voice beside a guitar was
/// at most 12 dB quieter, and the guitar alone at least 15 dB quieter in the vocal microphone.
const BESIDE_QUIETER: f64 = 12.0;
const BESIDE_SECONDS: usize = 8;

/// Any other input is named as one that also sounded when it did so for this long, and isn't
/// this much quieter.
const ALSO_PLAYED: Span = Span::millis(500);
const ALSO_QUIETER: f64 = 15.0;

/// How many pitches it takes to call an input an echo, and how many of them have to be the ones
/// of a layer.
const ECHO_NOTES: usize = 10;
const ECHO_SHARE: f64 = 0.7;

struct Score<'a> {
    name: &'a str,
    rose: f64,
    rose_in_room: f64,
    up: Span,
    top: f64,
    is_echo: bool,
    is_program: bool,
    seconds: Vec<HeardSecond>,
}

impl<'a> Score<'a> {
    fn of(row: &'a InputRow, heard: &Tally) -> Self {
        let mut score = Self {
            name: &row.name,
            rose: 0.0,
            rose_in_room: 0.0,
            up: Span::ZERO,
            top: f64::NEG_INFINITY,
            is_echo: false,
            is_program: false,
            seconds: Vec::new(),
        };
        let (mut notes, mut echoes) = (0, 0);
        let (mut up, mut program_up) = (Span::ZERO, Span::ZERO);
        for held in row.tracks.iter().filter_map(|track| heard.get(&track.name)) {
            score.rose = score.rose.max(held.rose);
            score.rose_in_room = score.rose_in_room.max(held.rose_in_room);
            score.up = score.up.max(held.up);
            score.top = score.top.max(held.top);
            score.seconds = louder(&score.seconds, &held.seconds);
            notes += held.notes;
            echoes += held.echoes;
            up += held.up;
            program_up += held.program_up;
        }
        let share = |part: usize| real(i64::try_from(part).unwrap_or(i64::MAX));
        score.is_echo = notes >= ECHO_NOTES && share(echoes) >= ECHO_SHARE * share(notes);
        score.is_program = program_up >= up;
        score
    }
}

/// Returns the names of the rows that belong to the take, the one that rose most first, and the
/// ones that only sounded beside it. Both are empty when nobody played.
fn who_played(rows: &[InputRow], heard: &Tally) -> (Vec<String>, Vec<String>) {
    let of = |row| Score::of(row, heard);
    let mut scores: Vec<_> = rows
        .iter()
        .filter(|row| !row.backing)
        .map(of)
        .filter(|score| score.up > Span::ZERO)
        .collect();
    if scores
        .iter()
        .any(|score| !score.is_program && score.up >= ALSO_PLAYED)
    {
        scores.retain(|score| !score.is_program);
    }
    if scores.iter().any(|score| !score.is_echo) {
        // Somebody can also play an earlier layer again, note for note.
        scores.retain(|score| !score.is_echo);
    }
    scores.sort_by(|one, other| {
        other
            .rose
            .total_cmp(&one.rose)
            .then_with(|| other.rose_in_room.total_cmp(&one.rose_in_room))
    });
    let Some((first, others)) = scores.split_first() else {
        return (Vec::new(), Vec::new());
    };
    let sounded = scores.iter().fold(Vec::new(), |sounded, score| {
        louder(&sounded, &score.seconds)
    });
    let usual = usual_top(&first.seconds, &sounded);
    let (mut take, mut also) = (vec![first.name.to_owned()], Vec::new());
    for score in others {
        if usual
            .is_some_and(|(usual, long)| played_beside(&first.seconds, &score.seconds, usual, long))
        {
            take.push(score.name.to_owned());
        } else if score.up >= ALSO_PLAYED && score.top >= first.top - ALSO_QUIETER {
            also.push(score.name.to_owned());
        }
    }
    (take, also)
}

/// Returns the usual loud second of the first input, and in how many seconds anybody played,
/// which `sounded` says.
fn usual_top(first: &[HeardSecond], sounded: &[HeardSecond]) -> Option<(f64, usize)> {
    let played = first.iter().zip(sounded).filter(|(_, sounded)| sounded.up);
    let mut tops: Vec<f64> = played.map(|(first, _)| first.top).collect();
    tops.sort_by(f64::total_cmp);
    let last = tops.len().checked_sub(1)?;
    Some((tops[last * 4 / 5], tops.len()))
}

/// Whether an input was nearly as loud as the first one for long enough. `usual` and `long` are
/// from [`usual_top`]. A microphone that only hears its neighbor never gets that near, except
/// when the neighbor has one loud moment, so each second is also compared with the same one of
/// the first.
fn played_beside(first: &[HeardSecond], other: &[HeardSecond], usual: f64, long: usize) -> bool {
    let enough = BESIDE_SECONDS.min(long.div_ceil(5).max(1));
    let is_near = |(first, other): &(&HeardSecond, &HeardSecond)| {
        other.rose && other.top > usual.max(first.top) - BESIDE_QUIETER
    };
    first.iter().zip(other).filter(is_near).count() >= enough
}

/// Joins the seconds of two inputs. One of them can have fewer, when the levels came from the
/// mixer for a while and it doesn't have the input.
fn louder(one: &[HeardSecond], other: &[HeardSecond]) -> Vec<HeardSecond> {
    let mut joined = other.to_vec();
    for (held, second) in joined.iter_mut().zip(one) {
        *held = HeardSecond {
            top: held.top.max(second.top),
            up: held.up || second.up,
            rose: held.rose || second.rose,
        };
    }
    joined
}

/// The last answer for an attempt. A page asks for it several times with each line of levels,
/// and an answer takes longer with each second of a take.
#[derive(Clone, Debug, Default)]
pub(super) struct WhoHeard {
    /// How many lines the tallies of the attempt got.
    pub lines: usize,
    last: RefCell<Option<Answer>>,
}

#[derive(Clone, Debug)]
struct Answer {
    lines: usize,
    inside: bool,
    rows: Vec<InputRow>,
    take: Vec<String>,
    also: Vec<String>,
}

impl WhoHeard {
    /// Is [`who_played`] for one of the two tallies of the attempt.
    pub fn ask(
        &self,
        rows: &[InputRow],
        heard: &Tally,
        inside: bool,
    ) -> (Vec<String>, Vec<String>) {
        let mut last = self.last.borrow_mut();
        let is_current = |answer: &&Answer| {
            answer.lines == self.lines
                && answer.inside == inside
                && are_heard_alike(&answer.rows, rows)
        };
        if let Some(answer) = last.as_ref().filter(is_current) {
            return (answer.take.clone(), answer.also.clone());
        }
        let (take, also) = who_played(rows, heard);
        *last = Some(Answer {
            lines: self.lines,
            inside,
            rows: rows.to_vec(),
            take: take.clone(),
            also: also.clone(),
        });
        (take, also)
    }
}

/// Whether [`who_played`] sees no difference between the rows.
fn are_heard_alike(one: &[InputRow], other: &[InputRow]) -> bool {
    let names = |row: &InputRow| (row.name.clone(), row.backing, row.names());
    one.len() == other.len()
        && one
            .iter()
            .zip(other)
            .all(|(one, other)| one == other || names(one) == names(other))
}

#[cfg(test)]
mod tests;
