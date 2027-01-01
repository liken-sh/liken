//! The chord loop of the clock on the live view. People type it ([`super::field`]) or teach it
//! ([`super::teaching`]), and both write `spec.clock.loop` and nothing else.

use recording::{Loop, LoopBegin, Tempo};
use screen_contract::{ChordPlace, Loop as DrawnLoop, Page, TypedBar};
use serde_json::{Value, json};

use super::LONGEST_LOOP;
use crate::clock::{ClockHearing, Going, fields};
use crate::effects::Effect;
use crate::facts::Facts;
use crate::numbers::real;
use crate::pages::{Actions, KeyWords, Pages, Word, action, hint, words};
use crate::time::{Span, Time};

/// How exact the times of the lit bar are. The clock of another program is never known to the
/// millisecond, and nobody sees less than this.
pub(super) const LINE_STEP: Span = Span::millis(10);

/// The beats before the second chord of a bar, as the conductor counts them
/// (`recorder/src/conductor/chords.rs`).
pub(super) fn half_of(tempo: Tempo) -> f64 {
    real((tempo.beats + 1) / 2)
}

/// A number of bars, for a list of them.
pub(super) fn count(bars: i64) -> usize {
    usize::try_from(bars).unwrap_or_default()
}

/// The other way around. No list here is longer than [`LONGEST_LOOP`].
pub(super) fn bar_of(at: usize) -> i64 {
    i64::try_from(at).unwrap_or(i64::MAX)
}

impl ClockHearing {
    /// Whether the bar is in its second half, as far as anybody knows.
    fn is_in_second_half(&self, now: Time) -> bool {
        !self.beats_at.is_never() && self.over(now) >= half_of(self.tempo)
    }
}

/// Which bar of the loop plays, from 0. A bar before the first one of the loop is in no loop.
pub(super) fn place_in_loop(chords: &Loop, heard: &ClockHearing) -> Option<usize> {
    let begins = chords
        .begins
        .as_ref()
        .filter(|begins| begins.start_at == heard.run);
    let first = begins.map_or(1, |begins| begins.bar);
    if chords.bars.is_empty() || !heard.goes() || heard.bar < first {
        return None;
    }
    Some(count(heard.bar - first) % chords.bars.len())
}

/// Says how long the lit bar has been there, and until when.
pub(super) fn lasts(drawn: &mut DrawnLoop, f: &Facts, from: Time, until: Time) {
    let of = |at: Time| Some((at - f.began).round(LINE_STEP).as_milliseconds());
    (drawn.from, drawn.until) = (of(from), of(until));
}

/// The same for a lit bar of the clock.
pub(super) fn lasts_a_bar(drawn: &mut DrawnLoop, f: &Facts) {
    if let Some((from, until)) = f.clock.heard().bar_times() {
        lasts(drawn, f, from, until);
    }
}

fn names_of(bar: &str) -> Vec<String> {
    bar.split_whitespace().map(str::to_owned).collect()
}

/// Splits the bars of a loop. In an empty one, the chord before goes on, also from the end of
/// the loop into its beginning.
pub(super) fn bars_of_loop(bars: &[String]) -> Vec<Vec<String>> {
    let mut last = bars
        .iter()
        .filter_map(|bar| bar.split_whitespace().last())
        .next_back()
        .map(str::to_owned);
    let mut out = Vec::with_capacity(bars.len());
    for bar in bars {
        let mut names = names_of(bar);
        match names.last() {
            Some(name) => last = Some(name.clone()),
            None => names.extend(last.clone()),
        }
        out.push(names);
    }
    out
}

/// The first chord after one that has another name, and nothing when the whole loop is one
/// chord.
pub(super) fn next_chord(bars: &[Vec<String>], now: ChordPlace) -> Option<ChordPlace> {
    let name = bars[now.bar - 1].get(now.chord - 1)?;
    let mut at = now;
    for _ in 0..2 * bars.len() {
        at.chord += 1;
        if at.chord > bars[at.bar - 1].len() {
            at = ChordPlace {
                bar: at.bar % bars.len() + 1,
                chord: 1,
            };
        }
        if bars[at.bar - 1]
            .get(at.chord - 1)
            .is_some_and(|other| other != name)
        {
            return Some(at);
        }
    }
    None
}

impl Pages {
    /// Writes the whole loop. The API server merges a patch into what is there, so every field
    /// that the loop doesn't have is null.
    pub(super) fn write_loop(&mut self, chords: Loop) {
        let mut written = fields([
            ("bars", Value::Null),
            ("begins", Value::Null),
            ("learn", Value::Null),
            ("listen", Value::Null),
            ("off", Value::Null),
        ]);
        if !chords.bars.is_empty() {
            written.insert("bars".into(), json!(chords.bars));
        }
        if let Some(LoopBegin { start_at, bar, .. }) = &chords.begins {
            written.insert("begins".into(), json!({ "startAt": start_at, "bar": bar }));
        }
        if let Some(learn) = &chords.learn {
            let heard = if learn.heard.is_empty() {
                Value::Null
            } else {
                json!(learn.heard)
            };
            let learn = json!({ "startAt": learn.start_at, "bar": learn.bar, "length": learn.length, "heard": heard });
            written.insert("learn".into(), learn);
        }
        if let Some(listen) = &chords.listen {
            let listen = json!({ "startAt": listen.start_at, "enterAt": listen.enter_at });
            written.insert("listen".into(), listen);
        }
        if chords.off {
            written.insert("off".into(), json!(true));
        }
        let is_empty = chords.bars.is_empty() && chords.learn.is_none() && chords.listen.is_none();
        let value = if is_empty {
            Value::Null
        } else {
            Value::Object(written)
        };
        if chords.learn.is_none()
            && let Some(ended) = &mut self.saving.ended
        {
            // Somebody can change a loop that isn't saved yet.
            ended.chords = chords;
        }
        self.request(Effect::WriteClock {
            fields: fields([("loop", value)]),
            quiet: Span::ZERO,
        });
    }

