//! Teaching the clock a loop. L listens, and the first chord begins bar 1. Each half of a bar gets
//! the chord that somebody held for most of it. Two bars without a strum end the loop, and it
//! begins again at its first bar.
//!
//! When the clock stands, L starts it with a count-in that has no end (`spec.clock.loop.listen`).
//! Each beat can then become the first one of bar 1. When the band plays already, bar 1 is at one
//! of its bar lines, and `learn` keeps the bass silent.
//!
//! The chords are those of `spec.chords.inputs`: for each half, of the first input that had one.
//! An input with keys knows its chord at once, and one with only its sound up to a second later. So
//! the last halves are heard again and again until then, also after the end of the loop.

#[cfg(test)]
mod tests;

use std::collections::BTreeMap;

use recording::{Learn, Listen, Loop, LoopBegin, Tempo};
use screen_contract::{ChordPlace, Loop as DrawnLoop, Page};

use super::heard::{SongChords, is_same};
use super::looped::{bar_of, count, half_of, lasts};
use super::saving::begin_of;
use super::{LONGEST_LOOP, SURELY_HELD};
use crate::clock::{ClockHearing, Going};
use crate::facts::Facts;
use crate::keys::KeyPress;
use crate::numbers::{real, whole};
use crate::pages::{Actions, ENDED_ALONE, Pages, TWICE_PRESSED, hint};
use crate::time::{Span, Time};

/// How many bars without a strum end a loop.
const QUIET_BARS: usize = 2;

/// Loops have these lengths so often that one more bar with a single strum is a landing.
const USUAL_LENGTHS: [usize; 4] = [4, 8, 12, 16];

/// How many bars the page shows at least, and the step in which it shows more.
const SHOWN_BARS: usize = 4;

/// How long nobody can hear any input while somebody teaches, as when a connection breaks.
const INPUTS_COME_BACK: Span = Span::seconds(2);

/// How long after a half its chord can still get its name.
const SURELY_KNOWN: Span = Span::seconds(2);

/// How far the strike of a chord can be from the time at which the finder says it began.
const SAME_STRIKE: Span = Span::millis(350);

/// Strikes that are closer together are one strum.
const ONE_STRUM: Span = Span::millis(150);

/// How long the Recorder and the conductor take at most until they have the loop.
const WRITE_TIME: Span = Span::millis(250);

/// How much earlier than necessary the page ends a loop. A timer fires a little late, and the
/// clock would then need one bar more.
const TIMERS_ARE_LATE: Span = Span::millis(100);

/// How early a strum can be and still be meant for the bar line, in beats.
const ON_TIME: f64 = 0.15;

/// How long an L at the begin of a bar still ends the loop with the bar before, in beats.
const HALF_A_BEAT: f64 = 0.5;

const TRY_AGAIN: &str = "Press L to try again";

/// What the page heard of a loop.
#[derive(Clone, Debug, Default)]
pub struct Taught {
    halves: Vec<Half>,
}

#[derive(Clone, Debug, Default)]
struct Half {
    /// It's empty when nobody played.
    chord: String,
    from: Time,
    to: Time,
}

impl Half {
    fn can_change(&self, now: Time) -> bool {
        now - self.to < SURELY_KNOWN
    }
}

