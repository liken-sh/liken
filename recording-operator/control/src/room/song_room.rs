//! The Recording of a song. The first take of an evening asks for it, and esc or an empty room
//! ends it. The space bar of the live view has its own way (`press.rs`), and no song is needed
//! for that.

#[cfg(test)]
mod tests;

use std::sync::{Arc, Mutex, PoisonError};

use crate::facts::Facts;
use crate::feeds::Tell;
use crate::now::Clock;
use crate::pages::Pages;
use crate::requests::{PRESS_TIME, Underway, complain};
use crate::time::{Span, Time};

use super::press::{Presser, recording_of};

/// The wait before the next request after one that got no answer.
const RETRY: Span = Span::seconds(1);

/// What a take asks for.
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct Wanted {
    pub name: String,
    pub song: String,
    /// Nobody expects the Recording after it.
    pub until: Time,
}

/// A Recording that isn't there yet.
struct Wish {
    wanted: Wanted,
    is_sending: bool,
    next: Time,
    /// What is in the way.
    why: String,
}

/// What became of one request about a Recording.
#[derive(Clone, Debug, PartialEq, Eq)]
pub enum RoomAnswer {
    /// The Recording with this name is there.
    Started(String),
    NotStarted {
        name: String,
        why: String,
        /// Another request can work.
        is_later: bool,
    },
    /// The Recording with this uid didn't end.
    NotStopped { uid: String, why: String },
}

/// Starts and ends the Recordings of songs beside the loop.
pub struct SongRoom {
    presser: Presser,
    clock: Clock,
    underway: Arc<Underway>,
    changed: Tell,
    wish: Option<Wish>,
    answers: Arc<Mutex<Vec<RoomAnswer>>>,
}

impl SongRoom {
    pub fn new(presser: Presser, clock: Clock, underway: Arc<Underway>, changed: Tell) -> Self {
        Self {
            presser,
            clock,
            underway,
            changed,
            wish: None,
            answers: Arc::default(),
        }
    }

    /// Takes the wish of a take. [`Self::go_on`] sends it.
    pub fn want(&mut self, wanted: Wanted) {
        self.wish = Some(Wish {
            wanted,
            is_sending: false,
            next: Time::NEVER,
            why: "Take canceled: the recorder wasn't ready in time".to_owned(),
        });
    }

    /// Sends the request of a take that waits, until its time is over. The last session can
    /// still have the interface for a moment, and a Recording that waits for it would start by
    /// itself when nobody expects it any more. `is_reachable` says that the watch isn't behind.
    pub fn go_on(&mut self, f: &Facts, pages: &mut Pages, is_reachable: bool) {
        let Some(wish) = self.wish.as_mut().filter(|wish| !wish.is_sending) else {
            return;
        };
        let is_stopping = || f.room.shown.as_ref().is_some_and(|shown| !shown.active());
        if pages.unwanted == wish.wanted.name {
            self.wish = None;
        } else if f.now >= wish.wanted.until {
            let why = std::mem::take(&mut wish.why);
            self.wish = None;
            pages.recording_failed(f, &why);
        } else if is_reachable && is_stopping() {
            "Take canceled: the last session is still finishing".clone_into(&mut wish.why);
        } else if f.now >= wish.next {
            wish.is_sending = true;
            let wanted = wish.wanted.clone();
            let left = PRESS_TIME.min(self.clock.left(wanted.until));
            let presser = self.presser.within(left);
            let underway = Arc::clone(&self.underway);
            self.answer_later(async move {
                tokio::select! {
                    biased;
                    () = underway.ended() => None,
                    answer = presser.record_for(&wanted) => Some(answer),
                }
            });
        }
    }

    /// Ends a Recording. The request arrives also when `control` ends.
    pub fn stop(&self, name: String, uid: String) {
        let presser = self.presser.clone();
        self.answer_later(async move {
            let why = presser
                .within(PRESS_TIME)
                .disarm(&name, &uid)
                .await
                .complaint;
            (!why.is_empty()).then_some(RoomAnswer::NotStopped { uid, why })
        });
    }

    fn answer_later(&self, request: impl Future<Output = Option<RoomAnswer>> + Send + 'static) {
        let (answers, changed) = (Arc::clone(&self.answers), Arc::clone(&self.changed));
        self.underway.spawn(async move {
            if let Some(answer) = request.await {
                answers
                    .lock()
                    .unwrap_or_else(PoisonError::into_inner)
                    .push(answer);
                changed();
            }
        });
    }

    /// Gives the pages the answers since the last call.
    pub fn hear(&mut self, f: &Facts, pages: &mut Pages) {
        let answers =
            std::mem::take(&mut *self.answers.lock().unwrap_or_else(PoisonError::into_inner));
        for answer in answers {
            self.take(f, pages, answer);
        }
    }

    fn take(&mut self, f: &Facts, pages: &mut Pages, answer: RoomAnswer) {
        match answer {
            RoomAnswer::NotStopped { uid, why } => pages.stopping_failed(f, &uid, &why),
            RoomAnswer::Started(name) => {
                self.wish.take_if(|wish| wish.wanted.name == name);
            }
            RoomAnswer::NotStarted {
                name,
                why,
                is_later,
            } => {
                let Some(wish) = self.wish.as_mut().filter(|wish| wish.wanted.name == name) else {
                    return;
                };
                if is_later {
                    (wish.is_sending, wish.next, wish.why) = (false, f.now + RETRY, why);
                } else {
                    self.wish = None;
                    pages.recording_failed(f, &why);
                }
            }
        }
    }
}

impl Presser {
    /// Creates the Recording of a song. As a press does, it reads the API server first. A session
    /// that somebody else started in the meantime would hold the interface, and this one would
    /// wait for it and start by itself.
    async fn record_for(&self, wanted: &Wanted) -> RoomAnswer {
        let name = wanted.name.clone();
        let failed = |why: String, is_later| RoomAnswer::NotStarted {
            name: name.clone(),
            why,
            is_later,
        };
        let held = match self.objects().await {
            Ok(held) => held,
            Err(failure) => {
                (self.log)(format!(
                    "reading the studio for a take of a song: {failure}"
                ));
                return failed(complain(&failure), true);
            }
        };
        let now = self.see(&held);
        if let Some(shown) = &now.shown {
            return if shown.metadata.name == wanted.name {
                // Only the answer of the last request got lost.
                RoomAnswer::Started(name)
            } else if shown.active() {
                failed(
                    "Take canceled: something else is recording".to_owned(),
                    false,
                )
            } else {
                let why = "Take canceled: the last session is still finishing";
                failed(why.to_owned(), true)
            };
        }
        let Some(recorder) = &now.recorder else {
            return failed("This screen's Recorder was deleted".to_owned(), false);
        };
        if !now.blocked.is_empty() {
            return failed(format!("Take canceled. {}", now.blocked), false);
        }
        let mut recording = recording_of(recorder, &wanted.name);
        recording.spec.song.clone_from(&wanted.song);
        // A take follows the click of its song, and the clock doesn't run.
        recording.spec.clock = None;
        let answer = self.create(&recording).await;
        if answer.complaint.is_empty() {
            return RoomAnswer::Started(name);
        }
        // The next request finds the Recording if only the answer got lost.
        failed(answer.complaint, !answer.created.is_empty())
    }
}
