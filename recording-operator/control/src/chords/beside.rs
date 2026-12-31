//! The chord in the tuner's place. An input of the tuner that is also one of the chord finder
//! shows a note or a chord, and never takes turns between them. `control` decides that,
//! because it knows both. The chord finder and the tuner don't know each other.

use screen_contract::Chord;

use super::SongChords;
use crate::time::{Span, Time};

/// How long a chord has the same name before the place has it.
const SURELY_CHORD: Span = Span::millis(100);

/// How long the tuner hears one note before it's no part of a chord. Somebody who turns a peg
/// needs the tuner, so the note wins then. The first string of a slow strum is alone for a
/// shorter time.
const SURELY_NOTE: Span = Span::millis(200);

/// How long after a single note its place takes no chord that began with it. The chord finder
/// also has a name for one string, and between two notes nothing has a pitch.
const NOTE_LEAVES: Span = Span::millis(500);

/// How long the pitch of a chord waits for its name. Without one, the tuner shows the pitch,
/// as it does for an input that the chord finder doesn't hear.
const STRUM_WAITS: Span = Span::seconds(1);

/// How long a name stays as it is while something sounds that nobody can name, and then how
/// long it stays dim. In silence it's dim at once.
const CHORD_LEAVES: Span = Span::seconds(1);

/// The age at which a note of the tuner says nothing about now.
const PITCH_CONTACT: Span = Span::millis(300);

/// What one input has in the tuner's place.
#[derive(Clone, Debug, Default, PartialEq)]
pub struct TunersPlace {
    /// The chord, and nothing while the place has a note or nothing.
    name: String,
    /// When somebody last was sure of the chord, and when something last sounded.
    sure_at: Time,
    sounded_at: Time,
    /// The last note of the tuner, since when it's the same, and when it last came.
    note: u8,
    note_since: Time,
    note_at: Time,
    /// When a note was last there for so long that it's no part of a chord.
    single_at: Time,
    /// When the pitch became the one of a chord.
    strum_at: Time,
}

/// What an input shows.
#[derive(Clone, Debug, PartialEq)]
pub enum Beside {
    Chord(Chord),
    Note,
    Nothing,
}

impl TunersPlace {
    /// Takes what the finder and the tuner say now. The note is 0 without one, and `several`
    /// means that it's the pitch of a chord.
    pub fn look(&mut self, now: Time, heard: &SongChords, note: u8, several: bool) -> Beside {
        if !several {
            self.strum_at = Time::NEVER;
        } else if self.strum_at.is_never() {
            self.strum_at = now;
        }
        let note = if several && now - self.strum_at < STRUM_WAITS {
            0
        } else {
            note
        };
        if note != 0 && !several {
            if note != self.note || now - self.note_at > PITCH_CONTACT {
                (self.note, self.note_since) = (note, now);
            }
            self.note_at = now;
        }
        let single = !self.note_at.is_never()
            && now - self.note_at <= PITCH_CONTACT
            && self.note_at - self.note_since >= SURELY_NOTE;
        let sure = !heard.now.is_empty() && now - heard.from >= SURELY_CHORD;
        if !heard.from.is_never() {
            self.sounded_at = now;
        }
        let newer = heard.from > self.single_at || now - self.single_at >= NOTE_LEAVES;
        if single {
            self.name.clear();
            self.single_at = now;
        } else if sure && (several || note == 0 && newer) {
            (self.name, self.sure_at) = (heard.now.clone(), now);
        }
        let otherwise = if note == 0 {
            Beside::Nothing
        } else {
            Beside::Note
        };
        if self.name.is_empty() {
            return otherwise;
        }
        let since = now - self.sure_at;
        let over = self.sounded_at < now || since >= CHORD_LEAVES;
        if over && note != 0 || since >= CHORD_LEAVES * 2 || now - self.sounded_at >= CHORD_LEAVES {
            self.name.clear();
            return otherwise;
        }
        Beside::Chord(Chord {
            name: self.name.clone(),
            over,
        })
    }
}
