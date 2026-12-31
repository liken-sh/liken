//! What a session of the Studio says about itself: its name, its date, and the clock that
//! somebody played to.

use std::collections::BTreeSet;

use jiff::tz::TimeZone;
use recording::{Conditions, Recorder, Recording, RecordingStatus, TempoChange};
use sha2::{Digest, Sha256};

use crate::reasons::{ARCHIVED, NOTHING_RECORDED};
use crate::time::{Time, zone};

/// The longest name that can be the value of a label.
const LONGEST_NAME: usize = 63;

/// The name of a session of a Recorder that starts at a moment.
pub fn name_of(recorder: &Recorder, now: Time) -> String {
    let suffix = now.suffix(&zone(&recorder.spec.time_zone).unwrap_or(TimeZone::UTC));
    shorten(&recorder.metadata.name, LONGEST_NAME - suffix.len()) + &suffix
}

/// Cuts a long name, and adds a part of its hash, so that two long names stay different.
fn shorten(name: &str, limit: usize) -> String {
    if name.len() <= limit {
        return name.to_owned();
    }
    let hash: String = Sha256::digest(name)
        .iter()
        .take(4)
        .map(|byte| format!("{byte:02x}"))
        .collect();
    let kept = name.get(..limit - hash.len() - 1).unwrap_or_default();
    format!("{}-{hash}", kept.trim_end_matches(['.', '-']))
}

/// When a session began.
pub fn start_of(session: &Recording) -> Time {
    session
        .status
        .started_at
        .map_or_else(|| born_at(&session.metadata), Time::from)
}

pub fn born_at(metadata: &recording::Metadata) -> Time {
    metadata.creation_timestamp.map_or(Time::NEVER, Time::from)
}

/// Whether all audio of a session is in the archive. The operator writes the hash of the
/// markers only after a Job that verified every track. When somebody changes the markers
/// later, `Archived` is False until another Job has written them to `session.yaml`, or for as
/// long as that fails. The audio is safe all that time.
pub fn is_in_archive(session: &Recording) -> bool {
    let status = &session.status;
    !status.archive.markers.is_empty()
        || status
            .conditions
            .named(ARCHIVED)
            .is_some_and(recording::Condition::is_true)
}

/// Whether a session has no sound at all, because nobody ever chose its interface or a file
/// never began.
pub fn recorded_nothing(session: &Recording) -> bool {
    let status = &session.status;
    status.snapshot.is_none()
        || status
            .conditions
            .named(ARCHIVED)
            .is_some_and(|held| held.reason == NOTHING_RECORDED)
}

/// The only tempo that a session has from its first sound on, and nothing when it has none or
/// several. Where only the place of the bars changed, the first entry counts, with the end of
/// the last one.
pub fn one_tempo(status: &RecordingStatus, sound: i64) -> Option<TempoChange> {
    let entries = one_clock(status, sound);
    let end_frame = entries.last()?.end_frame;
    let only = entries.into_iter().next()?;
    Some(TempoChange { end_frame, ..only })
}

/// The entries of that tempo. All after the first are places at which the bars moved, because
/// the files have less sound than time passed, or more. A second start of the clock counts as
/// another tempo, because its bars don't follow from the first. A start that somebody stopped
/// before the first sound doesn't count: nobody played to it. A sound of 0 leaves none out.
pub fn one_clock(status: &RecordingStatus, sound: i64) -> Vec<TempoChange> {
    let ended = |change: &&TempoChange| change.end_frame.is_some_and(|end| end <= sound);
    let unplayed: BTreeSet<&str> = status
        .tempo
        .iter()
        .filter(ended)
        .map(|change| &*change.start_at)
        .collect();
    let mut only: Vec<TempoChange> = Vec::new();
    for held in status
        .tempo
        .iter()
        .filter(|held| !unplayed.contains(&*held.start_at))
    {
        if only
            .first()
            .is_none_or(|first| held.start_at == first.start_at && held.tempo == first.tempo)
        {
            only.push(held.clone());
        } else if status.frames == 0 || held.frame < status.frames {
            return Vec::new();
        }
    }
    only
}

#[cfg(test)]
mod tests {
    use serde_json::{from_value, json};

    use super::*;

    /// Returns the frames of the only tempo of a session with these entries. An entry has its
    /// first frame, its tempo, and when the clock started.
    fn tempo(frames: i64, entries: &[(i64, i64, &str)]) -> Option<(i64, Option<i64>)> {
        let entries: Vec<_> = entries
            .iter()
            .map(|(frame, tempo, start)| {
                json!({"frame": frame, "startAt": start,
                    "beatsPerMinute": tempo, "beats": 4, "unit": 4})
            })
            .collect();
        let mut status: RecordingStatus =
            from_value(json!({"frames": frames, "tempo": entries})).unwrap();
        if let Some(last) = status.tempo.last_mut() {
            last.end_frame = Some(900);
        }
        one_tempo(&status, 0).map(|one| (one.frame, one.end_frame))
    }

    #[test]
    fn which_session_has_one_tempo() {
        let (one, two) = ((10, 120, "a"), (500, 120, "b"));
        for (frames, entries, want) in [
            (1000, &[][..], None),
            (1000, &[one], Some((10, Some(900)))),
            (1000, &[one, two], None),
            // The second one is after the end, and when nobody knows the end, it counts.
            (500, &[one, two], Some((10, None))),
            (0, &[one, two], None),
            // The bars of the same clock moved.
            (
                1000,
                &[one, (383, 120, "a"), (526, 120, "a")],
                Some((10, Some(900))),
            ),
            (1000, &[one, (383, 90, "a"), (526, 120, "a")], None),
        ] {
            assert_eq!(tempo(frames, entries), want, "{frames}: {entries:?}");
        }
    }
}