impl Taught {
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

/// A loop that is complete, whose last chords can still get a name.
#[derive(Clone, Debug)]
pub struct LateChords {
    taught: Taught,
    /// What the loop has of it so far.
    bars: Vec<String>,
}

/// Somebody teaches a loop, or is about to.
#[derive(Clone, Debug)]
pub struct Listening {
    /// The `startAt` of the clock.
    run: String,
    /// The count-in of this start goes on until the loop is complete.
    waits: bool,
    /// Chords from before don't count.
    since: Time,
    played: Option<Played>,
    /// The bars of a loop that is over, while the Recorder doesn't know yet that it began.
    ends: Option<usize>,
    /// The loop is complete, and the clock hasn't begun with its bar 1.
    done: Option<Vec<String>>,
}

/// What somebody played since the first chord.
#[derive(Clone, Debug)]
struct Played {
    /// The input with the first chord. The others don't keep the loop open.
    input: String,
    /// The beat of the clock with which bar 1 begins, as [`ClockHearing::place_at`] counts.
    begins: i64,
    taught: Taught,
    /// The bars with a strum, from 0.
    strums: BTreeMap<usize, Strums>,
    struck_at: Time,
    /// The chord finder says when somebody strikes the strings.
    has_strikes: bool,
}

/// The strums that count for one bar.
#[derive(Clone, Copy, Debug, Default)]
struct Strums {
    /// Without the early ones, because the last upstroke before a landing is one of them.
    count: usize,
    /// All of them came before the bar line.
    are_early: bool,
}

/// Where the music is in the loop that somebody plays.
#[derive(Clone, Copy)]
struct Place {
    tempo: Tempo,
    /// The beats since the first one of bar 1. They are negative for somebody who came early.
    beats: f64,
    now: Time,
}

impl Place {
    /// The bar, from 0.
    fn bar(self) -> usize {
        count(whole((self.beats / self.bar_length()).floor()))
    }

    fn bar_length(self) -> f64 {
        real(self.tempo.beats)
    }

    fn time_of(self, beats: f64) -> Time {
        self.now + self.span_of(beats - self.beats)
    }

    fn span_of(self, beats: f64) -> Span {
        Span::from_seconds(beats * 60.0 / self.tempo.beats_per_minute)
    }

    /// When a half begins.
    fn half(self, half: usize) -> Time {
        let second = if half % 2 == 1 {
            half_of(self.tempo)
        } else {
            0.0
        };
        self.time_of(real(bar_of(half / 2)) * self.bar_length() + second)
    }

    /// How many halves are over.
    fn halves(self) -> usize {
        let within = self.beats - real(bar_of(self.bar())) * self.bar_length();
        2 * self.bar() + usize::from(within >= half_of(self.tempo) && self.tempo.beats > 1)
    }

    /// The beats that the clock has to know of bar 1 before it: the last one, in which it says the
    /// chords, and the time of the write.
    fn lead(self) -> f64 {
        1.0 + WRITE_TIME.as_seconds() * self.tempo.beats_per_minute / 60.0
    }

    /// How many bars without a strum end the loop. In short bars, the clock has to know it so early
    /// that hardly two of them would be over.
    fn quiet_bars(self) -> usize {
        QUIET_BARS + usize::from(self.lead() > 0.7 * self.bar_length())
    }

    /// The time at which a loop with this many bars is over when nobody plays on, in beats.
    fn end_of(self, length: usize) -> f64 {
        let bars = (length + self.quiet_bars()).min(LONGEST_LOOP);
        let early = TIMERS_ARE_LATE.as_seconds() * self.tempo.beats_per_minute / 60.0;
        real(bar_of(bars)) * self.bar_length() - self.lead() - early
    }

