//! What the API server has of a song: the writes, their answers, and the newer Songs from the
//! watch.

use std::sync::Arc;

use recording::{Metadata, Song, SongStatus};

use super::OpenedSong;
use super::opened::{EDIT_TIME, LateEdit};
use super::typed::Typed;
use crate::effects::{Effect, SongAnswer, SongChange, WriteSong};
use crate::facts::Facts;
use crate::pages::{Pages, next_number};
use crate::requests::NO_ANSWER;
use crate::time::Time;

impl OpenedSong {
    /// Takes a newer Song from the watch. A generation counts the changes of the spec, so an
    /// older one is from before a write of ours.
    pub(crate) fn refresh(&mut self, f: &Facts) {
        if self.session.is_some() {
            self.fill(f);
        }
        let before = self.heard_song();
        if f.room.keeps_for(&self.name).is_some() {
            self.asked = Time::NEVER;
        }
        let is_ours = |song: &&Arc<Song>| {
            song.metadata.name == self.name
                && (!self.known || song.metadata.uid == self.base.metadata.uid)
        };
        match f.songs.iter().find(is_ours) {
            Some(song) if self.known => {
                self.seen = true;
                self.accept(song);
            }
            Some(song) if self.sent == 0 => {
                // The answer to our create was lost, or the watch showed the Recording of a
                // song before the Song.
                (self.known, self.fresh) = (true, false);
                self.accept(song);
            }
            None if self.seen && !f.no_songs => self.lose(),
            _ => {}
        }
        self.settle_rows(&before);
    }

    /// Whether this is an entry for the song. The Song of a new one can be unknown here or there.
    pub(super) fn is_song(&self, song: &Song) -> bool {
        let (ours, theirs) = (&self.base.metadata, &song.metadata);
        self.name == theirs.name && (!self.known || theirs.uid.is_empty() || ours.uid == theirs.uid)
    }

    /// Returns the page of an opened song with the changes that this one still has. Whether there
    /// is a Song is what the list says, because somebody can have deleted it.
    pub(super) fn open_again(self, opened: Self) -> Self {
        Self {
            base: self.base,
            fresh: self.fresh,
            waiting: self.waiting,
            sent: self.sent,
            writing: self.writing,
            ..opened
        }
    }

    /// Takes a newer Song while the page of this one is closed.
    pub(crate) fn refresh_closed(&mut self, f: &Facts) {
        let found = f.songs.iter().find(|song| self.is_song(song));
        if let Some(song) = found {
            // The answer to our create can be lost.
            self.known = true;
            self.accept(song);
        }
    }

    fn accept(&mut self, next: &Arc<Song>) {
        let (now, then) = (&self.base.metadata, &next.metadata);
        if then.generation < now.generation && then.uid == now.uid {
            return;
        }
        let before = std::mem::replace(&mut self.base, Arc::clone(next));
        // The operator writes the status after the spec.
        for held in &before.status.recordings {
            if crate::song::recording_in(&self.base, &held.uid).is_none() {
                Arc::make_mut(&mut self.base)
                    .status
                    .recordings
                    .push(held.clone());
            }
        }
    }

    /// Keeps the page after somebody deleted the Song. The next take creates it again, because
    /// no take may be lost.
    fn lose(&mut self) {
        (self.known, self.seen) = (false, false);
        let metadata = &mut Arc::make_mut(&mut self.base).metadata;
        metadata.uid.clear();
        metadata.generation = 0;
    }

    /// Whether a change can go out now.
    fn can_write(&self, f: &Facts) -> bool {
        self.sent == 0 && f.now >= self.retry_at && self.session.is_none()
    }

