//! What a press of the space bar does. It ends the session on the screen, whoever started it,
//! and starts one when there is none. While a session stops, a press does nothing.
//!
//! A press acts now or not at all. A request that fails is reported on the screen and never
//! sent again, because a session that starts minutes later would record people who don't expect
//! it.

#[cfg(test)]
pub(super) mod tests;

use std::sync::Arc;
use std::time::Duration;

use http::Method;
use recording::{BackingOf, Chords, ClockOf, Object, Recorder, Recording, RecordingSpec, Studio};
use serde_json::json;
use tokio::time::Instant;

use super::sight::{Objects, Sight, see};
use crate::cluster::{Cluster, Failure};
use crate::encoding;
use crate::feeds::Log;
use crate::recorder::OnScreen;
use crate::requests::{PRESS_TIME, RefusedCreate, complain, message_of, not_done};
use crate::session::name_of;
use crate::time::{Span, Time};

/// How long the key does nothing after a press that counted. The watch can show the result of a
/// press within milliseconds, so that alone wouldn't stop a double press from starting a session
/// and ending it.
pub const BOUNCE: Span = Span::seconds(1);

/// How long the key waits for the watch to show the result of a press. After it, the key works
/// again.
const LIMIT: Span = Span::seconds(10);

/// What the screen says before the reason why no session can start.
const NO_START: &str = "Can't record. ";

/// How long the screen says that a press had no effect.
pub const COMPLAINT_TIME: Span = Span::seconds(30);

/// A press that counted.
#[derive(Clone, Debug, PartialEq)]
pub struct Press {
    pub at: Time,
    /// Is missing while the requests are under way.
    pub answer: Option<Answer>,
}

impl Press {
    /// Whether the key does nothing because of this press. After a failure, a person can press
    /// again at once.
    pub fn waits(&self, now: Time) -> bool {
        let Some(answer) = &self.answer else {
            return true;
        };
        answer.complaint.is_empty() && now - self.at < LIMIT
    }

    /// Whether the watch doesn't show what the API server has. It had the time to show the
    /// result of an accepted press.
    pub fn is_lost(&self, now: Time) -> bool {
        self.answer.as_ref().is_some_and(|answer| {
            answer.is_unseen || answer.complaint.is_empty() && now - self.at >= LIMIT
        })
    }
}

/// The result of a press's requests.
#[derive(Clone, Debug, Default, PartialEq, Eq)]
pub struct Answer {
    /// The name of the Recording that the press asked for.
    pub created: String,
    /// The uid of the one that it ended.
    pub ended: String,
    /// The created Recording is somebody else's, which the API server has and the watch hasn't
    /// shown. The screen is wrong until it does.
    pub is_unseen: bool,
    /// Why the press failed.
    pub complaint: String,
    /// No session can start now, which the API server has and the screen doesn't show yet.
    pub cant_start: bool,
}

impl Answer {
    /// Whether the press can have changed something.
    pub fn asked(&self) -> bool {
        !self.created.is_empty() || !self.ended.is_empty()
    }

    /// Whether the objects show what the press changed.
    pub fn is_visible<'a>(&self, recordings: impl IntoIterator<Item = &'a Recording>) -> bool {
        let mut recordings = recordings.into_iter();
        if !self.created.is_empty() {
            return recordings.any(|held| held.metadata.name == self.created);
        }
        !recordings.any(|held| held.metadata.uid == self.ended && held.active())
    }
}

/// Sends the requests of a press.
#[derive(Clone)]
pub struct Presser {
    cluster: Cluster,
    namespace: Arc<str>,
    recorder: Arc<str>,
    pub(super) log: Log,
}

impl Presser {
    pub fn new(cluster: Cluster, namespace: &str, recorder: &str, log: Log) -> Self {
        Self {
            cluster,
            namespace: namespace.into(),
            recorder: recorder.into(),
            log,
        }
    }

    /// The same for requests that all have to be over within a time.
    pub(super) fn within(&self, time: Duration) -> Self {
        Self {
            cluster: self.cluster.until(Instant::now() + time),
            ..self.clone()
        }
    }

