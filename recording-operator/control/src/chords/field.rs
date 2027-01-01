//! The bar of the chord loop that somebody chose, with ← or →. They type its chord or play it
//! on the keyboard. It's a page of its own, as the field of a name is, so a letter of a chord
//! never mutes a part. But the space bar still records, because no chord needs it, and a pad
//! does what it always does.

use chord::Chord;
use recording::{Loop, LoopBegin};
use screen_contract::Page;

use super::keyboard::chord_in;
use super::looped::{bar_of, no_room, place_in_loop};
use super::{LONGEST_LOOP, PlayedKey, SURELY_HELD};
use crate::facts::Facts;
use crate::keys::{
    BACKSPACE, COMMA, ENTER, ESC, J, KeyPress, LEFT, NextField, RIGHT, SPACE_BAR, that_type,
};
use crate::pages::{PAGE_CHORDS, Pages, STILL_TYPING, hint};
use crate::time::{Span, Time};

/// How long a bar stays chosen when nobody types or plays.
const NOBODY_CHOOSES: Span = Span::seconds(10);

/// How many notes that are over count for an open bar. Two chords have fewer, and with all of
/// them the page would need too long to find the chords.
const CHOSEN_NOTES: usize = 32;

/// The chosen bar. Everything that is saved is in the Recorder, so the field has only what
/// isn't saved yet.
#[derive(Clone, Debug, Default)]
pub struct ChordField {
    /// It counts from 0. It's one after the last bar while somebody adds one.
    pub(super) bar: usize,
    /// The bar as the Recorder has it, or as somebody typed it so far. `typed` says which one
    /// it is.
    text: String,
    typed: bool,
    /// When somebody chose the bar. Only what they play after that is for it, and `heard` is
    /// the name of that.
    since: Time,
    heard: String,
    /// When somebody last typed, and which keyboard it was.
    used: Time,
    keyboard: i64,
}

impl ChordField {
    pub(super) fn shown(&self) -> &str {
        if self.heard.is_empty() {
            &self.text
        } else {
            &self.heard
        }
    }

    /// The time until the field closes by itself.
    pub(crate) fn due(&self, now: Time) -> Span {
        self.used + NOBODY_CHOOSES - now
    }

    /// Whether a held backspace has letters to erase.
    pub(crate) fn has_typed_letters(&self) -> bool {
        self.typed && !self.text.is_empty()
    }

    /// Makes the chord whose keys are still down the text of the bar.
    fn take_heard(&mut self) {
        if !self.heard.is_empty() {
            self.text = std::mem::take(&mut self.heard);
            self.typed = true;
        }
    }

    /// Whether a letter can be the next one of the chord.
    fn goes_on_with(&self, letter: char) -> bool {
        let name = self.text.rsplit(' ').next().unwrap_or_default();
        self.typed && !name.is_empty() && chord::begins(&format!("{name}{letter}"))
    }

    /// The part of the text that isn't a chord, and nothing when all of it is.
    fn unread(&self) -> Option<String> {
        self.text
            .split_whitespace()
            .find(|name| name.parse::<Chord>().is_err())
            .map(str::to_owned)
    }

    /// The notes for the bar in their order: all that sound, and the last ones that are over.
    fn newest(&self, notes: &[PlayedKey]) -> Vec<PlayedKey> {
        let mut notes: Vec<_> = notes
            .iter()
            .filter(|each| each.start >= self.since)
            .cloned()
            .collect();
        notes.sort_by_key(|each| each.start);
        let mut over = notes.iter().filter(|each| !each.down).count();
        notes.retain(|each| {
            if each.down {
                return true;
            }
            over -= 1;
            over < CHOSEN_NOTES
        });
        notes
    }
}

/// Names some notes, and nothing when they are no chord. `until` is when the next chord began.
fn name_together(notes: &[PlayedKey], until: Time) -> Option<String> {
    let (name, lasted) = chord_in(notes, notes[0].start, until);
    let several = notes.iter().any(|each| each.key % 12 != notes[0].key % 12);
    (lasted >= SURELY_HELD && several).then_some(name)
}