    /// The first bar line that the clock can still begin with, as the bars since bar 1.
    fn next_line(self) -> usize {
        count(whole(
            ((self.beats + self.lead()) / self.bar_length()).ceil(),
        ))
    }
}

impl Played {
    /// Adds the halves that are over, up to the one with this number.
    fn hear(&mut self, f: &Facts, place: Place, until: usize) {
        let early = -early_of(place.tempo);
        for half in self.taught.halves.len()..until.min(2 * LONGEST_LOOP) {
            let (from, to) = (place.half(half) + early, place.half(half + 1) + early);
            let (chord, _) = f.heard_chords().within(from, to, f.now);
            self.taught.halves.push(Half { chord, from, to });
        }
        self.taught.hear_again(f);
        let heard = f.heard_chords().0.iter();
        for each in heard.filter(|heard| heard.input == self.input) {
            self.has_strikes |= !each.strikes.is_empty();
            if self.has_strikes && each.strikes.is_empty() {
                // The finder keeps only the strikes of the last seconds.
                continue;
            }
            for at in strums_of(each) {
                if at - self.struck_at < ONE_STRUM {
                    continue;
                }
                self.struck_at = at;
                let early =
                    early_of(place.tempo).as_seconds() * place.tempo.beats_per_minute / 60.0;
                let since = (at - place.now).as_seconds() * place.tempo.beats_per_minute / 60.0;
                let bar_at = |beats: f64| (beats / place.bar_length()).floor();
                let bar = bar_at(place.beats + since + early);
                let is_early = bar_at(place.beats + since + ON_TIME) < bar;
                let strums = self.strums.entry(count(whole(bar))).or_insert(Strums {
                    count: 0,
                    are_early: true,
                });
                strums.count += usize::from(!is_early);
                strums.are_early &= is_early;
            }
        }
    }

    /// The bars up to the last one with a strum. The last upstroke of a bar comes shortly before
    /// the next one, and is no strum of it unless it has another chord.
    fn length(&self) -> usize {
        let bars = self.taught.bars_of(LONGEST_LOOP);
        let last_chord = |bar: usize| bars.get(bar).and_then(|bar| bar.split_whitespace().last());
        let is_played = |bar: usize, strums: Strums| {
            !strums.are_early
                || bar == 0
                || last_chord(bar).is_some_and(|name| {
                    last_chord(bar - 1).is_none_or(|before| !is_same(before, name))
                })
        };
        let mut played = self.strums.iter().rev();
        let last = played.find(|(bar, strums)| is_played(**bar, **strums));
        last.map_or(1, |(last, _)| last + 1).min(LONGEST_LOOP)
    }