    /// Decides and sends. `watched` is what the watch shows, or nothing when that can be out of
    /// date. `last` is the answer of an earlier press whose result never arrived. When the API
    /// server has that result, this press wants what that one did, because the screen has not
    /// shown a change since.
    ///
    /// Only the end of the session that the watch shows needs no other read. A watch can be
    /// behind although it looks healthy, and a Recording that is created during a session waits
    /// for that one to end. It would then start by itself, when nobody expects it. So this reads
    /// the API server before it creates one.
    ///
    /// `ended` returns when `control` ends. The end of a session still goes out then, because
    /// nobody else would end it. A create doesn't, because its people don't see it any more. One
    /// that went out before can still arrive, and nobody waits for its answer. The next `control`
    /// shows that session.
    pub async fn act(
        &self,
        at: Time,
        watched: Option<&Sight>,
        last: &Answer,
        ended: impl Future,
    ) -> Answer {
        let presser = self.within(PRESS_TIME);
        presser.decide(at, watched, last, ended).await
    }

    async fn decide(
        &self,
        at: Time,
        watched: Option<&Sight>,
        last: &Answer,
        ended: impl Future,
    ) -> Answer {
        let read;
        let now = if let Some(watched) = watched.filter(|watched| watched.shown.is_some()) {
            watched
        } else {
            let held = match self.objects().await {
                Ok(held) => held,
                Err(failure) => {
                    self.note(format!("reading the studio for a key press: {failure}"));
                    return Answer {
                        complaint: complain(&failure),
                        ..Answer::default()
                    };
                }
            };
            if !last.ended.is_empty() && last.is_visible(&held.recordings) {
                return Answer {
                    ended: last.ended.clone(),
                    ..Answer::default()
                };
            }
            read = self.see(&held);
            &read
        };
        if let Some(shown) = &now.shown {
            let name = &shown.metadata.name;
            if watched.is_some_and(|watched| watched.shown.is_none()) {
                // The person saw Ready and didn't ask to end this session.
                self.note(format!(
                    "a key press starts nothing, because the Recording {name} is there already"
                ));
                return Answer {
                    created: name.clone(),
                    is_unseen: true,
                    ..Answer::default()
                };
            }
            if !shown.active() {
                // The screen says Stopping and offers no start. A person who presses again then
                // means to stop, and a new session would record a room where everybody thinks
                // that they are done. It couldn't start yet either, because the recorder still
                // has the interface.
                self.note(format!(
                    "a key press does nothing while the Recording {name} stops"
                ));
                return Answer::default();
            }
            if *name == last.created {
                return Answer {
                    created: name.clone(),
                    ..Answer::default()
                };
            }
            return self.disarm(name, &shown.metadata.uid).await;
        }
        let Some(recorder) = &now.recorder else {
            // The screen already says so.
            let name = &self.recorder;
            self.note(format!(
                "a key press can't start a session, because the Recorder {name} doesn't exist"
            ));
            return Answer::default();
        };
        if !now.blocked.is_empty() {
            // A Recording that waits would start by itself when the cause is gone.
            let blocked = &now.blocked;
            self.note(format!("a key press can't start a session: {blocked}"));
            if watched.is_some_and(|watched| !watched.blocked.is_empty()) {
                // The screen already says so, and stops when the cause is gone.
                return Answer::default();
            }
            return Answer {
                complaint: format!("{NO_START}{blocked}"),
                cant_start: true,
                ..Answer::default()
            };
        }
        let mut wanted = recording_of(recorder, &name_of(recorder, at));
        wanted.spec.play_along = recorder.spec.plays_along().map(|_| BackingOf {
            recorder: recorder.metadata.name.clone(),
            ..BackingOf::default()
        });
        tokio::select! {
            biased;
            _ = ended => Answer::default(),
            answer = self.create(&wanted) => answer,
        }
    }

    fn note(&self, line: String) {
        (self.log)(line);
    }

    pub(super) fn see(&self, held: &Objects) -> Sight {
        see(&self.namespace, &self.recorder, held)
    }