/// The first note of the chord after the first one: most keys of the first one are up, and new
/// ones are down. The keys of one chord come close together, so it begins after the longest
/// pause.
fn next_chord_at(notes: &[PlayedKey]) -> Option<usize> {
    let mut best = None;
    let mut longest = Span::ZERO;
    for index in 1..notes.len() {
        // Notes that were over before are a melody above the chord.
        let begins = notes[index].start;
        let sounded: Vec<_> = notes[..index]
            .iter()
            .filter(|each| each.end >= begins)
            .collect();
        let up = sounded.iter().filter(|each| !each.down).count();
        let pause = begins - notes[index - 1].start;
        if !sounded.is_empty() && 2 * up <= sounded.len() || pause <= longest {
            continue;
        }
        if name_together(&notes[..index], begins).is_some() {
            (best, longest) = (Some(index), pause);
        }
    }
    best
}

fn isnt_a_chord(name: &str, then: &str) -> String {
    format!("{name:?} isn't a chord yet. {then}")
}

impl Pages {
    fn open_bar(&self) -> &ChordField {
        self.chords.as_ref().expect("the bar is open")
    }

    fn open_bar_mut(&mut self) -> &mut ChordField {
        self.chords.as_mut().expect("the bar is open")
    }

    /// Opens the field. → takes the bar that plays, or the first one, and ← the last one.
    pub(super) fn choose_bar(&mut self, f: &Facts, k: &KeyPress, right: bool) {
        if k.pad && self.pad_opens_no_bar(f) {
            self.complain(f, "Stop the clock to choose a bar with a pad, or press ← or → on the computer keyboard");
            return;
        }
        let chords = self.loop_now(f);
        let bar = if right {
            place_in_loop(&chords, &f.clock.heard()).unwrap_or(0)
        } else {
            chords.bars.len().saturating_sub(1)
        };
        self.choose_at(f, bar);
    }

    /// Returns the bar that ← and → open now on the computer keyboard. While somebody teaches the
    /// loop, they change its length.
    pub(crate) fn next_bar(&self, f: &Facts) -> Option<NextField> {
        let opens = self.is_live_view()
            && f.clock.wanted.is_some()
            && !f.keyboard_lost
            && self.loop_now(f).learn.is_none();
        opens.then(|| NextField {
            by: &[LEFT, RIGHT],
            page: PAGE_CHORDS.into(),
            keys: [self.keys(f), that_type()].concat(),
        })
    }

    /// Whether ← and → open a bar only on the computer keyboard. While the clock runs, somebody
    /// who hits a pad by mistake would have their next chord in the loop.
    pub(crate) fn pad_opens_no_bar(&self, f: &Facts) -> bool {
        self.is_live_view() && self.clock_goes(f) && self.loop_now(f).learn.is_none()
    }

    fn choose_at(&mut self, f: &Facts, bar: usize) {
        let text = self.loop_now(f).bars.get(bar).cloned().unwrap_or_default();
        self.chords = Some(ChordField {
            bar,
            text,
            since: f.now,
            used: f.now,
            keyboard: f.keyboard,
            ..ChordField::default()
        });
    }

    /// Does what a key does while a bar is chosen, and returns false for one that acts on the
    /// page. The field is closed then.
    pub(crate) fn type_chord(&mut self, f: &Facts, k: &KeyPress) -> bool {
        self.complaint.clear();
        let field = self.open_bar_mut();
        field.used = f.now;
        if [LEFT, RIGHT, ENTER, COMMA].contains(&k.code) {
            field.take_heard();
        }
        match k.code {
            LEFT | RIGHT => self.move_bar(f, k.code == RIGHT),
            BACKSPACE => self.erase_chord(f, k),
            ESC => self.chords = None,
            _ if k.pad || k.code == SPACE_BAR => {
                self.close_chords(f);
                return false;
            }
            ENTER => {
                if self.save_bar(f) {
                    self.chords = None;
                }
            }
            J if !field.goes_on_with('j') => {
                let typed = field.typed;
                self.close_chords(f);
                if typed {
                    // It can be a mistake, and the next letters would do something else.
                    self.numb_until = f.now + STILL_TYPING;
                    self.pad_closed = true;
                }
                return false;
            }
            _ => {
                if let Some(letter) = k.letter() {
                    self.type_letter(f, letter);
                }
            }
        }
        true
    }

