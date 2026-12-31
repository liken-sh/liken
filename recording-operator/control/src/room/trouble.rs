//! What became of the sessions that are over.

use jiff::Timestamp;
use recording::{Conditions, Recording};
use screen_contract::{Last, LastState};

use crate::reasons::{self, is_ordinary, is_unannounced};
use crate::time::{Time, zone};

/// The recorder's command that moves a session into the archive.
const ARCHIVE: &str = "archive";

/// Who can end the trouble. A later one matters more.
#[derive(Clone, Copy, Debug, Default, PartialEq, Eq, PartialOrd, Ord)]
pub enum Kind {
    #[default]
    None,
    /// The operator or Kubernetes tries again.
    Repeats,
    NeedsPerson,
}

/// What keeps a session that is over out of the archive.
#[derive(Clone, Debug, Default, PartialEq, Eq)]
pub struct Trouble {
    pub kind: Kind,
    pub message: String,
    /// When the operator tries again, if anybody knows.
    pub retry_at: Option<Time>,
}

/// Returns why a session isn't archived. A Job that failed has a failure in the status, and one
/// that can't start has only the condition.
pub fn trouble_of(session: &Recording) -> Trouble {
    let held = session.status.conditions.named(reasons::ARCHIVED);
    let (reason, message) = held.map_or(("", ""), |held| (&held.reason, &held.message));
    if in_archive(session) || recorded_nothing(session) {
        return Trouble::default();
    }
    let trouble = |kind, message: &str, retry_at| Trouble {
        kind,
        message: message.into(),
        retry_at,
    };
    match &session.status.archive.failure {
        // A person asked to discard this audio, so nobody misses it.
        Some(last) if last.command != ARCHIVE => Trouble::default(),
        Some(last) if last.retry_at.is_none() => trouble(Kind::NeedsPerson, &last.message, None),
        _ if reason == reasons::OUTBOX_MISSING => trouble(Kind::NeedsPerson, message, None),
        Some(last) => trouble(Kind::Repeats, &last.message, last.retry_at.map(Time::from)),
        None if reason.is_empty() || is_ordinary(reason) || is_unannounced(reason) => {
            Trouble::default()
        }
        None => trouble(Kind::Repeats, message, None),
    }
}

/// Says whether a session that is over has no audio. One without a snapshot never had a
/// recorder.
fn recorded_nothing(session: &Recording) -> bool {
    let held = session.status.conditions.named(reasons::ARCHIVED);
    session.status.snapshot.is_none()
        || held.is_some_and(|held| held.reason == reasons::NOTHING_RECORDED)
}

/// Says whether all audio of a session is in the archive. The operator writes the hash of the
/// markers only after a Job that verified every track. When somebody changes the markers later,
/// `Archived` is `False` until another Job has written them to `session.yaml`, or for as long
/// as that fails. The audio is safe all that time.
fn in_archive(session: &Recording) -> bool {
    let held = session.status.conditions.named(reasons::ARCHIVED);
    held.is_some_and(recording::Condition::is_true) || !session.status.archive.markers.is_empty()
}

/// Says what became of a session that ended.
pub fn last_of(session: &Recording, now: Time) -> Last {
    let found = trouble_of(session);
    let (state, message) = if recorded_nothing(session) {
        (LastState::Empty, String::new())
    } else if in_archive(session) {
        (LastState::Saved, String::new())
    } else if found.kind == Kind::NeedsPerson {
        (LastState::Failed, found.message)
    } else if let Some(retry_at) = found.retry_at {
        // The time comes first, because the screen cuts the end of a text that is too long for
        // it.
        let again = if now < retry_at {
            "Trying again"
        } else {
            "Was due to try again"
        };
        let at = clock(session, retry_at);
        (
            LastState::Saving,
            format!("{again} at {at}. {}", found.message),
        )
    } else {
        (LastState::Saving, found.message)
    };
    Last {
        state,
        directory: some_text(&session.status.archive.directory),
        message: some_text(&message),
    }
}

/// Returns the time of day in a session's time zone.
pub fn clock(session: &Recording, at: Time) -> String {
    let zone = zone(&session.spec.time_zone).unwrap_or(jiff::tz::TimeZone::UTC);
    let at = Timestamp::from(at).to_zoned_datetime(zone);
    at.strftime("%H:%M").to_string()
}

/// Returns a text that the line has only when it says something.
pub fn some_text(text: &str) -> Option<String> {
    (!text.is_empty()).then(|| text.into())
}
