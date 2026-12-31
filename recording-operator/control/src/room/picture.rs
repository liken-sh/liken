//! What the screen shows about the studio and its session. `screen/testdata` has an example of
//! each state.
//!
//! The screen never guesses. What control can't find out is unknown, because a person who reads
//! Ready talks freely.

use recording::{Conditions, Recording};
use screen_contract::{Line, Session, State, Track};

use super::hearing::Hearing;
use super::live_view::small;
use super::sight::Sight;
use super::trouble::{clock, last_of, some_text};
use crate::reasons::{self, is_ordinary, is_unannounced};
use crate::recorder::time_limit;
use crate::time::{Span, Time};

/// How long a session can take to start or to stop before the screen says what it waits for.
/// Most take less.
const PATIENCE: Span = Span::seconds(10);

/// How long a recorder that has just started can take to answer.
const FIRST_CONTACT: Span = Span::seconds(5);

/// How long before the end of a session by its `maxDuration` the screen says so.
const LIMIT_WARNING: Span = Span::minutes(15);

const NO_API_SERVER: &str = "Can't reach the cluster";
const NO_RECORDER: &str = "The recorder isn't responding. Your audio may not be saving";

/// Everything that a picture depends on beside the objects and the recorder.
#[derive(Clone, Debug, Default)]
pub struct Moment {
    pub now: Time,
    /// The watches have the present state of the API server.
    pub reachable: bool,
    /// When the shown session first had its present activity.
    pub since: Time,
    /// The last known length and gaps of the shown session. They stay when its recorder is
    /// gone.
    pub seconds: f64,
    pub gaps: i64,
    /// What is wrong with a key press.
    pub complaint: String,
    /// Nobody can press anything.
    pub keyboard_lost: bool,
    /// No pad does what its key does.
    pub pads_lost: bool,
    /// The complaint says that no session can start. The watch doesn't show that yet.
    pub cant_start: bool,
}

/// Draws the state of the studio, the session, and its tracks.
pub fn draw(sight: &Sight, heard: &Hearing, moment: &Moment) -> Line {
    let last = |session: &Option<Recording>| {
        let session = session.as_ref();
        session.map(|session| last_of(session, moment.now))
    };
    let mut line = Line {
        last: last(&sight.last),
        unsaved: last(&sight.unsaved),
        no_keyboard: moment.keyboard_lost,
        no_pads: moment.pads_lost,
        ..Line::default()
    };
    if let Some(recorder) = &sight.recorder {
        line.studio.clone_from(&recorder.spec.studio);
    }
    let mut message;
    if let Some(shown) = &sight.shown {
        line.session = Some(Session {
            name: shown.metadata.name.clone(),
            seconds: moment.seconds,
            gaps: small(moment.gaps),
            ..Session::default()
        });
        (line.state, message) = session_state(shown, heard, moment);
        line.tracks = tracks_of(shown, heard, line.state, moment.now);
        line.muted = line.state == State::Recording && capturing(shown).0 == reasons::SOURCE_MUTED;
    } else {
        (line.state, message) = idle_state(sight, moment);
        if line.state == State::Ready && !moment.cant_start {
            let tracks = sight.tracks.iter();
            line.tracks = tracks
                .map(|track| new_track(&track.name, track.number))
                .collect();
        }
    }
    if !moment.complaint.is_empty() {
        message.clone_from(&moment.complaint);
    } else if message.is_empty() && moment.keyboard_lost {
        message = "No keyboard found".into();
    }
    line.message = some_text(&message);
    line
}

fn idle_state(sight: &Sight, moment: &Moment) -> (State, String) {
    if !moment.reachable {
        return (State::Unknown, NO_API_SERVER.into());
    }
    if sight.recorder.is_none() {
        return (State::Unknown, "This screen's Recorder was deleted".into());
    }
    if sight.blocked.is_empty() {
        return (State::Ready, String::new());
    }
    (State::Ready, format!("Can't record. {}", sight.blocked))
}

