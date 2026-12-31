//! What the keys write to a Song. An edit can be made again on a newer version when somebody
//! else changed the Song at the same moment. The edits of one Song go out one after the other,
//! in the order of the keys, and the loop of `control` never waits for them.
//!
//! Until the watch shows an edit, the reads here already have it, so the page doesn't jump
//! back.

mod edits;
mod sending;
#[cfg(test)]
mod tests;

use std::collections::{BTreeMap, BTreeSet};
use std::sync::{Arc, Mutex, MutexGuard, PoisonError};

use recording::{Object, Song};
use tokio::time::sleep_until;

use crate::cluster::{Cluster, Seen, Watch};
use crate::effects::{SongAnswer, SongChange, WriteSong};
use crate::feeds::{Log, Tell};
use crate::now::Clock;
use crate::requests::{NO_ANSWER, Underway};
use edits::{Edit, Held};

/// Writes the Songs of one namespace. Clones are the same writer.
#[derive(Clone)]
pub struct SongWriter(Arc<Shared>);

struct Shared {
    cluster: Cluster,
    namespace: String,
    clock: Clock,
    underway: Arc<Underway>,
    changed: Tell,
    log: Log,
    state: Mutex<State>,
}

#[derive(Default)]
struct State {
    watched: BTreeMap<String, Arc<Song>>,
    songs: BTreeMap<String, Held>,
    answers: Vec<SongAnswer>,
}

impl SongWriter {
    pub fn new(
        cluster: Cluster,
        namespace: &str,
        clock: Clock,
        underway: Arc<Underway>,
        changed: Tell,
        log: Log,
    ) -> Self {
        Self(Arc::new(Shared {
            cluster,
            namespace: namespace.to_owned(),
            clock,
            underway,
            changed,
            log,
            state: Mutex::default(),
        }))
    }

    /// Hands over what the watch shows, unless it is behind.
    pub fn look(&self, watch: &Watch<Song>) -> Seen {
        let seen = watch.seen();
        if seen != Seen::Unknown {
            self.see(watch.objects());
        }
        seen
    }

    /// Takes what the watch shows. Don't call it while the watch is behind.
    pub fn see(&self, songs: Vec<Arc<Song>>) {
        let mut state = self.0.state();
        let named = |song: Arc<Song>| (song.metadata.name.clone(), song);
        let now = songs.into_iter().map(named).collect();
        let before = std::mem::replace(&mut state.watched, now);
        let State { watched, songs, .. } = &mut *state;
        songs.retain(|name, held| {
            let Some(written) = &held.written else {
                return true;
            };
            let written = &written.metadata;
            let is_there = match watched.get(name) {
                // Somebody deleted it.
                None => before
                    .get(name)
                    .is_some_and(|was| was.metadata.uid == written.uid),
                Some(now) => {
                    now.metadata.uid != written.uid || now.metadata.generation >= written.generation
                }
            };
            if is_there {
                held.written = None;
            }
            !held.is_done()
        });
    }

    /// Changes a Song, or creates it. Edits of a new Song can follow at once.
    pub fn write(&self, wanted: WriteSong) {
        let mut state = self.0.state();
        let (name, uid, change) = match wanted.change {
            SongChange::Create(mut song) => {
                song.api_version = Song::api_version();
                song.kind = Song::KIND.to_owned();
                song.metadata.namespace.clone_from(&self.0.namespace);
                let name = song.metadata.name.clone();
                state.songs.entry(name.clone()).or_default().created = Some(Arc::from(song));
                (name, String::new(), None)
            }
            SongChange::Edit { name, uid, edits } => {
                let known = state.base(&name).filter(|_| uid.is_empty());
                let uid = known.map_or(uid, |base| base.metadata.uid.clone());
                (name, uid, Some(edits.into()))
            }
        };
        let held = state.songs.entry(name.clone()).or_default();
        held.edits.push_back(Edit {
            id: wanted.id,
            uid,
            change,
            until: wanted.until,
            sent: None,
            is_unsure: false,
        });
        if let Some(until) = wanted.until {
            let (shared, name) = (Arc::downgrade(&self.0), name.clone());
            let until = self.0.clock.until(until);
            tokio::spawn(async move {
                sleep_until(until).await;
                if let Some(shared) = shared.upgrade() {
                    shared.expire(&name);
                }
            });
        }
        if !std::mem::replace(&mut held.is_sending, true) {
            let shared = Arc::clone(&self.0);
            self.0
                .underway
                .spawn(async move { shared.send(&name).await });
        }
    }

    /// Returns a Song with every edit that is on its way.
    pub fn song(&self, name: &str) -> Option<Arc<Song>> {
        self.0.state().edited(name)
    }

    /// Returns every Song of the namespace in the same way, by name.
    pub fn all(&self) -> Vec<Arc<Song>> {
        let state = self.0.state();
        let names: BTreeSet<_> = state.watched.keys().chain(state.songs.keys()).collect();
        names
            .into_iter()
            .filter_map(|name| state.edited(name))
            .collect()
    }

    /// Returns what became of the edits that ended since the last call, in the order in which
    /// they ended.
    pub fn take(&self) -> Vec<SongAnswer> {
        std::mem::take(&mut self.0.state().answers)
    }

    /// Returns why the edit of a take isn't in the Song yet, and an empty text when none waits
    /// because of a failure.
    pub fn trouble(&self, name: &str) -> String {
        let state = self.0.state();
        state
            .songs
            .get(name)
            .map_or_else(String::new, |held| held.trouble.clone())
    }
}

impl Shared {
    fn state(&self) -> MutexGuard<'_, State> {
        self.state.lock().unwrap_or_else(PoisonError::into_inner)
    }

    /// Gives up the edits that waited too long. The first one is under way and has its own
    /// deadline.
    fn expire(&self, name: &str) {
        let now = self.clock.now();
        let mut state = self.state();
        let Some(held) = state.songs.get_mut(name) else {
            return;
        };
        let first = held.edits.pop_front();
        let (late, kept): (Vec<_>, Vec<_>) = held.edits.drain(..).partition(|e| e.is_late(now));
        held.edits = first.into_iter().chain(kept).collect();
        if late.is_empty() {
            return;
        }
        state.end(late, &SongAnswer::failed(NO_ANSWER));
        drop(state);
        (self.changed)();
    }
}

impl State {
    /// Returns the newest version that `control` knows.
    fn base(&self, name: &str) -> Option<&Arc<Song>> {
        let ours = self
            .songs
            .get(name)
            .and_then(|held| held.written.as_ref().or(held.created.as_ref()));
        ours.or_else(|| self.watched.get(name))
    }

    fn edited(&self, name: &str) -> Option<Arc<Song>> {
        let base = self.base(name)?;
        let edited = self.songs.get(name).map(|held| held.over(base));
        Some(edited.unwrap_or_else(|| Arc::clone(base)))
    }

    /// Gives each edit the same answer.
    fn end(&mut self, edits: impl IntoIterator<Item = Edit>, answer: &SongAnswer) {
        self.answers
            .extend(edits.into_iter().map(|edit| SongAnswer {
                id: edit.id,
                ..answer.clone()
            }));
    }
}

impl SongAnswer {
    fn failed(complaint: impl Into<String>) -> Self {
        Self {
            complaint: complaint.into(),
            ..Self::default()
        }
    }
}
