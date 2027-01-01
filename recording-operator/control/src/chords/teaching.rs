//! Teaching the clock a loop: somebody presses L and plays, and each half of a bar gets the
//! chord that they held for most of it. `spec.clock.loop.learn` says so for everybody else, and
//! the loop of before stays in `bars` until the last bar is over.
//!
//! The chords are those of `spec.chords.inputs`: for each half, of the first input that had one.
//! The page has the bars, so it asks each input for the chord of a stretch of time. An input
//! with keys knows it at once, and one with only its sound up to a second later. So the last
//! halves are heard again and again until then, also after the end of the loop.

use recording::{Learn, Loop, LoopBegin, Tempo};
use screen_contract::{ChordPlace, Loop as DrawnLoop, Page};

use super::looped::{bar_of, count, half_of, lasts_a_bar};
use super::saving::begin_of;
use super::{LONGEST_LOOP, SURELY_HELD};
use crate::clock::{ClockHearing, Going};
use crate::facts::Facts;
use crate::keys::KeyPress;
use crate::numbers::{real, whole};
use crate::pages::{Actions, ENDED_ALONE, Pages, TWICE_PRESSED, hint};
use crate::time::{Span, Time};

/// How many bars somebody teaches when there is no loop yet.
const USUAL_LOOP: usize = 4;

/// How long nobody can hear any input while somebody teaches, as when a connection breaks.
const INPUTS_COME_BACK: Span = Span::seconds(2);

/// How long after a half its chord can still get its name.
const SURELY_KNOWN: Span = Span::seconds(2);

const TRY_AGAIN: &str = "Press L to try again";

/// What the page heard of a loop that somebody teaches.
#[derive(Clone, Debug, Default)]
pub struct Taught {
    begins: LoopBegin,
    /// The halves of the bars before the one that plays, and when that one began.
    half: usize,
    from: Time,
    /// Each half that is over.
    halves: Vec<Half>,
    /// Some bars were over before this program heard anything, and the Recorder doesn't have
    /// them.
    lost: bool,
}

#[derive(Clone, Debug, Default)]
struct Half {
    /// It's empty when nobody played.
    chord: String,
    /// They are missing for a half that another `control` heard.
    from: Time,
    to: Time,
}

impl Half {
    fn named(chord: &str) -> Self {
        Self {
            chord: chord.to_owned(),
            ..Self::default()
        }
    }

    fn can_change(&self, now: Time) -> bool {
        !self.to.is_never() && now - self.to < SURELY_KNOWN
    }
}

impl Taught {
    /// Takes the half that is over.
    fn add(&mut self, f: &Facts, from: Time, to: Time) {
        let (chord, _) = f.heard_chords().within(from, to, f.now);
        self.halves.push(Half { chord, from, to });
    }

    /// Asks for the chords of the last halves again.
    fn hear_again(&mut self, f: &Facts) {
        for half in self.halves.iter_mut().filter(|half| half.can_change(f.now)) {
            let (chord, _) = f.heard_chords().within(half.from, half.to, f.now);
            if !chord.is_empty() {
                half.chord = chord;
            }
        }
    }

    /// Whether no half can get another name any more. Keys have theirs at once.
    fn knows(&self, f: &Facts) -> bool {
        let by_sound = f
            .heard_chords()
            .0
            .iter()
            .any(|heard| heard.keys.is_none() && heard.is_there(f.now));
        !by_sound || !self.halves.iter().any(|half| half.can_change(f.now))
    }

    fn bars_of(&self, length: usize) -> Vec<String> {
        let mut bars = bars_of_halves(&self.halves);
        bars.truncate(length);
        bars
    }
}

/// What the halves are as bars of a loop. The last one can be half over.
fn bars_of_halves(halves: &[Half]) -> Vec<String> {
    let mut last = String::new();
    let mut bars = Vec::new();
    for pair in halves.chunks(2) {
        let first = &*pair[0].chord;
        let second = pair.get(1).map_or("", |half| &*half.chord);
        let bar = if second.is_empty() || second == first {
            first.to_owned()
        } else if first.is_empty() && (last.is_empty() || last == second) {
            second.to_owned()
        } else if first.is_empty() {
            format!("{last} {second}")
        } else {
            format!("{first} {second}")
        };
        if let Some(name) = bar.split_whitespace().last() {
            name.clone_into(&mut last);
        }
        bars.push(bar);
    }
    bars
}