    /// The same without a landing: many people end with one strum of the first chord.
    fn length_without_landing(&self) -> usize {
        let length = self.length();
        let bars = self.taught.bars_of(length);
        let first = |bar: Option<&String>| {
            bar.and_then(|bar| bar.split_whitespace().next())
                .unwrap_or_default()
                .to_owned()
        };
        let lands = length > 1
            && USUAL_LENGTHS.contains(&(length - 1))
            && self
                .strums
                .get(&(length - 1))
                .is_some_and(|strums| strums.count <= 1)
            && is_same(&first(bars.first()), &first(bars.get(length - 1)));
        length - usize::from(lands)
    }
}

/// When somebody struck the strings or the keys of an input. Without either, each new chord is a
/// strike.
fn strums_of(heard: &SongChords) -> Vec<Time> {
    let mut strums = if let Some(keys) = &heard.keys {
        keys.iter().map(|key| key.start).collect()
    } else if heard.strikes.is_empty() {
        let past = heard.past.iter().map(|chord| chord.from);
        past.chain((!heard.now.is_empty()).then_some(heard.from))
            .collect()
    } else {
        heard.strikes.clone()
    };
    strums.sort();
    strums
}

/// The first chord since a time, as its input and the moment of its strum. A chord that rang
/// before counts when somebody strikes it again.
fn first_chord(f: &Facts, since: Time) -> Option<(String, Time)> {
    f.heard_chords().0.iter().find_map(|heard| {
        let strums = strums_of(heard);
        let begins = heard.played(f.now).into_iter().find_map(|chord| {
            if chord.name.is_empty() || chord.to <= since {
                return None;
            }
            let after = || strums.iter().copied().filter(|at| *at >= since);
            // A click that is in the sound of the guitar can have strikes of its own.
            let near = after()
                .map(|at| {
                    (
                        if at < chord.from {
                            chord.from - at
                        } else {
                            at - chord.from
                        },
                        at,
                    )
                })
                .filter(|(apart, _)| *apart < SAME_STRIKE)
                .min();
            if let Some((_, at)) = near {
                return Some(at);
            }
            if chord.from >= since {
                return Some(chord.from);
            }
            after().find(|at| *at < chord.to)
        });
        begins.map(|at| (heard.input.clone(), at))
    })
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

/// Whether the Recorder knows that somebody teaches this loop.
fn knows(chords: &Loop, learn: &Learn) -> bool {
    let learns = chords.learn.as_ref();
    learns.is_some_and(|learns| begin_of(learns) == begin_of(learn))
}

impl Listening {
    /// The meter of the loop. In a count-in without an end, the clock plays beats and no bars.
    fn tempo(&self, f: &Facts, heard: &ClockHearing) -> Tempo {
        let wanted = f.clock.tempo();
        if self.waits {
            Tempo {
                beats_per_minute: heard.tempo.beats_per_minute,
                ..wanted
            }
        } else {
            heard.tempo
        }
    }

    /// Where the music is, and nothing before the first chord and while nobody knows the beat.
    fn place(&self, f: &Facts) -> Option<Place> {
        let heard = f.clock.heard();
        let played = self.played.as_ref()?;
        if heard.run != self.run || self.waits && heard.listening == 0 {
            return None;
        }
        Some(Place {
            tempo: self.tempo(f, &heard),
            beats: heard.place_at(f.now)? - real(played.begins),
            now: f.now,
        })
    }

    /// Takes the first chord, and returns whether there was one.
    fn begin(&mut self, f: &Facts) -> bool {
        let heard = f.clock.heard();
        if heard.run != self.run || self.waits && heard.listening == 0 {
            return false;
        }
        let Some((input, at)) = first_chord(f, self.since) else {
            return false;
        };
        let Some(place) = heard.place_at(at) else {
            return false;
        };
        let begins = if self.waits {
            place.round()
        } else {
            let beats = real(heard.tempo.beats);
            (place / beats).round() * beats
        };
        self.played = Some(Played {
            input,
            begins: whole(begins.max(0.0)),
            taught: Taught::default(),
            strums: BTreeMap::new(),
            struck_at: at - ONE_STRUM,
            has_strikes: false,
        });
        true
    }

    /// What `learn` says while the band plays and somebody teaches.
    fn learn(&self, f: &Facts) -> Option<Learn> {
        let played = self.played.as_ref().filter(|_| !self.waits)?;
        let beats = f.clock.heard().tempo.beats.max(1);
        Some(Learn {
            start_at: self.run.clone(),
            bar: played.begins / beats + 1,
            length: bar_of(LONGEST_LOOP),
            ..Learn::default()
        })
    }
}

impl Pages {
    /// Whether somebody teaches a loop that isn't complete.
    pub(crate) fn is_teaching(&self) -> bool {
        self.listening
            .as_ref()
            .is_some_and(|listening| listening.done.is_none())
    }

    /// Whether the first chord of a new loop is there.
    pub(crate) fn has_first_chord(&self) -> bool {
        self.listening
            .as_ref()
            .is_some_and(|listening| listening.played.is_some())
    }

    /// Listens for a new loop. When the clock stands, it starts with a count-in that has no end.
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
        let heard = f.clock.heard();
        if heard.state == Going::Unknown
            && !f.clock.wanted_start().is_empty()
            && !f.clock.is_unseen()
        {
            self.complain(
                f,
                "The screen doesn't know yet whether the clock runs. Try again in a moment",
            );
            return;
        }
        let waits = !self.clock_goes(f);
        let run = if waits {
            if f.clock.is_unseen() {
                self.complain(f, "The screen can't see the bars, so nobody can teach a loop. The condition ClockReady says why");
                return;
            }
            let Some(run) = self.start_clock(f) else {
                return;
            };
            let listen = Listen {
                start_at: run.clone(),
                ..Listen::default()
            };
            self.write_loop(Loop {
                listen: Some(listen),
                ..self.loop_now(f)
            });
            run
        } else if heard.goes() {
            heard.run
        } else {
            // It starts now.
            f.clock.wanted_start().to_owned()
        };
        self.listening = Some(Listening {
            run,
            waits,
            since: f.now,
            played: None,
            ends: None,
            done: None,
        });
        (self.late, self.deaf_since) = (None, Time::NEVER);
        self.teaches_at = f.now + TWICE_PRESSED;
    }

    /// Ends the loop with the bar that plays. In the first half beat of a bar it ends with the
    /// one before, because people press on the beat. Before the first chord, it takes the L back.
    pub(super) fn end_teaching(&mut self, f: &Facts, k: &KeyPress) {
        if f.now < self.teaches_at {
            return;
        }
        self.teaches_at = f.now + TWICE_PRESSED;
        let Some(mut listening) = self.listening.take() else {
            return;
        };
        if listening.played.is_some() && listening.place(f).is_none() {
            self.listening = Some(listening);
            self.complain(
                f,
                "The screen doesn't know the beat now. Try again in a moment",
            );
            return;
        }
        let Some(place) = listening.place(f) else {
            self.drop_teaching(f, &listening);
            return;
        };
        let pressed = place.beats
            - (f.now - k.when(f.now)).as_seconds() * place.tempo.beats_per_minute / 60.0;
        let bar = count(whole((pressed / place.bar_length()).floor()));
        let on_the_beat = bar > 0 && pressed - real(bar_of(bar)) * place.bar_length() < HALF_A_BEAT;
        let length = if on_the_beat { bar } else { bar + 1 };
        if let Some(played) = &mut listening.played {
            played.hear(f, place, 2 * length);
        }
        self.complete(f, listening, place, length.min(LONGEST_LOOP));
    }

    /// Leaves the loop as it was before L.
    pub(super) fn give_up(&mut self, f: &Facts) {
        if let Some(listening) = self.listening.take() {
            self.drop_teaching(f, &listening);
        }
        self.teaches_at = f.now + TWICE_PRESSED;
    }

    /// Is for J, which stops the clock.
    pub(crate) fn leave_teaching(&mut self, f: &Facts) {
        if let Some(listening) = self.listening.take() {
            self.forget_teaching(f, &listening);
        }
    }

    /// Ends the teaching, and also a clock that runs only for it.
    fn drop_teaching(&mut self, f: &Facts, listening: &Listening) {
        self.forget_teaching(f, listening);
        if listening.waits {
            self.stop_clock_now();
        }
    }

    /// Takes away what the Recorder says about the teaching.
    fn forget_teaching(&mut self, f: &Facts, listening: &Listening) {
        let mut chords = self.loop_now(f);
        let is_ours = |start_at: &String| *start_at == listening.run;
        if chords
            .listen
            .take_if(|listen| is_ours(&listen.start_at))
            .is_some()
        {
            self.write_loop(chords);
        } else if let Some(learn) = chords.learn.take_if(|learn| is_ours(&learn.start_at)) {
            self.end_teaching_with(f, begin_of(&learn), chords);
        }
    }

    /// Hears the chords, and writes the loop when nobody played for two bars.
    pub(crate) fn follow_teaching(&mut self, f: &Facts) {
        if let Some(listening) = self.listening.take() {
            self.listening = self.hear_loop(f, listening);
            return;
        }
        let mut chords = self.loop_now(f);
        if f.clock.unwritten || self.saving.waits(f.now) {
            return;
        }
        if let Some(learn) = chords.learn.take() {
            // The program that listened is gone.
            let why = format!(
                "The screen started again, so the new loop got lost. {}",
                what_stays(&chords, TRY_AGAIN)
            );
            self.end_teaching_with(f, begin_of(&learn), chords);
            self.complain(f, why);
            return;
        }
        if let Some(listen) = chords.listen.take() {
            self.follow_listen(f, &listen, chords);
            return;
        }
        self.correct_taught(f, chords);
    }

    /// Goes on listening for a start that an earlier program or a person made, and takes the field
    /// away when it says nothing any more.
    fn follow_listen(&mut self, f: &Facts, listen: &Listen, without: Loop) {
        let heard = f.clock.heard();
        let ours = heard.run == listen.start_at;
        if ours && heard.listening > 0 && listen.enter_at.is_none() {
            self.listening = Some(Listening {
                run: listen.start_at.clone(),
                waits: true,
                since: f.now,
                played: None,
                ends: None,
                done: None,
            });
            self.complain(
                f,
                "The screen listens from now on. Play the loop from its first chord",
            );
        } else if f.clock.wanted_start() != listen.start_at
            || ours && (heard.bar > 0 || !heard.goes())
        {
            self.write_loop(without);
        }
    }

    /// Returns what is still to be heard.
    fn hear_loop(&mut self, f: &Facts, mut listening: Listening) -> Option<Listening> {
        let heard = f.clock.heard();
        let ours = heard.run == listening.run;
        let stood = heard.state == Going::Stopped
            && (ours || self.clock.run == listening.run && !self.clock.waits());
        if stood || f.clock.wanted_start() != listening.run && !(heard.goes() && ours) {
            self.clock_left(f, &listening);
            return None;
        }
        if listening.done.is_some() {
            return self.begin_loop(f, listening);
        }
        if listening.waits && heard.listening == 0 && heard.bar > 0 {
            // Somebody else ended the count-in.
            self.forget_teaching(f, &listening);
            return None;
        }
        if self.inputs_gone(f) {
            self.drop_without_inputs(f, &listening);
            return None;
        }
        if listening.played.is_none() && !listening.begin(f) {
            return Some(listening);
        }
        self.write_learn(f, &listening);
        let (Some(place), Some(played)) = (listening.place(f), &mut listening.played) else {
            return Some(listening);
        };
        if f.heard_chords().are_there(f.now) {
            played.hear(f, place, place.halves());
        }
        if let Some(length) = listening.ends {
            self.complete(f, listening, place, length);
            return self.listening.take();
        }
        if place.beats < place.end_of(played.length()) {
            return Some(listening);
        }
        let length = played.length_without_landing();
        played.hear(f, place, 2 * length);
        // Somebody who wanted to end it here presses a little late, and would begin another one.
        self.teaches_at = f.now + ENDED_ALONE;
        self.complete(f, listening, place, length);
        self.listening.take()
    }

    /// Says that somebody teaches, while the band plays. The bass rests then.
    fn write_learn(&mut self, f: &Facts, listening: &Listening) {
        let Some(learn) = listening.learn(f) else {
            return;
        };
        let mut chords = f.clock.loop_now();
        if knows(&chords, &learn) || f.clock.unwritten || self.saving.waits(f.now) {
            return;
        }
        self.saving.begin(&begin_of(&learn));
        chords.learn = Some(learn);
        self.write_loop(chords);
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

    fn drop_without_inputs(&mut self, f: &Facts, listening: &Listening) {
        let chords = self.loop_now(f);
        self.drop_teaching(f, listening);
        let why = if f.heard_chords().is_empty() {
            format!(
                "The Recorder has no inputs for chords any more. {}",
                what_stays(&chords, "Press → to type them")
            )
        } else {
            format!(
                "Nobody hears {} any more. {}",
                f.heard_chords().names(),
                what_stays(&chords, TRY_AGAIN)
            )
        };
        self.complain(f, why);
    }

    /// Is for a clock that stopped, or that somebody started again.
    fn clock_left(&mut self, f: &Facts, listening: &Listening) {
        let chords = self.loop_now(f);
        self.forget_teaching(f, listening);
        if self.complaint.is_empty() && listening.played.is_some() && listening.done.is_none() {
            self.complain(
                f,
                format!(
                    "The clock stopped before the loop was complete. {}",
                    what_stays(&chords, TRY_AGAIN)
                ),
            );
        }
    }

    /// Writes the loop that somebody taught. It begins with the next bar line that the clock can
    /// still reach.
    fn complete(&mut self, f: &Facts, mut listening: Listening, place: Place, length: usize) {
        let learn = listening.learn(f);
        let Some(played) = &listening.played else {
            return;
        };
        let bars = played.taught.bars_of(length);
        if !has_chord(&bars) {
            let chords = self.loop_now(f);
            self.drop_teaching(f, &listening);
            self.complain(
                f,
                format!("No chord was heard. {}", what_stays(&chords, TRY_AGAIN)),
            );
            return;
        }
        let Some(learn) = learn else {
            listening.done = Some(bars.clone());
            self.write_entry(&listening, place, bars);
            self.listening = Some(listening);
            return;
        };
        if !knows(&f.clock.loop_now(), &learn) {
            listening.ends = Some(length);
            self.listening = Some(listening);
            return;
        }
        let begins = LoopBegin {
            bar: learn.bar + bar_of(place.next_line()),
            ..begin_of(&learn)
        };
        let taught = played.taught.clone();
        self.end_teaching_with(
            f,
            begin_of(&learn),
            Loop {
                bars: bars.clone(),
                begins: Some(begins),
                ..Loop::default()
            },
        );
        self.late = Some(LateChords { taught, bars });
    }

    /// Writes the loop with the beat at which the count-in ends.
    fn write_entry(&mut self, listening: &Listening, place: Place, bars: Vec<String>) {
        let begins = listening.played.as_ref().map_or(0, |played| played.begins);
        let line = begins + bar_of(place.next_line()) * place.tempo.beats;
        self.write_loop(Loop {
            bars,
            listen: Some(Listen {
                start_at: listening.run.clone(),
                enter_at: Some(line + 1),
                ..Listen::default()
            }),
            ..Loop::default()
        });
    }

    /// Waits for bar 1 of a loop that is complete, and writes the loop again when the Recorder
    /// doesn't have it or a chord got its name.
    fn begin_loop(&mut self, f: &Facts, mut listening: Listening) -> Option<Listening> {
        let heard = f.clock.heard();
        let (Some(played), Some(bars)) = (&mut listening.played, &mut listening.done) else {
            return None;
        };
        played.taught.hear_again(f);
        let mut chords = f.clock.loop_now();
        let is_there = chords
            .listen
            .as_ref()
            .is_some_and(|listen| listen.start_at == listening.run && listen.enter_at.is_some());
        // Somebody can change the loop until it begins.
        let is_ours = !is_there || chords.bars == *bars;
        if heard.listening == 0 && heard.bar > 0 {
            if f.clock.unwritten || self.saving.waits(f.now) {
                return Some(listening);
            }
            if is_ours {
                self.late = Some(LateChords {
                    taught: played.taught.clone(),
                    bars: bars.clone(),
                });
                chords.bars.clone_from(bars);
            }
            chords.listen = None;
            self.write_loop(chords);
            return None;
        }
        let named = played.taught.bars_of(bars.len());
        if f.clock.unwritten || self.saving.waits(f.now) || is_there && (!is_ours || named == *bars)
        {
            return Some(listening);
        }
        bars.clone_from(&named);
        if is_there {
            chords.bars = named;
            self.write_loop(chords);
        } else if let Some(place) = listening.place(f) {
            self.write_entry(&listening, place, named);
        }
        Some(listening)
    }

    /// Puts the chords into the loop whose names came after its last bar. The Sequencers don't
    /// wait for them. When somebody else changed the loop meanwhile, theirs stays.
    fn correct_taught(&mut self, f: &Facts, mut chords: Loop) {
        self.late
            .take_if(|late| late.taught.knows(f) || chords.bars != late.bars);
        if let Some(late) = self.late.as_mut() {
            late.taught.hear_again(f);
            let bars = late.taught.bars_of(late.bars.len());
            if bars != late.bars {
                late.bars.clone_from(&bars);
                chords.bars = bars;
                self.write_loop(chords);
            }
        }
    }

    /// The time until nobody played for long enough to end the loop, or until the next half is
    /// over.
    pub(crate) fn end_due(&self, f: &Facts) -> Option<Span> {
        let is_open = |each: &&Listening| each.done.is_none() && each.ends.is_none();
        let listening = self.listening.as_ref().filter(is_open)?;
        let (place, played) = (listening.place(f)?, listening.played.as_ref()?);
        let end = place.time_of(place.end_of(played.length()));
        let next = end.min(place.half(place.halves() + 1));
        Some((next - f.now).max(Span::millis(1)))
    }

    /// The words for the place beside the clock, and the beat. They are missing when nobody
    /// teaches.
    pub(crate) fn place_of_teaching(&self, f: &Facts) -> Option<(String, bool, i64)> {
        let listening = self.listening.as_ref()?;
        let heard = f.clock.heard();
        if heard.run != listening.run || !heard.goes() {
            return None;
        }
        let Some(place) = listening.place(f) else {
            let beats = f.clock.tempo().beats.max(1);
            let beat = if heard.listening > 0 {
                (heard.listening - 1) % beats + 1
            } else {
                heard.beat(f.now)
            };
            return Some(("listening".into(), true, beat));
        };
        let length = listening.played.as_ref().map_or(0, Played::length);
        let beat = whole(place.beats.rem_euclid(place.bar_length()).floor()) + 1;
        if listening.done.is_some() || place.bar() > length {
            return Some(("count-in".into(), true, beat));
        }
        // Nobody else gives the beat, and the click can be muted.
        Some((format!("bar {}", place.bar() + 1), listening.waits, beat))
    }

    /// Shows what was heard so far, and what somebody plays now.
    pub(super) fn draw_teaching(&self, f: &Facts) -> DrawnLoop {
        let mut drawn = DrawnLoop {
            bars: vec![Vec::new(); SHOWN_BARS],
            taught: true,
            next: Some(ChordPlace { bar: 1, chord: 1 }),
            ..DrawnLoop::default()
        };
        let listening = self.listening.as_ref();
        let Some((place, played)) =
            listening.and_then(|each| Some((each.place(f)?, each.played.as_ref()?)))
        else {
            return drawn;
        };
        let at = place.bar().min(LONGEST_LOOP - 1);
        drawn.bars = vec![Vec::new(); (at / SHOWN_BARS + 1) * SHOWN_BARS];
        if place.beats < 0.0 {
            return drawn;
        }
        let mut halves = played.taught.halves.clone();
        if halves.len() == place.halves() {
            let from = place.half(place.halves()) + -early_of(place.tempo);
            let (chord, lasted) = f.heard_chords().within(from, f.now, f.now);
            if lasted >= SURELY_HELD {
                halves.push(Half {
                    chord,
                    from,
                    to: f.now,
                });
            }
        }
        // The bars after the last strum have no chord, also while it rings on.
        let length = played.length();
        for (shown, bar) in drawn
            .bars
            .iter_mut()
            .zip(bars_of_halves(&halves))
            .take(length)
        {
            *shown = bar.split_whitespace().map(str::to_owned).collect();
        }
        if place.bar() > length {
            // The next bar can only be the first one.
            drawn.bars.truncate(length);
            return drawn;
        }
        drawn.next = None;
        drawn.now = Some(ChordPlace {
            bar: at + 1,
            chord: drawn.bars[at].len().max(1),
        });
        lasts(&mut drawn, f, place.half(2 * at), place.half(2 * at + 2));
        drawn
    }
}

/// Adds the keys of the loop. The others still work, and are in the list of all keys.
pub(crate) fn teaching_foot(page: &mut Page, plays: bool, actions: &Actions) {
    hint(page, plays && actions.contains_key("l"), "l", "end here");
    hint(page, actions.contains_key("esc"), "esc", "give up");
}
