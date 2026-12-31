//! What the first line of the page says about a session: its state, and the sentence below it.

use recording::{Recorder, Recording};
use serde_json::{Value, json};

use crate::room::hearing::{Hearing, RecorderState};
use crate::room::picture::{Moment, draw};
use crate::room::sight::Sight;
use crate::room::trouble::last_of;
use crate::time::{Span, Time};

const START: &str = "2026-12-22T00:15:00Z";
const NO_CLUSTER: &str = "Can't reach the cluster";
const NO_RECORDER: &str = "The recorder isn't responding. Your audio may not be saving";

type Change = fn(&mut Value);
/// What the recorder said last, if it said something.
type Said = Option<RecorderState>;
/// A session with a change, and its recorder.
type Running = (Change, Said);
/// What it is about, the session, the age of what the recorder said, for how long the session has
/// been like that, and the state and the words on the screen.
type StateCase = (
    &'static str,
    Change,
    (i64, Said),
    i64,
    &'static str,
    &'static str,
);
/// What it is about, the session, whether the keyboard is lost, and the two faults.
type FaultCase = (&'static str, Option<Running>, bool, (bool, bool));

fn start() -> Time {
    Time::from(START.parse::<jiff::Timestamp>().unwrap())
}

fn condition(kind: &str, status: &str, reason: &str, message: &str) -> Value {
    json!([{"type": kind, "status": status, "reason": reason, "message": message,
        "lastTransitionTime": START}])
}

fn waits(session: &mut Value, reason: &str, message: &str) {
    session["status"]["conditions"] = condition("Capturing", "False", reason, message);
}

/// Returns a session that saves audio, with a change.
fn session(change: impl FnOnce(&mut Value)) -> Recording {
    let mut session = json!({
        "metadata": {"name": "tuesday", "namespace": "music", "uid": "u"},
        "spec": {"studio": "practice-room", "armed": true, "timeZone": "America/New_York",
            "outbox": {}, "archive": {}},
        "status": {"startedAt": START, "recorderAddress": "music.recorder:8080",
            "snapshot": {"takenAt": START, "tracks": [{"number": 1, "name": "kick"}]},
            "conditions": condition("Capturing", "True", "SavingAudio", "The recorder saves 1 channel")},
    });
    change(&mut session);
    serde_json::from_value(session).unwrap()
}

fn no_audio(session: &mut Value) {
    session["status"]
        .as_object_mut()
        .unwrap()
        .remove("startedAt");
    waits(session, "RecorderStarting", "The pod is starting");
}

fn no_pod(session: &mut Value) {
    let status = session["status"].as_object_mut().unwrap();
    status.remove("recorderAddress");
}

fn ended(session: &mut Value) {
    session["status"]["endedAt"] = json!("2026-12-22T01:15:00Z");
}

fn state(state: Value) -> Option<RecorderState> {
    Some(serde_json::from_value(state).unwrap())
}

fn saves() -> Option<RecorderState> {
    state(json!({"capturing": true, "startedAt": START, "frames": 48000, "sampleRate": 48000}))
}

fn stalls() -> Option<RecorderState> {
    state(json!({"reason": "OutboxStalled", "message": "The disk stalls", "startedAt": START}))
}

fn connects() -> Option<RecorderState> {
    state(json!({"reason": "Connecting", "message": "Waiting for PipeWire"}))
}

/// A sentence that begins with `words`, or none when there are none.
fn says(message: &str, words: &str) -> bool {
    message.contains(words) && message.is_empty() == words.is_empty()
}

/// The last word of a recorder has its age in seconds, and the session has been in this state
/// for a while, also in seconds.
#[test]
fn the_state_of_a_session() {
    let cases: [StateCase; 16] = [
        ("saves", |_| {}, (1, saves()), 3600, "recording", ""),
        ("silent", |_| {}, (6, saves()), 3600, "unknown", NO_RECORDER),
        (
            "saves nothing",
            |_| {},
            (9, stalls()),
            3600,
            "interrupted",
            "The disk stalls",
        ),
        (
            "nothing, and silent",
            |_| {},
            (13, stalls()),
            3600,
            "unknown",
            NO_RECORDER,
        ),
        ("never heard", |_| {}, (0, None), 0, "unknown", NO_RECORDER),
        (
            "the pod is gone",
            |session| {
                no_pod(session);
                waits(session, "RecorderEnded", "The kubelet ended the pod");
            },
            (0, None),
            3600,
            "interrupted",
            "The kubelet ended the pod",
        ),
        ("just started", no_audio, (1, None), 1, "starting", ""),
        (
            "never answered",
            no_audio,
            (6, None),
            6,
            "unknown",
            NO_RECORDER,
        ),
        ("connects", no_audio, (1, connects()), 1, "starting", ""),
        (
            "connects for long",
            no_audio,
            (1, connects()),
            10,
            "starting",
            "Waiting for PipeWire",
        ),
        (
            "no pod yet",
            |session| {
                no_audio(session);
                no_pod(session);
            },
            (0, None),
            1,
            "starting",
            "",
        ),
        (
            "no node takes the pod",
            |session| {
                no_audio(session);
                no_pod(session);
                waits(session, "Unschedulable", "0/1 nodes");
            },
            (0, None),
            1,
            "starting",
            "0/1 nodes",
        ),
        (
            "another one has the Source",
            |session| {
                no_audio(session);
                no_pod(session);
                waits(session, "SourceHeldByRecording", "Another Recording has it");
            },
            (0, None),
            1,
            "starting",
            "Another Recording",
        ),
        ("stops", ended, (1, saves()), 1, "stopping", ""),
        (
            "stops at once",
            |session| session["spec"]["armed"] = json!(false),
            (1, saves()),
            1,
            "stopping",
            "",
        ),
        (
            "doesn't stop",
            |session| session["spec"]["armed"] = json!(false),
            (1, saves()),
            10,
            "stopping",
            "Waiting for the recording to stop",
        ),
    ];
    for (what, change, heard, seconds, want, words) in cases {
        let (got, message) = drawn(session(change), heard, seconds, true);
        assert_eq!(got, want, "{what}: {message}");
        assert!(says(&message, words), "{what}: {message}");
    }
}

/// Without the API server, only the recorder says whether the audio is safe.
#[test]
fn the_state_of_a_session_without_the_api_server() {
    let cases: [(&str, Change, Said, &str, &str); 3] = [
        (
            "saves",
            |_| {},
            saves(),
            "recording",
            "can't stop the recording",
        ),
        ("saves nothing", |_| {}, stalls(), "unknown", NO_CLUSTER),
        ("stops", ended, saves(), "unknown", NO_CLUSTER),
    ];
    for (what, change, heard, want, words) in cases {
        let (got, message) = drawn(session(change), (1, heard), 3600, false);
        assert_eq!(got, want, "{what}: {message}");
        assert!(says(&message, words), "{what}: {message}");
    }
}

fn drawn(
    session: Recording,
    (age, state): (i64, Said),
    seconds: i64,
    reachable: bool,
) -> (String, String) {
    let now = start() + Span::minutes(60);
    let recorder = json!({"metadata": {"name": "practice"}, "spec": {"studio": "practice-room"}});
    let recorder: Recorder = serde_json::from_value(recorder).unwrap();
    let sight = Sight {
        recorder: Some(recorder),
        shown: Some(session),
        ..Sight::default()
    };
    let heard = Hearing {
        since: match state {
            Some(_) => start(),
            None => now - Span::seconds(age),
        },
        state,
        state_at: now - Span::seconds(age),
        ..Hearing::default()
    };
    let moment = Moment {
        now,
        reachable,
        since: now - Span::seconds(seconds),
        ..Moment::default()
    };
    parts(serde_json::to_value(draw(&sight, &heard, &moment)).unwrap())
}

/// Returns the state and the message of a line of the screen.
fn parts(line: Value) -> (String, String) {
    let part = |name: &str| line[name].as_str().unwrap_or_default().to_owned();
    (part("state"), part("message"))
}

#[test]
fn the_warning_of_a_session_that_records() {
    let muted: Change = |session| waits(session, "SourceMuted", "The Source is muted");
    let limited: Change = |session| session["spec"]["maxDuration"] = json!("2h");
    let cases: [(&str, Change, i64, &str, &str); 4] = [
        ("nothing", limited, 60, "", ""),
        (
            "a slow disk",
            |_| {},
            60,
            "The disk is slow",
            "The disk is slow",
        ),
        (
            "the mute comes first",
            muted,
            60,
            "The disk is slow",
            "The Source is muted",
        ),
        (
            "the limit",
            limited,
            106,
            "",
            "Recording stops at 21:15, at the 2h limit",
        ),
    ];
    for (what, change, minutes, slow, want) in cases {
        let now = start() + Span::minutes(minutes);
        let mut heard = Hearing {
            since: start(),
            state: saves(),
            state_at: now,
            ..Hearing::default()
        };
        heard.warnings.slow = slow.into();
        let sight = Sight {
            shown: Some(session(change)),
            ..Sight::default()
        };
        let moment = Moment {
            now,
            reachable: true,
            since: start(),
            ..Moment::default()
        };
        let line = serde_json::to_value(draw(&sight, &heard, &moment)).unwrap();
        assert_eq!(parts(line).1, want, "{what}");
    }
}

/// The failure has its command, and in how many minutes the operator tries again.
#[test]
fn the_end_of_the_last_session() {
    type Failure = Option<(&'static str, Option<i64>)>;
    let archived = |status, reason, message| condition("Archived", status, reason, message);
    let failed = || archived("False", "CopyFailed", "The Job failed");
    let cases: [(&str, Value, Failure, &str, &str, &str); 10] = [
        (
            "saved",
            archived("True", "Archived", ""),
            None,
            "h",
            "saved",
            "",
        ),
        (
            "moving",
            archived("False", "Copying", "The Job is moving it"),
            None,
            "",
            "saving",
            "",
        ),
        (
            "needs a person",
            failed(),
            Some(("archive", None)),
            "",
            "failed",
            "The archive is full",
        ),
        (
            "tries again later",
            failed(),
            Some(("archive", Some(20))),
            "",
            "saving",
            "Trying again at 19:35. The archive is full",
        ),
        (
            "is late",
            failed(),
            Some(("archive", Some(-1))),
            "",
            "saving",
            "Was due to try again at 19:14. The archive is full",
        ),
        (
            "has no Job yet",
            archived("False", "ContainerWaiting", "The share can't be mounted"),
            None,
            "",
            "saving",
            "The share can't be mounted",
        ),
        (
            "has no outbox",
            archived("False", "OutboxMissing", "The outbox claim doesn't exist"),
            None,
            "",
            "failed",
            "The outbox claim doesn't exist",
        ),
        (
            "only leaves files",
            failed(),
            Some(("discard", Some(1))),
            "",
            "saving",
            "",
        ),
        (
            "gets new markers",
            archived("False", "MarkersChanged", "The Job is writing"),
            None,
            "h",
            "saved",
            "",
        ),
        (
            "lost its markers",
            failed(),
            Some(("archive", None)),
            "h",
            "saved",
            "",
        ),
    ];
    for (what, conditions, failure, markers, state, message) in cases {
        let session = session(|session| {
            session["spec"]["armed"] = json!(false);
            session["status"]["endedAt"] = json!(START);
            session["status"]["conditions"] = conditions;
            session["status"]["archive"] = json!({"directory": "d", "markers": markers});
            if let Some((command, minutes)) = failure {
                session["status"]["archive"]["failure"] = json!({
                    "command": command, "reason": "CopyFailed", "message": "The archive is full",
                });
                if let Some(minutes) = minutes {
                    let again = jiff::Timestamp::from(start() + Span::minutes(minutes));
                    session["status"]["archive"]["failure"]["retryAt"] = json!(again.to_string());
                }
            }
        });
        let last = serde_json::to_value(last_of(&session, start())).unwrap();
        assert_eq!(parts(last), (state.into(), message.into()), "{what}");
    }
}

/// The colors of the whole room: the screen is loud about a mute that costs the recording, and
/// about a space bar that does nothing.
#[test]
fn the_faults_of_the_whole_room() {
    let muted: Change = |session| waits(session, "SourceMuted", "The Source is muted");
    let cases: [FaultCase; 5] = [
        ("nothing", Some((|_| {}, saves())), false, (false, false)),
        ("muted", Some((muted, saves())), false, (true, false)),
        (
            "muted, and saves nothing",
            Some((muted, stalls())),
            false,
            (false, false),
        ),
        ("no keyboard", Some((|_| {}, saves())), true, (false, true)),
        ("no keyboard, and no session", None, true, (false, true)),
    ];
    for (what, running, keyboard_lost, want) in cases {
        let now = start() + Span::minutes(60);
        let recorder =
            json!({"metadata": {"name": "practice"}, "spec": {"studio": "practice-room"}});
        let (change, state) = running.unzip();
        let sight = Sight {
            recorder: Some(serde_json::from_value(recorder).unwrap()),
            shown: change.map(session),
            ..Sight::default()
        };
        let heard = Hearing {
            state: state.flatten(),
            state_at: now,
            ..Hearing::default()
        };
        let moment = Moment {
            now,
            reachable: true,
            since: start(),
            keyboard_lost,
            complaint: "Something else".into(),
            ..Moment::default()
        };
        let line = draw(&sight, &heard, &moment);
        assert_eq!((line.muted, line.no_keyboard), want, "{what}");
    }
}