    /// Looks at the changes that waited, because the write of a take before them had no answer.
    /// What somebody typed still counts, unless somebody else changed the same thing since. The
    /// others are of no use any more after a while. The answer says what comes to nothing.
    pub(crate) fn give_up_late(&mut self, f: &Facts) -> Option<&'static str> {
        if !self.can_write(f) {
            return None;
        }
        let has_song = self.known || self.waiting.iter().any(|late| late.take);
        let mut spec = self.base.spec.clone();
        let mut why = None;
        self.waiting.retain(|late| {
            let typed = late.change.typed();
            // A name must not bring back a song that somebody deleted.
            let counts = late.take || f.now <= late.until || typed.is_some() && has_song;
            if !counts {
                why = Some(NO_ANSWER);
                return false;
            }
            let is_older = |typed: &Typed| !late.over.contains(&typed.in_song(&spec));
            if let Some(typed) = typed.filter(is_older)
                && !late.change.is_in(&spec)
            {
                why = Some(typed.was_changed());
                return false;
            }
            late.change.apply(&mut spec);
            true
        });
        why
    }

    /// Sends the oldest changes that no answer has. The takes are in a write of their own,
    /// because only they count for as long as it takes.
    pub(crate) fn next_write(&mut self, f: &Facts, last_number: &mut i64) -> Option<WriteSong> {
        if !self.can_write(f) {
            return None;
        }
        let first = self.waiting.first()?;
        let alike = |late: &&LateEdit| !self.known || late.take == first.take;
        let sent: Vec<_> = self.waiting.iter().take_while(alike).collect();
        // What somebody typed has all of its time from now on, also when it waited for a take. A
        // mute after it doesn't change that.
        let time_of = |late: &&LateEdit| match late.change.typed() {
            Some(_) => f.now + EDIT_TIME,
            None => late.until,
        };
        let until = if sent.iter().any(|late| late.take) {
            Time::NEVER
        } else {
            sent.iter().map(time_of).max()?
        };
        let edits: Vec<_> = sent.into_iter().map(|late| late.change.clone()).collect();
        self.sent = edits.len();
        let change = if self.known {
            SongChange::Edit {
                name: self.name.clone(),
                uid: self.base.metadata.uid.clone(),
                edits,
            }
        } else {
            let mut song = Arc::unwrap_or_clone(self.view());
            song.metadata = Metadata {
                name: self.name.clone(),
                namespace: song.metadata.namespace,
                ..Metadata::default()
            };
            song.status = SongStatus::default();
            SongChange::Create(Box::new(song))
        };
        self.writing = next_number(last_number, f.now);
        Some(WriteSong {
            id: self.writing,
            change,
            until: Some(until).filter(|until| !until.is_never()),
        })
    }

    fn take_answer(&mut self, f: &Facts, answer: &SongAnswer) {
        let later = self.waiting.split_off(self.sent);
        let mut done = std::mem::replace(&mut self.waiting, later);
        self.sent = 0;
        if let Some(song) = &answer.song {
            self.known = true;
            self.accept(&Arc::new(Song::clone(song)));
            return;
        }
        if answer.gone {
            self.lose();
        }
        self.retry_at = f.now + EDIT_TIME;
        for failed in done.extract_if(.., |late| !late.take) {
            // The song can still have what was there before the one that failed.
            let same = |late: &&mut LateEdit| late.change.typed() == failed.change.typed();
            let after = self.waiting.iter_mut().filter(same);
            after.for_each(|late| late.over.extend_from_slice(&failed.over));
        }
        self.waiting.splice(0..0, done);
    }
}

impl Pages {
    /// Takes what became of a write.
    pub fn answer(&mut self, f: &Facts, answer: &SongAnswer) -> Vec<Effect> {
        let songs = self.leaving.iter_mut().chain(&mut self.song);
        let mut found = false;
        for song in songs.filter(|song| song.sent > 0 && song.writing == answer.id) {
            song.take_answer(f, answer);
            found = true;
        }
        if found && answer.song.is_none() && !answer.complaint.is_empty() {
            self.complain(f, answer.complaint.clone());
        }
        self.settle(f)
    }
}

#[cfg(test)]
mod tests;