/// A loop that is complete and plays, whose last chords can still get a name.
#[derive(Clone, Debug)]
pub struct LateChords {
    taught: Taught,
    /// What the loop has of it so far.
    bars: Vec<String>,
}

/// Which bar of a loop plays that somebody teaches, from 0. There is none before the first one
/// and while nobody knows it.
fn place_taught(learn: &Learn, heard: &ClockHearing) -> Option<usize> {
    let plays = matches!(heard.state, Going::Running | Going::Stopping);
    (heard.run == learn.start_at && plays && heard.bar >= learn.bar)
        .then(|| count(heard.bar - learn.bar))
}

/// How long an L at the begin of a bar still ends the loop with the bar before, in beats.
const HALF_A_BEAT: f64 = 0.5;

/// How many bars a loop has that somebody ends at this moment. There is none before the first
/// bar.
fn length_at_end(learn: &Learn, heard: &ClockHearing, when: Time) -> Option<usize> {
    let at = place_taught(learn, heard)?;
    let on_the_beat = at > 0 && !heard.beats_at.is_never() && heard.over(when) < HALF_A_BEAT;
    Some(if on_the_beat { at } else { at + 1 })
}

fn has_chord(bars: &[String]) -> bool {
    bars.iter().any(|bar| !bar.is_empty())
}

/// What the clock has when nobody taught it anything.
fn what_stays<'a>(chords: &Loop, otherwise: &'a str) -> &'a str {
    if chords.bars.is_empty() {
        otherwise
    } else {
        "The old loop stays"
    }
}

fn bars_word(count: usize) -> String {
    if count == 1 {
        "1 bar".into()
    } else {
        format!("{count} bars")
    }
}

/// The first halves of what was heard already.
fn halves_of(bars: &[String], count: usize) -> Vec<Half> {
    let split = |bar: &String| {
        let mut names = bar.split_whitespace();
        [
            names.next().unwrap_or_default(),
            names.next().unwrap_or_default(),
        ]
        .map(Half::named)
    };
    let mut out: Vec<Half> = bars.iter().flat_map(split).collect();
    out.resize_with(count, Half::default);
    out
}

/// How early a chord can come and still belong to the half bar that follows, because people
/// play into the beat: an eighth, but at most a quarter of the shorter half. Otherwise a chord
/// on the beat of a short half would fill no more than half of its time.
fn early_of(tempo: Tempo) -> Span {
    if tempo.beats_per_minute <= 0.0 || tempo.unit <= 0 {
        return Span::ZERO;
    }
    let mut half = half_of(tempo);
    let other = real(tempo.beats) - half;
    if other > 0.0 {
        half = half.min(other);
    }
    let beats = (real(tempo.unit) / 8.0).min(half / 4.0);
    Span::from_seconds(60.0 / tempo.beats_per_minute * beats)
}

impl Pages {
    /// Begins a new loop with the next bar. When the clock stands, it starts, and the loop
    /// begins after the count-in.
    pub(super) fn teach(&mut self, f: &Facts) {
        if f.now < self.teaches_at {
            return;
        }
        let heard_chords = f.heard_chords();
        if heard_chords.is_empty() {
            self.complain(f, "The Recorder has no inputs for chords, so nobody hears yours. Press → to type them, or set spec.chords.inputs");
            return;
        }
        if !heard_chords.are_there(f.now) {
            let names = heard_chords.names();
            self.complain(f, format!("Nobody hears {names} now. The condition ChordsReady says why. Press → to type your chords"));
            return;
        }
        let mut chords = self.loop_now(f);
        let heard = f.clock.heard();
        let (start_at, bar) = if heard.state == Going::Unknown
            && !f.clock.wanted_start().is_empty()
            && !f.clock.is_unseen()
        {
            self.complain(
                f,
                "The screen doesn't know yet whether the clock runs. Try again in a moment",
            );
            return;
        } else if !self.clock_goes(f) {
            if f.clock.is_unseen() {
                self.complain(f, "The screen can't see the bars, so nobody can teach a loop. The condition ClockReady says why");
                return;
            }
            let Some(run) = self.start_clock(f) else {
                return;
            };
            (run, 1)
        } else if heard.state == Going::Running && heard.bar < 0 {
            self.complain(
                f,
                "The screen doesn't know which bar plays. Try again in the next bar",
            );
            return;
        } else if heard.state == Going::Running {
            (heard.run, heard.bar + 1)
        } else {
            // It starts now.
            (f.clock.wanted_start().to_owned(), 1)
        };
        let length = if chords.bars.is_empty() {
            USUAL_LOOP
        } else {
            chords.bars.len()
        };
        let learn = Learn {
            start_at,
            bar,
            length: bar_of(length),
            ..Learn::default()
        };
        self.saving.begin(&begin_of(&learn));
        // A loop that is off stays off until the new one is complete.
        chords.learn = Some(learn);
        self.write_loop(chords);
        (self.taught, self.late, self.deaf_since) = (None, None, Time::NEVER);
        self.teaches_at = f.now + TWICE_PRESSED;
    }