    /// Adds a letter, if a chord can go on with it. So nobody has to look for a mistake later.
    fn type_letter(&mut self, f: &Facts, mut letter: char) {
        let field = self.open_bar_mut();
        field.heard.clear();
        if letter == ',' {
            self.type_comma(f);
            return;
        }
        let text = if field.typed { &*field.text } else { "" };
        let (done, name) = text
            .rfind(' ')
            .map_or(("", text), |at| text.split_at(at + 1));
        if (name.is_empty() || name.ends_with('/')) && ('a'..='g').contains(&letter) {
            letter = letter.to_ascii_uppercase();
        }
        let next = format!("{name}{letter}");
        if chord::begins(&next) {
            field.text = format!("{done}{next}");
            field.typed = true;
            return;
        }
        let why = if name.is_empty() {
            format!(
                "No chord begins with {next:?}. Type a letter from A to G first, as in Am, F#m7, or C/E"
            )
        } else {
            format!(
                "There is no chord {next:?}. After the letter come #, b, m, 7, maj7, sus4, or dim, as in Am, F#m7, or C/E"
            )
        };
        self.complain(f, why);
    }

    /// Goes to the middle of the bar. Without a chord before it, the one that goes on has the
    /// first half.
    fn type_comma(&mut self, f: &Facts) {
        let before = self.chord_before(f, self.open_bar().bar);
        let field = self.open_bar_mut();
        let why = if let Some(name) = field.unread() {
            isnt_a_chord(&name, "Complete it before the comma")
        } else if field.text.contains(' ') {
            "A bar has room for two chords. Press → for the next bar".into()
        } else if !field.text.is_empty() || before.is_some() {
            if let Some(before) = before.filter(|_| field.text.is_empty()) {
                field.text = before;
            }
            field.text.push(' ');
            field.typed = true;
            return;
        } else {
            "Type the chord of the first half before the comma".into()
        };
        self.complain(f, why);
    }

    /// The chord that goes on into a bar.
    fn chord_before(&self, f: &Facts, bar: usize) -> Option<String> {
        let chords = self.loop_now(f);
        let last = |bar: &String| bar.split_whitespace().last().map(str::to_owned);
        chords.bars.iter().take(bar).filter_map(last).next_back()
    }

    /// Saves the bar and goes to another one. After the last bar comes a new one.
    fn move_bar(&mut self, f: &Facts, right: bool) {
        let mut bars = self.loop_now(f).bars;
        let field = self.open_bar();
        let bar = field.bar;
        let is_empty = field.text.trim().is_empty();
        let adds_nothing = bar >= bars.len() && is_empty;
        if !right {
            if adds_nothing {
                self.choose_at(f, bars.len().saturating_sub(1));
            } else if self.save_bar(f) {
                self.choose_at(f, bar.saturating_sub(1));
            }
        } else if adds_nothing && bars.is_empty() {
            self.complain(
                f,
                "Type a chord for bar 1, as in Am, F#m7, or C/E, or play it",
            );
        } else if bar + 1 >= LONGEST_LOOP {
            if self.save_bar(f) {
                self.choose_at(f, bar);
                self.complain(f, no_room());
            }
        } else if adds_nothing && bars.last().is_some_and(String::is_empty) {
            let count = bars.len();
            self.complain(
                f,
                format!(
                    "Bar {count} is empty already. Type a chord for bar {}, or press enter",
                    count + 1
                ),
            );
        } else if adds_nothing {
            // The chord before goes on through this one.
            bars.push(String::new());
            self.write_bars(f, bars);
            self.choose_at(f, bar + 1);
        } else if self.save_bar(f) {
            self.choose_at(f, bar + 1);
        }
    }

    /// Takes back a letter, and what is saved only when nobody typed. A pad has no letters to
    /// take back.
    fn erase_chord(&mut self, f: &Facts, k: &KeyPress) {
        let mut bars = self.loop_now(f).bars;
        let field = self.open_bar_mut();
        field.heard.clear();
        let bar = field.bar;
        if field.has_typed_letters() {
            field.text.pop();
            if k.pad {
                field.text.clear();
            }
        } else if bar >= bars.len() {
            self.choose_at(f, bars.len().saturating_sub(1));
        } else if !bars[bar].is_empty() && bars.len() > 1 {
            field.text.clear();
            field.typed = false;
            bars[bar].clear();
            self.write_bars(f, bars);
        } else if bar == bars.len() - 1 {
            bars.pop();
            let was_only = bars.is_empty();
            self.write_bars(f, bars);
            self.choose_at(f, bar.saturating_sub(1));
            if was_only {
                self.open_bar_mut().text.clear();
            }
        } else {
            self.complain(
                f,
                "Only the last bar can be removed. In this one, the chord before goes on",
            );
        }
    }

