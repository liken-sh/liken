//! What the API server says about the studio, and which of its sessions the screen is about.

use std::cmp::{Ordering, Reverse};

use jiff::Timestamp;
use recording::{Conditions, Object, Recorder, Recording, Studio};

use super::trouble::{Kind, trouble_of};
use crate::reasons;
use crate::studio::{Unusable, WiredChannel, ready_source, select};
use crate::time::zone;

/// The objects of one namespace that the screen depends on.
#[derive(Clone, Debug, Default)]
pub struct Objects {
    pub recorders: Vec<Recorder>,
    pub recordings: Vec<Recording>,
    pub studios: Vec<Studio>,
    /// The cluster has no Studio kind.
    pub studio_kind_missing: bool,
}

impl Objects {
    /// Returns the Studio of a Recorder.
    pub fn studio_of(&self, recorder: Option<&Recorder>) -> Option<&Studio> {
        let named = &recorder?.spec.studio;
        self.studios
            .iter()
            .find(|each| each.metadata.name == *named)
    }
}

/// A track that the next session would record.
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct NextTrack {
    pub number: i64,
    pub name: String,
}

/// What matters to one Recorder.
#[derive(Clone, Debug, Default)]
pub struct Sight {
    pub recorder: Option<Recorder>,
    /// What the next session would record. When none can start now, there are no tracks, and
    /// `blocked` says why.
    pub tracks: Vec<NextTrack>,
    pub blocked: String,
    /// The session that the screen is about. It's active, or its recorder is still finishing.
    pub shown: Option<Recording>,
    /// The newest session that is over.
    pub last: Option<Recording>,
    /// The session that needs a person most, of the ones that are older than `last` and aren't
    /// archived because of a fault.
    pub unsaved: Option<Recording>,
}

/// Finds what matters to a Recorder.
pub fn see(namespace: &str, name: &str, held: &Objects) -> Sight {
    let named = |each: &&Recorder| each.metadata().name == name;
    let Some(recorder) = held.recorders.iter().rfind(named) else {
        return Sight::default();
    };
    let (shown, last, unsaved) = sessions_of(&recorder.spec.studio, &held.recordings);
    let (tracks, blocked) = match next_tracks(namespace, recorder, held) {
        Ok(tracks) => (tracks, String::new()),
        Err(why) => (Vec::new(), why),
    };
    Sight {
        recorder: Some(recorder.clone()),
        tracks,
        blocked,
        shown: shown.cloned(),
        last: last.cloned(),
        unsaved: unsaved.cloned(),
    }
}

/// Returns what the next session would record, or why none can start.
fn next_tracks(
    namespace: &str,
    recorder: &Recorder,
    held: &Objects,
) -> Result<Vec<NextTrack>, String> {
    let spec = &recorder.spec;
    if zone(&spec.time_zone).is_none() {
        return Err(format!(
            "spec.timeZone of the Recorder {} is {:?}, which isn't an IANA time zone",
            recorder.metadata.name, spec.time_zone
        ));
    }
    if held.studio_kind_missing {
        return Err("The cluster has no Studio kind. Install studio-operator".into());
    }
    let named = |each: &&Studio| each.metadata.name == spec.studio;
    let from = held.studios.iter().rfind(named).ok_or_else(|| {
        format!(
            "The namespace {namespace} has no Studio named {}",
            spec.studio
        )
    })?;
    let tracks = select(&from.spec, &spec.channels.include, &spec.channels.exclude)
        .map_err(|fault| sentence(&fault.to_string()))?;
    let source = tracks.first().map_or("", |track| &*track.source);
    if let Some(other) = tracks.iter().find(|track| track.source != source) {
        return Err(several_sources(&tracks[0], other));
    }
    ready_source(from, source).map_err(|why| not_ready(from, &why))?;
    Ok(tracks
        .into_iter()
        .map(|track| NextTrack {
            number: track.number,
            name: track.name,
        })
        .collect())
}

fn several_sources(first: &WiredChannel, other: &WiredChannel) -> String {
    format!(
        "The channel {} is on {} and {} is on {}, and one Recording records from one interface. Select the channels of one, and create another Recording for the other",
        first.name, first.source, other.name, other.source
    )
}