    /// There is none without chords that somebody can see. While the clock stands, a song that
    /// sounds is what people play along to, and not the loop of before.
    pub(crate) fn draw_loop(&self, f: &Facts) -> Option<DrawnLoop> {
        let chords = self.loop_now(f);
        if self.is_teaching() {
            return Some(self.draw_teaching(f));
        }
        if self.chords.is_none()
            && (chords.bars.is_empty() || !self.clock_goes(f))
            && let Some(song) = self.draw_played_song(f)
        {
            return Some(song);
        }
        if chords.bars.is_empty() && self.chords.is_none() {
            return None;
        }
        let mut drawn = DrawnLoop {
            bars: bars_of_loop(&chords.bars),
            off: chords.off,
            ..DrawnLoop::default()
        };
        drawn.typing = self.chords.as_ref().map(|field| TypedBar {
            bar: field.bar + 1,
            text: field.shown().to_owned(),
        });
        let heard = f.clock.heard();
        if chords.off || chords.bars.is_empty() {
            return Some(drawn);
        }
        if let Some(at) = place_in_loop(&chords, &heard) {
            let second = drawn.bars[at].len() == 2 && heard.is_in_second_half(f.now);
            let now = ChordPlace {
                bar: at + 1,
                chord: if second { 2 } else { 1 },
            };
            drawn.now = Some(now);
            lasts_a_bar(&mut drawn, f);
            if heard.state == Going::Running {
                drawn.next = next_chord(&drawn.bars, now);
            }
        } else if heard.goes() && heard.bar == 0 {
            drawn.next = Some(ChordPlace { bar: 1, chord: 1 });
        }
        Some(drawn)
    }

    /// Adds the keys of the loop.
    pub(crate) fn loop_actions(&self, f: &Facts, actions: &mut Actions) {
        let chords = self.loop_now(f);
        if self.is_teaching() {
            actions.insert("l", action(Self::end_teaching));
            actions.insert("backspace", action(Self::end_teaching));
            if !self.help {
                actions.insert("esc", action(|p, f, _| p.give_up(f)));
            }
            return;
        }
        let teaches = self.can_teach(f);
        if teaches {
            actions.insert("backspace", action(|p, f, _| p.teach(f)));
            actions.insert("l", action(|p, f, _| p.teach(f)));
        }
        if !chords.bars.is_empty() {
            let does = action(move |p: &mut Self, f: &Facts, k| {
                if k.shift {
                    p.switch_loop(f);
                } else if teaches {
                    p.teach(f);
                }
            });
            actions.insert("l", does);
        }
        actions.insert("left", action(|p, f, _| p.choose_bar(f, false)));
        actions.insert("right", action(|p, f, _| p.choose_bar(f, true)));
    }

    /// The foot while somebody teaches the loop. The other keys still work, and are in the list
    /// of all keys.
    pub(crate) fn teaching_foot(&self, f: &Facts, page: &mut Page, actions: &Actions) {
        let word = |key: &str| self.loop_word(f, key).foot;
        let plays = self.has_first_chord();
        hint(page, plays && actions.contains_key("l"), "l", &word("l"));
        hint(page, actions.contains_key("esc"), "esc", &word("esc"));
    }

    /// What the keys of the loop do now. Backspace does the same as L.
    pub(crate) fn loop_word(&self, f: &Facts, key: &str) -> Word {
        match key {
            "l" | "backspace" if self.is_teaching() => {
                if self.has_first_chord() {
                    "end here".into()
                } else {
                    "stop listening".into()
                }
            }
            "l" | "backspace" if self.can_teach(f) => Word::two("loop", "teach loop"),
            "esc" if self.is_teaching() => Word::two("give up", "cancel"),
            _ => Word::default(),
        }
    }

    /// Whether L begins a loop. While the clock stops, only shift L does something.
    pub(crate) fn can_teach(&self, f: &Facts) -> bool {
        let stops = self.clock.waits() && self.clock.stops;
        f.clock.heard().state != Going::Stopping && !stops && self.listening.is_none()
    }

    /// Turns the loop off, or on again.
    fn switch_loop(&mut self, f: &Facts) {
        let mut chords = self.loop_now(f);
        chords.off = !chords.off;
        self.write_loop(chords);
    }

    /// Backspace does the same as L, for the usual pads. Its pad is beside the L.
    pub(crate) fn loop_help(&self, f: &Facts) -> Vec<KeyWords> {
        let chords = self.loop_now(f);
        if self.is_teaching() {
            let does = if self.has_first_chord() {
                "end the loop with this bar"
            } else {
                "stop listening"
            };
            return vec![words("l", "l", does)];
        }
        let mut list = Vec::new();
        if self.can_teach(f) {
            list.push(words("l", "l", "teach a loop of chords"));
        }
        if !chords.bars.is_empty() {
            list.push(words(
                "l",
                "shift l",
                if chords.off {
                    "play with the loop again"
                } else {
                    "play without the loop"
                },
            ));
        }
        list.push(words("left", "← →", "choose a bar, and type its chord"));
        list
    }
}

/// Says that a loop is as long as it can be.
pub(super) fn no_room() -> String {
    format!("A loop has room for {LONGEST_LOOP} bars")
}
