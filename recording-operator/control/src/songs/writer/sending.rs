//! The requests for the edits of one Song.

use std::sync::Arc;
use std::time::Duration;

use recording::Song;
use serde_json::json;
use tokio::time::{Instant, sleep_until};

use super::edits::{Fields, changes_of, holds};
use super::{Shared, SongAnswer};
use crate::cluster::{Cluster, Failure};
use crate::requests::{KEYS, NO_ANSWER, RefusedCreate, message_of, not_done};

/// How long one request for a take can last.
const TAKE_TIME: Duration = Duration::from_secs(5);

/// The wait before the edit of a take is sent again. No event says that the API server answers
/// again.
const FIRST_RETRY: Duration = Duration::from_millis(250);
const LONGEST_RETRY: Duration = Duration::from_secs(5);

/// Why an attempt changed nothing, as far as anybody knows.
struct Fault {
    /// Is for the log, without what somebody typed.
    text: String,
    complaint: String,
    /// The API server said no.
    is_refused: bool,
    /// There is no such Song.
    is_gone: bool,
}

impl Fault {
    /// Takes a failure without the text of the API server, which quotes names.
    fn of(failure: Failure) -> Self {
        let failure = failure.without_names();
        let refused = failure.refused().then(|| not_done(&failure));
        Self {
            text: message_of(&failure),
            complaint: refused.unwrap_or_else(|| NO_ANSWER.to_owned()),
            is_refused: false,
            is_gone: false,
        }
    }

    fn refused(self) -> Self {
        Self {
            is_refused: true,
            ..self
        }
    }

    fn gone(self) -> Self {
        Self {
            is_gone: true,
            ..self
        }
    }
}

type Attempt = Result<Arc<Song>, Fault>;

impl Shared {
    /// Sends the edits of one Song until there are none.
    pub(super) async fn send(&self, name: &str) {
        let mut delay = FIRST_RETRY;
        while let Some(end) = self.next_end(name) {
            // A request that is under way when `control` ends still arrives.
            let result = self.attempt(&self.cluster.until(end), name).await;
            if self.settle(name, result) {
                delay = FIRST_RETRY;
                continue;
            }
            tokio::select! {
                biased;
                () = self.underway.ended() => {
                    // The next `control` has no edits. A take keeps its beginning, which was
                    // written when it began.
                    (self.log)(format!("control ends with changes of the Song {name} that the API server doesn't have"));
                    return;
                }
                () = sleep_until(self.pause(name, delay)) => {}
            }
            delay = LONGEST_RETRY.min(2 * delay);
        }
    }

    /// Returns when the next request has to be over, or nothing when there is no edit left.
    fn next_end(&self, name: &str) -> Option<Instant> {
        let mut state = self.state();
        let held = state.songs.get_mut(name)?;
        let Some(first) = held.edits.front() else {
            held.is_sending = false;
            if held.is_done() {
                state.songs.remove(name);
            }
            return None;
        };
        let limit = first.until.filter(|_| !held.stays());
        Some(limit.map_or_else(
            || Instant::now() + TAKE_TIME,
            |until| self.clock.until(until),
        ))
    }

    /// Returns when the wait after a failure is over: in time to give up an edit that has a
    /// limit.
    fn pause(&self, name: &str, delay: Duration) -> Instant {
        let again = Instant::now() + delay;
        let state = self.state();
        let held = state.songs.get(name).filter(|held| !held.stays());
        let until = held.and_then(|held| held.edits.front()?.until);
        until.map_or(again, |until| again.min(self.clock.until(until)))
    }

    /// Takes the result of an attempt, and returns `false` when the same edit has to go out
    /// again.
    fn settle(&self, name: &str, result: Attempt) -> bool {
        let is_over = self.settled(name, result);
        (self.changed)();
        is_over
    }

    fn settled(&self, name: &str, result: Attempt) -> bool {
        let now = self.clock.now();
        let mut state = self.state();
        let state = &mut *state;
        let Some(held) = state.songs.get_mut(name) else {
            return true;
        };
        let stays = held.stays();
        let Some(first) = held.edits.front() else {
            return true;
        };
        let (creates, is_late) = (first.change.is_none(), first.is_late(now));
        let fault = match result {
            Ok(song) => {
                let first = held.edits.pop_front();
                (held.created, held.trouble) = (None, String::new());
                let is_new = state.watched.get(name).is_none_or(|seen| {
                    seen.metadata.uid != song.metadata.uid
                        || seen.metadata.generation < song.metadata.generation
                });
                if is_new {
                    held.written = Some(Arc::clone(&song));
                }
                let answer = SongAnswer {
                    song: Some(Box::new(Song::clone(&song))),
                    ..SongAnswer::default()
                };
                state.end(first, &answer);
                return true;
            }
            Err(fault) => fault,
        };
        let text = &fault.text;
        if fault.is_gone || fault.is_refused && creates && !stays {
            // Every edit after it is for a Song that isn't there.
            (self.log)(format!("changing the Song {name}: {text}"));
            let edits = std::mem::take(&mut held.edits);
            (held.created, held.written, held.trouble) = (None, None, String::new());
            let mut answer = SongAnswer::failed(fault.complaint);
            if fault.is_gone {
                answer = SongAnswer::failed("This song was deleted");
                answer.gone = true;
            }
            state.end(edits, &answer);
            return true;
        }
        if stays {
            let trouble = if fault.is_refused {
                format!("Your take couldn't be added to the song: {text}")
            } else {
                "Your take isn't in the song yet. Can't reach the cluster".to_owned()
            };
            if held.trouble != trouble {
                held.trouble = trouble;
                (self.log)(format!(
                    "writing a take to the Song {name}, which goes on until it works: {text}"
                ));
            }
            return false;
        }
        if !fault.is_refused && !is_late {
            return false;
        }
        (self.log)(format!("changing the Song {name}: {text}"));
        let answer = SongAnswer::failed(if fault.is_refused {
            fault.complaint
        } else {
            NO_ANSWER.to_owned()
        });
        let mut ended = 1;
        if creates {
            // There is no Song for the edits after it either.
            (ended, held.created) = (held.edits.len(), None);
        }
        let ended: Vec<_> = held.edits.drain(..ended).collect();
        state.end(ended, &answer);
        true
    }