    /// Ends the loop with the bar that plays. In the first half beat of a bar it ends with the
    /// one before, because people press on the beat. Before the first bar, it takes the L back.
    pub(super) fn end_teaching(&mut self, f: &Facts, k: &KeyPress) {
        if f.now < self.teaches_at {
            return;
        }
        self.teaches_at = f.now + TWICE_PRESSED;
        let chords = self.loop_now(f);
        let length = chords
            .learn
            .as_ref()
            .and_then(|learn| length_at_end(learn, &f.clock.heard(), k.when(f.now)));
        match length {
            Some(length) => self.set_length(chords, length),
            None => self.give_up(f),
        }
    }

    /// Whether L would change anything. When the loop ends with this bar already, it does so only
    /// in the first half beat.
    pub(super) fn can_end_teaching(&self, f: &Facts, learn: &Learn) -> bool {
        length_at_end(learn, &f.clock.heard(), f.now)
            .is_none_or(|length| bar_of(length) != learn.length)
    }

    /// The time until L would change nothing any more ([`Self::can_end_teaching`]). It's in the
    /// middle of a beat, and at other times the page changes with the beats.
    pub(crate) fn end_due(&self, f: &Facts) -> Option<Span> {
        let learn = self.loop_now(f).learn?;
        let heard = f.clock.heard();
        let is_last = place_taught(&learn, &heard).is_some_and(|at| bar_of(at + 1) == learn.length);
        let beats = HALF_A_BEAT - heard.over(f.now);
        if !is_last || !heard.counts() || beats <= 0.0 {
            return None;
        }
        let left = beats * 60.0 / heard.tempo.beats_per_minute;
        Some(Span::millis(whole((left * 1000.0).ceil())))
    }

    fn set_length(&mut self, mut chords: Loop, length: usize) {
        if let Some(learn) = chords
            .learn
            .as_mut()
            .filter(|learn| learn.length != bar_of(length))
        {
            learn.length = bar_of(length);
            learn.heard.truncate(length);
            self.write_loop(chords);
        }
    }

    /// Makes the loop longer or shorter, but never shorter than what is played.
    pub(super) fn change_length(&mut self, f: &Facts, by: i64) {
        let chords = self.loop_now(f);
        if let Some(learn) = &chords.learn {
            let at = place_taught(learn, &f.clock.heard()).unwrap_or(0);
            let length = count(learn.length + by).max(at + 1).min(LONGEST_LOOP);
            self.set_length(chords, length);
        }
    }

    /// Leaves the loop as it was before L.
    pub(super) fn give_up(&mut self, f: &Facts) {
        self.drop_teaching(f);
        self.teaches_at = f.now + TWICE_PRESSED;
    }

    fn drop_teaching(&mut self, f: &Facts) {
        let mut chords = self.loop_now(f);
        if let Some(learn) = chords.learn.take() {
            self.end_teaching_with(f, begin_of(&learn), chords);
        }
    }

    /// Is for J while the API server refuses the writes. The clock goes on then, and so would
    /// the teaching. In the last bar it ends by itself.
    pub(crate) fn leave_teaching(&mut self, f: &Facts) {
        let Some(learn) = self.loop_now(f).learn.filter(|_| self.saving.failures > 0) else {
            return;
        };
        let at = place_taught(&learn, &f.clock.heard()).unwrap_or(0);
        if bar_of(at) < learn.length - 1 {
            self.drop_teaching(f);
        }
    }