    /// Writes what somebody typed. It returns false for something that isn't a chord, and says
    /// so.
    fn save_bar(&mut self, f: &Facts) -> bool {
        let field = self.open_bar();
        if !field.typed {
            return true;
        }
        if let Some(name) = field.unread() {
            self.complain(f, isnt_a_chord(&name, "Go on typing, or press backspace"));
            return false;
        }
        let mut bars = self.loop_now(f).bars;
        let bar = field.text.split_whitespace().collect::<Vec<_>>().join(" ");
        match bars.get_mut(field.bar) {
            Some(old) if *old == bar => return true,
            Some(old) => *old = bar,
            None if bar.is_empty() => return true,
            None => bars.push(bar),
        }
        self.write_bars(f, bars);
        true
    }

    /// Changes the bars. When their number changes while the clock runs, the bar that plays
    /// keeps its place, so the band doesn't jump.
    fn write_bars(&mut self, f: &Facts, bars: Vec<String>) {
        let mut chords = self.loop_now(f);
        let heard = f.clock.heard();
        if bars.len() != chords.bars.len()
            && heard.goes()
            && heard.bar >= 1
            && !heard.run.is_empty()
        {
            let at = place_in_loop(&chords, &heard)
                .filter(|at| *at < bars.len())
                .unwrap_or(0);
            chords.begins = Some(LoopBegin {
                start_at: heard.run,
                bar: heard.bar - bar_of(at),
                ..LoopBegin::default()
            });
        }
        if bars.iter().all(String::is_empty) {
            chords = Loop {
                learn: chords.learn,
                ..Loop::default()
            };
        } else {
            chords.bars = bars;
        }
        self.write_loop(chords);
    }

    /// Closes the field for something else, and saves what is a chord by then.
    fn close_chords(&mut self, f: &Facts) {
        let field = self.open_bar_mut();
        field.take_heard();
        if field.typed
            && let Some(name) = field.unread()
        {
            self.complain(f, format!("{name:?} isn't saved: it isn't a chord yet"));
        } else {
            self.save_bar(f);
        }
        self.chords = None;
    }

    /// Hears a chord for the chosen bar, and closes the field when nobody uses it any more.
    pub(crate) fn follow_chords(&mut self, f: &Facts) {
        let Some(field) = &self.chords else {
            return;
        };
        let chords = self.loop_now(f);
        if f.clock.wanted.is_none()
            || self.id() != PAGE_CHORDS
            || chords.learn.is_some()
            || field.bar > chords.bars.len()
        {
            self.chords = None;
            return;
        }
        if f.keyboard_lost || f.keyboard != field.keyboard {
            self.close_chords(f);
            return;
        }
        if self.hear_chosen(f) && f.now - self.open_bar().used >= NOBODY_CHOOSES {
            self.close_chords(f);
            // Somebody can still be typing, and X or a letter of a part would do something
            // else. The space bar and the pads work at once.
            self.numb_until = f.now + STILL_TYPING;
            self.pad_closed = true;
        }
    }

    /// Takes the chord that somebody plays into the bar. It counts when all of its keys are up
    /// again, or when the next chord is down. A melody changes nothing. It returns whether the
    /// same bar is still open.
    fn hear_chosen(&mut self, f: &Facts) -> bool {
        let Some(played) = &f.played else {
            return true;
        };
        let field = self.open_bar_mut();
        let notes = field.newest(played);
        if notes.is_empty() {
            return true;
        }
        let follows = next_chord_at(&notes);
        let (next, until) = follows.map_or((f.now, notes.len()), |at| (notes[at].start, at));
        let down = follows.is_none() && notes.iter().any(|each| each.down);
        let Some(name) = name_together(&notes[..until], next) else {
            field.heard.clear();
            if !down {
                field.since = f.now;
            }
            return true;
        };
        field.used = f.now;
        field.heard = name;
        if down {
            return true;
        }
        if f.clock.heard().goes() {
            // Otherwise everything that somebody plays over the loop would go into it.
            self.close_chords(f);
            return false;
        }
        field.take_heard();
        self.move_bar(f, true);
        if let Some(field) = &mut self.chords {
            field.since = next;
        }
        // Either another bar is open, or somebody used this one just now.
        self.chords.is_some()
    }

    pub(crate) fn chord_foot(&self, f: &Facts, page: &mut Page) {
        page.foot.clear();
        hint(page, true, "enter", "save");
        hint(
            page,
            !self.open_bar().shown().is_empty() || !self.loop_now(f).bars.is_empty(),
            "backspace",
            "erase",
        );
        hint(page, true, "← →", "save, and another bar");
        hint(page, true, "esc", "cancel");
    }
}