    /// Sends the first edit. After a conflict it makes the edit again on the newer version, as
    /// often as the time allows.
    async fn attempt(&self, cluster: &Cluster, name: &str) -> Attempt {
        let (mut base, uid, change, is_unsure) = {
            let state = self.state();
            let first = state.songs.get(name).and_then(|held| held.edits.front());
            let Some(first) = first else {
                return Err(self.no_song());
            };
            let base = state.base(name).cloned();
            (
                base,
                first.uid.clone(),
                first.change.clone(),
                first.is_unsure,
            )
        };
        let Some(change) = change else {
            return self.attempt_create(cluster, name, is_unsure).await;
        };
        loop {
            let base_now = match base.take().filter(|_| !is_unsure) {
                Some(base) => base,
                None => {
                    let fresh = self.read(cluster, name).await?;
                    if self
                        .sent(name)
                        .is_some_and(|sent| holds(&fresh.spec, &sent))
                    {
                        // Only the answer got lost.
                        return Ok(fresh);
                    }
                    fresh
                }
            };
            if !uid.is_empty() && base_now.metadata.uid != uid {
                return Err(self.no_song());
            }
            let changes = changes_of(&change, &base_now.spec);
            if changes.is_empty() {
                return Ok(base_now);
            }
            self.note(name, |edit| edit.sent = Some(changes.clone()));
            // It replaces the changed fields of the spec, and a field that this program doesn't
            // know stays as it is. The API server refuses it when the Song has another version.
            let patch = json!({
                "metadata": {"resourceVersion": base_now.metadata.resource_version},
                "spec": changes,
            });
            match cluster.patch(&self.namespace, name, &patch, KEYS).await {
                Ok(written) => return Ok(Arc::new(written)),
                Err(failure) if failure.conflict() => {}
                Err(failure) if failure.not_found() => return Err(Fault::of(failure).gone()),
                Err(failure) if failure.refused() && failure.status() != 429 => {
                    return Err(Fault::of(failure).refused());
                }
                Err(failure) => {
                    self.note(name, |edit| edit.is_unsure = true);
                    return Err(Fault::of(failure));
                }
            }
        }
    }

    /// The Song that somebody changed is another one now.
    fn no_song(&self) -> Fault {
        Fault {
            text: "not found".to_owned(),
            complaint: String::new(),
            is_refused: false,
            is_gone: true,
        }
    }

    fn sent(&self, name: &str) -> Option<Fields> {
        let state = self.state();
        state.songs.get(name)?.edits.front()?.sent.clone()
    }

    fn note(&self, name: &str, act: impl FnOnce(&mut super::Edit)) {
        let mut state = self.state();
        let held = state.songs.get_mut(name);
        if let Some(first) = held.and_then(|held| held.edits.front_mut()) {
            act(first);
        }
    }

    /// Returns the Song as the API server has it.
    async fn read(&self, cluster: &Cluster, name: &str) -> Attempt {
        match cluster.get(&self.namespace, name).await {
            Ok(song) => Ok(Arc::new(song)),
            Err(failure) if failure.not_found() => Err(Fault::of(failure).gone()),
            Err(failure) => Err(Fault::of(failure)),
        }
    }

    async fn attempt_create(&self, cluster: &Cluster, name: &str, is_unsure: bool) -> Attempt {
        let wanted = self
            .state()
            .songs
            .get(name)
            .and_then(|held| held.created.clone());
        let Some(wanted) = wanted else {
            return Err(self.no_song());
        };
        let refused = |why: String| {
            let refused = RefusedCreate {
                object: format!("Song {name}"),
                why,
            };
            Fault {
                text: refused.to_string(),
                complaint: not_done(&refused),
                is_refused: true,
                is_gone: false,
            }
        };
        match cluster.create(&self.namespace, &*wanted, KEYS).await {
            Ok(song) => Ok(Arc::new(song)),
            Err(failure) if failure.conflict() && is_unsure => {
                // The name has the time of the key, so this is the Song of the request whose
                // answer got lost.
                let found = self.read(cluster, name).await;
                found.map_err(|fault| Fault {
                    is_gone: false,
                    ..fault
                })
            }
            Err(failure) if failure.conflict() => {
                Err(refused("another Song has that name".to_owned()))
            }
            Err(failure) if failure.refused() => Err(refused(message_of(&failure.without_names()))),
            Err(failure) => {
                self.note(name, |edit| edit.is_unsure = true);
                Err(Fault::of(failure))
            }
        }
    }
}