/// Returns why a Studio's Source can't be used now. The person who reads it holds an
/// instrument, so the usual cause has words of its own in place of the names of objects:
/// `studio-operator` gives these reasons when no audio interface answers to its selector, and
/// usually the mixer is off or unplugged then.
///
/// A Studio with several interfaces is ready only when all of them are there. The message of
/// its condition starts with the name of the entry that is away, and without that name a
/// person could look at the wrong mixer.
pub fn not_ready(from: &Studio, why: &Unusable) -> String {
    let name = &from.metadata.name;
    match why {
        Unusable::NotReady {
            reason, message, ..
        } if matches!(&**reason, "NoMatch" | "SourceNotFound" | "SourceNotReady") => {
            if from.spec.sources.len() > 1 {
                return format!("Not every audio interface of {name} is available. {message}");
            }
            format!(
                "The audio interface of {name} isn't available. Turn the mixer on and check its USB cable"
            )
        }
        _ => sentence(&why.to_string()),
    }
}

/// Returns a text with a capital, as a message starts.
pub fn sentence(text: &str) -> String {
    let mut letters = text.chars();
    let first = letters.next().map(|first| first.to_ascii_uppercase());
    first.into_iter().chain(letters).collect()
}

/// Returns the session that the screen of a Studio is about, and the two that are over which
/// the Ready screen reports on. Several can be active, and the first is the one that has audio,
/// because the others wait for it.
///
/// The person who just played wants to know what became of that take, so `last` is always the
/// newest. The audio of an older one that isn't archived is only in the outbox, so `unsaved`
/// has it too.
fn sessions_of<'a>(
    studio: &str,
    recordings: &'a [Recording],
) -> (
    Option<&'a Recording>,
    Option<&'a Recording>,
    Option<&'a Recording>,
) {
    let (goes_on, ended): (Vec<_>, Vec<_>) = recordings
        .iter()
        .filter(|each| each.spec.studio == studio)
        .partition(|each| each.active() || is_finishing(each));
    let shown = goes_on.into_iter().min_by(|a, b| precedence(a, b));
    let last = ended.iter().copied().min_by(|a, b| newest(a, b));
    let unsaved = ended
        .into_iter()
        .filter(|each| trouble_of(each).kind != Kind::None)
        .filter(|each| last.is_none_or(|last| !std::ptr::eq(*each, last)))
        .min_by(|a, b| concern(a, b));
    (shown, last, unsaved)
}

/// Orders the sessions that are over by their end, the latest first.
fn newest(a: &Recording, b: &Recording) -> Ordering {
    over(b)
        .cmp(&over(a))
        .then_with(|| a.metadata.name.cmp(&b.metadata.name))
}

/// Orders the sessions that aren't archived. One that waits for a person comes before one that
/// is tried again, because nothing else will save it.
fn concern(a: &Recording, b: &Recording) -> Ordering {
    Reverse(trouble_of(a).kind)
        .cmp(&Reverse(trouble_of(b).kind))
        .then_with(|| newest(a, b))
}

/// Returns when a session ended. One that never got its interface has no such time in its
/// status, and then the operator's last word about its archive is the closest.
fn over(session: &Recording) -> Option<Timestamp> {
    let status = &session.status;
    let snapshot = || status.snapshot.as_ref().map(|held| held.taken_at);
    let archived = || {
        let held = status.conditions.named(reasons::ARCHIVED);
        held.map(|held| held.last_transition_time)
    };
    status.ended_at.or_else(snapshot).or_else(archived)
}

fn precedence(a: &Recording, b: &Recording) -> Ordering {
    let rank = |session: &Recording| {
        let snapshot = session.status.snapshot.as_ref();
        (
            !session.active(),
            session.status.started_at.is_none(),
            snapshot.map_or(Timestamp::MAX, |held| held.taken_at),
        )
    };
    rank(a)
        .cmp(&rank(b))
        .then_with(|| a.metadata.name.cmp(&b.metadata.name))
}

/// Says whether a session that ended can still have a recorder.
fn is_finishing(session: &Recording) -> bool {
    let status = &session.status;
    !status.recorder_address.is_empty()
        || status.ended_at.is_none()
            && status.snapshot.is_some()
            && status.archive.markers.is_empty()
}