    /// Hears the chords, and writes the loop after its last bar. It also does that for a loop
    /// that somebody else began to teach.
    pub(crate) fn follow_teaching(&mut self, f: &Facts) {
        let (mut chords, heard) = (self.loop_now(f), f.clock.heard());
        let Some(learn) = chords.learn.clone() else {
            self.taught = None;
            self.correct_taught(f, chords);
            return;
        };
        let ours = heard.run == learn.start_at;
        let stood = heard.state == Going::Stopped
            && (ours || self.clock.run == learn.start_at && !self.clock.waits());
        if stood || f.clock.wanted_start() != learn.start_at && !(heard.goes() && ours) {
            self.clock_left(f, &chords, &learn);
            return;
        }
        if self.inputs_gone(f) {
            self.drop_without_inputs(f, &chords);
            return;
        }
        let Some(at) = place_taught(&learn, &heard) else {
            return;
        };
        let (mut half, mut from) = (2 * at, f.now);
        if !heard.beats_at.is_never() && heard.tempo.beats_per_minute > 0.0 {
            let mut over = heard.over(f.now);
            if over >= half_of(heard.tempo) && heard.tempo.beats > 1 {
                half += 1;
                over -= half_of(heard.tempo);
            }
            from = from + -Span::from_seconds(over * 60.0 / heard.tempo.beats_per_minute);
        }
        let length = count(learn.length);
        let begins = begin_of(&learn);
        // After a restart of control, the bars before are in the Recorder. The ones that the
        // API server refused until then are nowhere.
        let mut taught = self
            .taught
            .take()
            .filter(|taught| taught.begins == begins)
            .unwrap_or_else(|| Taught {
                begins,
                half,
                from,
                halves: halves_of(&learn.heard, half),
                lost: learn.heard.len() < at.min(length),
            });
        if half > taught.half && taught.half < 2 * length {
            if !f.heard_chords().are_there(f.now) {
                // The chord of this half is there again when an input is.
                self.taught = Some(taught);
                return;
            }
            let early = -early_of(heard.tempo);
            taught.add(f, taught.from + early, from + early);
            if taught.halves.len() < half {
                taught.halves.resize_with(half, Half::default);
            }
            (taught.half, taught.from) = (half, from);
        }
        taught.hear_again(f);
        let bars = bars_of_halves(&taught.halves);
        self.taught = Some(taught);
        if at >= length {
            self.learned(f, &chords, &learn);
        } else if bars != learn.heard && !self.saving.waits(f.now) {
            chords.learn = Some(Learn {
                heard: bars,
                ..learn
            });
            self.write_loop(chords);
        }
    }

    /// Whether nobody hears any input for a while. A connection can end for a moment.
    fn inputs_gone(&mut self, f: &Facts) -> bool {
        if f.heard_chords().are_there(f.now) {
            self.deaf_since = Time::NEVER;
            return false;
        }
        if self.deaf_since.is_never() {
            self.deaf_since = f.now;
        }
        f.now - self.deaf_since >= INPUTS_COME_BACK
    }

    fn drop_without_inputs(&mut self, f: &Facts, chords: &Loop) {
        self.drop_teaching(f);
        let why = if f.heard_chords().is_empty() {
            format!(
                "The Recorder has no inputs for chords any more. {}",
                what_stays(chords, "Press → to type them")
            )
        } else {
            format!(
                "Nobody hears {} any more. {}",
                f.heard_chords().names(),
                what_stays(chords, TRY_AGAIN)
            )
        };
        self.complain(f, why);
    }

