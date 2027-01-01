//! The page that is open, and what each key does on it. Everything here only decides: facts and
//! a key go in, and effects and the page for the screen come out. A page has one list of what
//! can be done now ([`Actions`]), and the keys that the kernel sends, the foot of the page, and
//! a press all come from it. So a key that the page doesn't show does nothing.

mod actions;
#[cfg(test)]
pub(crate) mod examples;
mod idle;
mod pads;
mod picture;
mod press;
mod tick;

pub(crate) use idle::SOMEBODY_THERE;

pub(crate) use actions::{Actions, action};
pub(crate) use picture::{KeyWords, Word, empty_page, explain, hint, text, words};

use crate::chords::{ChordField, LateChords, Listening, LoopSaving};
use crate::clock::RoomClock;
use crate::effects::Effect;
use crate::facts::Facts;
use crate::live_view::RowNumbers;
use crate::player::Do;
use crate::songs::{NameField, OpenedSong};
use crate::take::Ears;
use crate::time::{Span, Time};
use idle::IdleSong;
use press::HeldKey;

/// The names of the pages for the queue of the keys.
pub const PAGE_MAIN: &str = "main";
pub const PAGE_SONGS: &str = "songs";
pub const PAGE_SONG: &str = "song";
/// The live view while somebody changes a bar of the chord loop. The screen gets it as the live
/// view.
pub const PAGE_CHORDS: &str = "main chords";

/// How long a complaint stays without another key.
const NOTE_TIME: Span = Span::seconds(30);

/// The time in which a second space bar is a mistake.
pub(crate) const TWICE_PRESSED: Span = Span::millis(700);

/// How long the space bar does nothing after something ended by itself. Somebody who wanted to
/// stop it presses a little late, and would start another take.
pub(crate) const ENDED_ALONE: Span = Span::seconds(2);

/// How long no key works after a field that closed by itself. Somebody can still be typing, and
/// an X throws a take away.
pub(crate) const STILL_TYPING: Span = Span::seconds(2);

/// The time between two lines of the screen while something moves.
pub(crate) const LINE_GAP: Span = Span::millis(50);

#[derive(Clone, Copy, Debug, Default, PartialEq, Eq)]
pub(crate) enum Open {
    #[default]
    LiveView,
    Songs,
    Song,
}

/// The state of the page. Only the loop of `control` uses it.
#[derive(Clone, Debug, Default)]
pub struct Pages {
    pub(crate) open: Open,
    pub(crate) help: bool,
    /// The first track of the lit row of the live view, and the lit row of the songs, by its
    /// uid. Both are empty until somebody lights one.
    pub(crate) input: String,
    pub(crate) choice: String,
    /// The lit Sequencer of the live view. An input is lit while it is empty.
    pub(crate) sequencer: String,
    pub clock: RoomClock,
    /// The rows of the live view by their digits.
    pub(crate) numbers: RowNumbers,
    pub(crate) song: Option<OpenedSong>,
    /// The name that somebody types. After one that closed by itself, no key works until
    /// `numb_until`.
    pub(crate) field: Option<NameField>,
    pub(crate) numb_until: Time,
    /// A pad closed the last field.
    pub(crate) pad_closed: bool,
    /// The bar of the chord loop that somebody chose.
    pub(crate) chords: Option<ChordField>,
    /// The loop that they teach, and when L works again.
    pub(crate) listening: Option<Listening>,
    pub(crate) teaches_at: Time,
    /// When the last input went away from somebody who teaches.
    pub(crate) deaf_since: Time,
    /// The loop whose last chords can still get a name.
    pub(crate) late: Option<LateChords>,
    pub saving: LoopSaving,
    /// The songs that somebody closed before every take was written.
    pub(crate) leaving: Vec<OpenedSong>,

    /// It stands beside the clock until the next key, and the complaint at the foot.
    pub(crate) note: String,
    pub(crate) complaint: String,
    complaint_until: Time,
    /// The page said that layers can be late.
    pub(crate) said_late: bool,

    pub(crate) deaf_until: Time,
    held: HeldKey,
    /// When somebody pressed the last key that did something, and the last space bar.
    acted_at: Time,
    spaced_at: Time,

    pub(crate) ears: Ears,
    /// The input that somebody played last, and when the levels came that the page has used.
    pub(crate) heard: String,
    heard_at: Time,
    idle: IdleSong,
    /// The Recording that somebody ended here. The watch shows it a moment later.
    pub(crate) ended: String,
    /// The name of a Recording that was asked for, and whose song somebody closed before it was
    /// there.
    pub unwanted: String,
    /// The last run that got a stop.
    pub(crate) quieted: String,
    /// It keeps the runs, the loads, and the writes apart.
    pub(crate) last_number: i64,

    pub(crate) effects: Vec<Effect>,
}

/// Returns a number that this program and the ones before it never used.
pub(crate) fn next_number(last: &mut i64, now: Time) -> i64 {
    *last = (*last + 1).max(now.as_milliseconds());
    *last
}

impl Pages {
    pub(crate) fn number(&mut self, f: &Facts) -> i64 {
        next_number(&mut self.last_number, f.now)
    }

    /// Asks for an effect.
    pub(crate) fn request(&mut self, effect: Effect) {
        if let Effect::Command(command) = &effect
            && command.r#do == Do::Stop
        {
            self.quieted.clone_from(&command.run);
        }
        self.effects.push(effect);
    }

    /// Says something at the foot of the page.
    pub fn complain(&mut self, f: &Facts, text: impl Into<String>) {
        self.complaint = text.into();
        self.complaint_until = f.now + NOTE_TIME;
    }

    /// Whether the live view is open, and no bar of its loop.
    pub(crate) fn is_live_view(&self) -> bool {
        self.id() == PAGE_MAIN
    }

    /// The same, also with an open bar.
    fn is_on_live_view(&self) -> bool {
        self.page_id() == PAGE_MAIN
    }

    /// Names the page for the queue of the keys. An open field is a page of its own, so a letter
    /// for a name never acts on a song.
    pub fn id(&self) -> String {
        let page = self.page_id();
        if let Some(field) = &self.field {
            return self.field_id(&field.row);
        }
        if self.chords.is_some() && page == PAGE_MAIN {
            return PAGE_CHORDS.into();
        }
        page
    }

    /// Names the page of the field for this row.
    pub(crate) fn field_id(&self, row: &str) -> String {
        format!("{} name {row}", self.page_id())
    }

    pub(crate) fn page_id(&self) -> String {
        match &self.song {
            Some(song) => format!("{PAGE_SONG} {}", song.name),
            None if self.open == Open::Songs => PAGE_SONGS.into(),
            None => PAGE_MAIN.into(),
        }
    }

    pub(crate) fn toggle_help(&mut self) {
        self.help = !self.help;
    }

    /// Whether a complaint is on the page now.
    fn complains(&self, now: Time) -> bool {
        now < self.complaint_until && !self.complaint.is_empty()
    }
}