    /// Reads what the screen depends on.
    pub(super) async fn objects(&self) -> Result<Objects, Failure> {
        let (cluster, namespace) = (&self.cluster, &*self.namespace);
        let recorders = cluster.list(namespace).await?;
        let recordings = cluster.list(namespace).await?;
        let studios: Result<Vec<Studio>, _> = cluster.list(namespace).await;
        let studio_kind_missing = studios.as_ref().is_err_and(Failure::not_found);
        Ok(Objects {
            recorders,
            recordings,
            studios: if studio_kind_missing {
                Vec::new()
            } else {
                studios?
            },
            studio_kind_missing,
        })
    }

    /// Ends a session. The uid makes the API server refuse the patch when another Recording has
    /// the name by now.
    pub(super) async fn disarm(&self, name: &str, uid: &str) -> Answer {
        let patch = json!({"metadata": {"uid": uid}, "spec": {"armed": false}});
        let path = Recording::path(&self.namespace, name);
        let body = (
            "application/merge-patch+json",
            patch.to_string().into_bytes(),
        );
        let answer = self.cluster.write(Method::PATCH, &path, body).await;
        let failure = match answer {
            Ok(()) => {
                self.note(format!("a key press ended the Recording {name}"));
                return Answer {
                    ended: uid.to_owned(),
                    ..Answer::default()
                };
            }
            Err(failure) if failure.not_found() => return Answer::default(),
            Err(failure) => failure,
        };
        self.note(format!("disarming the Recording {name}: {failure}"));
        // The session can have ended although the answer got lost.
        let is_unsure = !failure.refused();
        Answer {
            ended: if is_unsure {
                uid.to_owned()
            } else {
                String::new()
            },
            complaint: complain(&failure),
            ..Answer::default()
        }
    }

    /// Creates a Recording.
    pub(super) async fn create(&self, wanted: &Recording) -> Answer {
        let name = &wanted.metadata.name;
        // A Recording from the types always has a JSON.
        let body = encoding::to_vec(wanted).unwrap_or_default();
        let path = Recording::collection(&self.namespace);
        let answer = self
            .cluster
            .write(Method::POST, &path, ("application/json", body))
            .await;
        let created = name.clone();
        let failure = match answer {
            Ok(()) => {
                self.note(format!("a key press created the Recording {name}"));
                return Answer {
                    created,
                    ..Answer::default()
                };
            }
            Err(failure) => failure,
        };
        if failure.refused() && !failure.conflict() {
            let refused = RefusedCreate {
                object: format!("Recording {name}"),
                why: message_of(&failure),
            };
            self.note(format!("creating the Recording {name}: {refused}"));
            return Answer {
                complaint: not_done(&refused),
                ..Answer::default()
            };
        }
        self.note(format!("creating the Recording {name}: {failure}"));
        Answer {
            // The Recording can exist although the answer got lost.
            created: if failure.conflict() {
                String::new()
            } else {
                created
            },
            complaint: complain(&failure),
            ..Answer::default()
        }
    }
}

/// Returns a Recording with the settings of a Recorder.
pub(super) fn recording_of(recorder: &Recorder, name: &str) -> Recording {
    let spec = &recorder.spec;
    let mut wanted = Recording {
        api_version: Recording::api_version(),
        kind: Recording::KIND.to_owned(),
        spec: RecordingSpec {
            studio: spec.studio.clone(),
            armed: Some(true),
            channels: spec.channels.clone(),
            outbox: spec.outbox.clone(),
            archive: spec.archive.clone(),
            time_zone: spec.time_zone.clone(),
            max_duration: spec.max_duration.clone(),
            clock: spec.sends_clock().map(|_| ClockOf {
                recorder: recorder.metadata.name.clone(),
                ..ClockOf::default()
            }),
            // The rest of the settings is only for the live view, and a Recording has no field for
            // it.
            chords: spec
                .chords
                .as_ref()
                .filter(|chords| !chords.inputs.is_empty())
                .map(|chords| Chords {
                    inputs: chords.inputs.clone(),
                    model: chords.model.clone(),
                    ..Chords::default()
                }),
            ..RecordingSpec::default()
        },
        ..Recording::default()
    };
    wanted.metadata.name = name.to_owned();
    wanted
        .metadata
        .namespace
        .clone_from(&recorder.metadata.namespace);
    wanted
}
