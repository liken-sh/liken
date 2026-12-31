//! What the API server has of a song: the writes, their answers, and the newer Songs from the
//! watch.

use std::sync::Arc;

use recording::{Metadata, Song, SongStatus};

use super::OpenedSong;
use super::opened::EDIT_TIME;
use crate::effects::{Effect, SongAnswer, SongChange, WriteSong};
use crate::facts::Facts;
use crate::pages::{Pages, next_number};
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

    /// Sends the oldest changes that no answer has. The takes are in a write of their own,
    /// because only they count for as long as it takes.
    pub(crate) fn next_write(&mut self, f: &Facts, last_number: &mut i64) -> Option<WriteSong> {
        if self.sent > 0 || f.now < self.retry_at || self.session.is_some() {
            return None;
        }
        self.waiting.retain(|late| late.take || f.now <= late.until);
        let first = self.waiting.first()?;
        let mut until = first.until;
        let change = if self.known {
            let alike = self
                .waiting
                .iter()
                .take_while(|late| late.take == first.take);
            let edits: Vec<_> = alike
                .map(|late| {
                    until = late.until;
                    late.change.clone()
                })
                .collect();
            self.sent = edits.len();
            SongChange::Edit {
                name: self.name.clone(),
                uid: self.base.metadata.uid.clone(),
                edits,
            }
        } else {
            if self.waiting.iter().any(|late| late.take) {
                until = Time::NEVER;
            }
            self.sent = self.waiting.len();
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
        done.retain(|late| late.take);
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
