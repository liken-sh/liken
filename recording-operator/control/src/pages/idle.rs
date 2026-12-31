//! A Recording of a song that nobody closed. It would fill the disk, so it ends after half an
//! hour without a sign of anybody.

use super::Pages;
use crate::effects::Effect;
use crate::facts::{Facts, Level};
use crate::time::{Span, Time};

/// How long a room can be empty.
const SONG_FORGOTTEN: Span = Span::minutes(30);

/// The wait after a stop that failed.
const STOP_AGAIN: Span = Span::minutes(1);

/// In dBFS. A sound from there on is a person.
pub(crate) const SOMEBODY_THERE: f64 = -45.0;

#[derive(Clone, Debug, Default)]
pub(super) struct IdleSong {
    since: Time,
    /// The Recording that got its end already.
    ended: String,
}

impl IdleSong {
    pub fn use_now(&mut self, now: Time) {
        self.since = now;
    }
}

impl Pages {
    /// Ends the forgotten Recording of a song. It counts from the last key, the last take, and
    /// the last sound. While nobody knows the levels, somebody can be playing, so that time
    /// doesn't count either. A Sequencer is nobody. A Recording without a song never ends here.
    pub(super) fn end_idle(&mut self, f: &Facts, levels: &[Level]) {
        let is_person =
            |level: &Level| level.peak >= SOMEBODY_THERE && !f.clock.is_by_sequencer(&level.name);
        let sounds = !f.levels_known() || levels.iter().any(is_person);
        let plays = self
            .song
            .as_ref()
            .is_some_and(|song| song.playing().is_some());
        let Some(held) = f.room.active().filter(|held| {
            !held.spec.song.is_empty() && !sounds && !plays && !self.idle.since.is_never()
        }) else {
            self.idle.use_now(f.now);
            return;
        };
        let (name, uid) = (&held.metadata.name, &held.metadata.uid);
        if f.now - self.idle.since < SONG_FORGOTTEN || self.idle.ended == *uid {
            return;
        }
        self.idle.ended.clone_from(uid);
        self.ended.clone_from(uid);
        self.request(Effect::StopRecording {
            name: name.clone(),
            uid: uid.clone(),
        });
        self.complain(f, "Recording stopped after 30 minutes without playing");
    }

    /// Takes the reason why a [`Effect::StopRecording`] ended nothing. The room is still being
    /// saved, so the page of its song comes back.
    pub fn stopping_failed(&mut self, f: &Facts, uid: &str, why: &str) {
        if self.ended == uid {
            self.ended.clear();
        }
        if self.idle.ended == uid {
            self.idle.ended.clear();
            self.idle.since = f.now + STOP_AGAIN - SONG_FORGOTTEN;
        }
        self.complain(f, why);
    }
}

#[cfg(test)]
mod tests;