    /// Is for a clock that stopped, or that somebody started again. A loop whose last bar was
    /// heard is complete.
    fn clock_left(&mut self, f: &Facts, chords: &Loop, learn: &Learn) {
        let length = count(learn.length);
        let heard_last =
            |taught: &Taught| taught.begins == begin_of(learn) && taught.half + 2 >= 2 * length;
        if self.taught.as_ref().is_some_and(heard_last) {
            if self.inputs_gone(f) {
                // The end of the loop is missing.
                self.drop_without_inputs(f, chords);
                return;
            }
            if !f.heard_chords().are_there(f.now) {
                return;
            }
            if let Some(taught) = &mut self.taught {
                if taught.half < 2 * length {
                    taught.add(f, taught.from, f.now);
                    taught.half += 1;
                }
                taught.hear_again(f);
            }
            self.learned(f, chords, learn);
            return;
        }
        self.drop_teaching(f);
        if self.complaint.is_empty() {
            self.complain(
                f,
                format!(
                    "The clock stopped before the loop was complete. {}",
                    what_stays(chords, TRY_AGAIN)
                ),
            );
        }
    }

    /// Writes the loop that somebody taught.
    fn learned(&mut self, f: &Facts, chords: &Loop, learn: &Learn) {
        let length = count(learn.length);
        let Some(taught) = self.taught.clone() else {
            return;
        };
        let bars = taught.bars_of(length);
        if !has_chord(&bars) && !taught.knows(f) {
            // A chord can still get its name.
            return;
        }
        // Somebody who wanted to end it here presses a little late, and would begin another
        // one.
        self.teaches_at = f.now + ENDED_ALONE;
        if !has_chord(&bars) {
            self.drop_teaching(f);
            self.complain(
                f,
                format!(
                    "No chord was heard in {}. {}",
                    bars_word(length),
                    what_stays(chords, TRY_AGAIN)
                ),
            );
            return;
        }
        let begins = begin_of(learn);
        self.end_teaching_with(
            f,
            begins.clone(),
            Loop {
                bars: bars.clone(),
                begins: Some(begins),
                ..Loop::default()
            },
        );
        let lost = taught.lost;
        self.late = Some(LateChords { taught, bars });
        if lost {
            self.complain(f, "A part of the loop got lost. Press ← to type it");
        }
    }

    /// Puts the chords into the loop whose names came after its last bar. The Sequencers don't
    /// wait for them. When somebody else changed the loop meanwhile, theirs stays.
    fn correct_taught(&mut self, f: &Facts, mut chords: Loop) {
        if f.clock.unwritten {
            return;
        }
        self.late
            .take_if(|late| late.taught.knows(f) || chords.bars != late.bars);
        let waits = self.saving.waits(f.now);
        if let Some(late) = self.late.as_mut().filter(|_| !waits) {
            late.taught.hear_again(f);
            let bars = late.taught.bars_of(late.bars.len());
            if bars != late.bars {
                late.bars.clone_from(&bars);
                chords.bars = bars;
                self.write_loop(chords);
            }
        }
    }

    /// Shows what was heard so far, and what somebody plays now.
    pub(super) fn draw_teaching(&self, f: &Facts, learn: &Learn) -> DrawnLoop {
        let length = count(learn.length);
        let mut drawn = DrawnLoop {
            bars: vec![Vec::new(); length],
            taught: true,
            ..DrawnLoop::default()
        };
        let heard = f.clock.heard();
        let Some(at) = place_taught(learn, &heard) else {
            drawn.next = Some(ChordPlace { bar: 1, chord: 1 });
            return drawn;
        };
        if at >= length {
            return drawn;
        }
        let mut now = ChordPlace {
            bar: at + 1,
            chord: 1,
        };
        lasts_a_bar(&mut drawn, f);
        if let Some(taught) = &self.taught {
            let mut halves = taught.halves.clone();
            if halves.len() == taught.half {
                let (name, lasted) =
                    f.heard_chords()
                        .within(taught.from + -early_of(heard.tempo), f.now, f.now);
                if lasted >= SURELY_HELD {
                    halves.push(Half::named(&name));
                }
            }
            for (place, bar) in drawn.bars.iter_mut().zip(bars_of_halves(&halves)) {
                *place = bar.split_whitespace().map(str::to_owned).collect();
            }
            now.chord = drawn.bars[at].len().max(1);
        }
        drawn.now = Some(now);
        drawn
    }
}

/// Adds the keys of the loop. The others still work, and are in the list of all keys.
pub(crate) fn teaching_foot(page: &mut Page, learn: &Learn, actions: &Actions) {
    hint(page, actions.contains_key("l"), "l", "end here");
    hint(page, true, "← →", &bars_word(count(learn.length)));
    hint(page, actions.contains_key("esc"), "esc", "give up");
}