/// Trusts the recorder more than the API server about whether audio is being saved, because the
/// recorder is the one that saves it.
fn session_state(session: &Recording, h: &Hearing, moment: &Moment) -> (State, String) {
    let heard = h.current(moment.now);
    let saves = heard.is_some_and(|heard| heard.capturing);
    let status = &session.status;
    if !moment.reachable {
        if saves && session.active() {
            let message = format!("{NO_API_SERVER}, so the space bar can't stop the recording");
            return (State::Recording, message);
        }
        return (State::Unknown, NO_API_SERVER.into());
    }
    if !session.active() {
        return (State::Stopping, what_it_stops_for(session, moment));
    }
    if saves {
        return (State::Recording, warning_of(session, h, moment.now));
    }
    if let Some(heard) = heard {
        if heard.has_audio() || status.started_at.is_some() {
            return (State::Interrupted, heard.message.clone());
        }
        return (
            State::Starting,
            moment.patient(&heard.reason, &heard.message),
        );
    }
    if !status.recorder_address.is_empty() {
        let is_new = moment.now - h.since < FIRST_CONTACT;
        if status.started_at.is_none() && h.state.is_none() && !h.lost && is_new {
            return (State::Starting, String::new());
        }
        return (State::Unknown, NO_RECORDER.into());
    }
    let (reason, message) = capturing(session);
    if status.started_at.is_some() {
        return (State::Interrupted, message.into());
    }
    if reason.is_empty() && moment.now - moment.since >= PATIENCE {
        return (State::Starting, "Waiting for the recording to start".into());
    }
    (State::Starting, moment.patient(reason, message))
}

fn what_it_stops_for(session: &Recording, moment: &Moment) -> String {
    if moment.now - moment.since < PATIENCE {
        return String::new();
    }
    if session.status.ended_at.is_none() {
        return "Waiting for the recording to stop".into();
    }
    let archived = session.status.conditions.named(reasons::ARCHIVED);
    archived
        .map(|held| held.message.clone())
        .unwrap_or_default()
}

/// Returns the reason and the message of the operator about the audio.
fn capturing(session: &Recording) -> (&str, &str) {
    let reported = session.status.conditions.named(reasons::CAPTURING);
    reported.map_or(("", ""), |held| (&held.reason, &held.message))
}

impl Moment {
    /// Returns the message of a reason that is part of every session only when it takes long.
    fn patient(&self, reason: &str, message: &str) -> String {
        let usual = is_ordinary(reason) && reason != reasons::SOURCE_HELD_BY_RECORDING;
        if (usual || is_unannounced(reason)) && self.now - self.since < PATIENCE {
            return String::new();
        }
        message.into()
    }
}

/// Returns the first thing that can spoil a session that is being saved.
fn warning_of(session: &Recording, heard: &Hearing, now: Time) -> String {
    let (reason, message) = capturing(session);
    if matches!(
        reason,
        reasons::SOURCE_MUTED | reasons::SOURCE_VOLUME_NOT_UNITY
    ) {
        return message.into();
    }
    if !heard.warnings.slow.is_empty() {
        return heard.warnings.slow.clone();
    }
    if heard.warnings.low {
        return "Less than an hour of disk space left".into();
    }
    match deadline(session) {
        Some(due) if due - now < LIMIT_WARNING => format!(
            "Recording stops at {}, at the {} limit",
            clock(session, due),
            session.spec.max_duration
        ),
        _ => String::new(),
    }
}

/// Returns when the operator ends a session. A session can't be repeated, so every doubt means
/// never: a limit of zero, one that doesn't parse, and a session without audio.
///
/// `status.startedAt` has the clock of the recorder's machine. A machine that started without
/// the right time could report a start from years ago, and the limit would have passed at once.
/// The recorder can't have started before the operator took the snapshot, so an earlier start
/// is replaced by that time, which is the operator's own. A clock that is ahead only makes the
/// session longer.
fn deadline(session: &Recording) -> Option<Time> {
    let limit = time_limit(&session.spec)?;
    let started = session.status.started_at?;
    let taken = session.status.snapshot.as_ref()?.taken_at;
    Some(Time::from(started.max(taken)) + limit)
}

fn new_track(name: &str, number: i64) -> Track {
    Track {
        name: name.into(),
        number: Some(small(number)),
        ..Track::default()
    }
}

fn tracks_of(session: &Recording, heard: &Hearing, state: State, now: Time) -> Vec<Track> {
    let snapshot = session.status.snapshot.iter();
    let tracks = snapshot.flat_map(|held| &held.tracks);
    let mut tracks: Vec<_> = tracks
        .map(|track| new_track(&track.name, track.number))
        .collect();
    if state == State::Recording && heard.peaks.len() == tracks.len() && heard.measures(now) {
        for (track, peak) in tracks.iter_mut().zip(&heard.peaks) {
            track.peak = Some(*peak);
        }
        if heard.rms.len() == tracks.len() {
            for (track, rms) in tracks.iter_mut().zip(&heard.rms) {
                track.rms = Some(*rms);
            }
        }
    }
    tracks
}
