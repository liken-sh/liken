use recording::{Mixer, Object, Recorder, Recording, Studio};
use serde_json::{Value, json};

use super::{Answer, Press, Presser, see};
use crate::fake_api::Reply;
use crate::requests::NO_ANSWER;
use crate::requests::desk::Desk;
use crate::room::sight::{Objects, Sight};
use crate::time::{Span, Time};

/// The start of the tests is 23:26:40 in New York.
const NAME: &str = "practice-2026-12-22-232640";

/// Has the objects of a room whose mixer is on, and the part of `control` that presses the space
/// bar.
pub(in crate::room) struct Room {
    pub desk: Desk,
    pub presser: Presser,
}

pub(in crate::room) fn room() -> Room {
    let desk = Desk::new();
    desk.api.define::<Recorder>();
    desk.api.define::<Recording>();
    desk.api.define::<Studio>();
    desk.api.define::<Mixer>();
    desk.api.put::<Recorder>(json!({
        "metadata": {"name": "practice", "namespace": "music"},
        "spec": {
            "studio": "practice-room", "timeZone": "America/New_York", "maxDuration": "12h",
            "channels": {"include": ["drums"]}, "outbox": {"claimName": "outbox"},
            "archive": {"claimName": "recordings"},
            "clock": {"name": "practice", "playback": "phones"},
        },
    }));
    desk.api.put::<Studio>(studio());
    let presser = Presser::new(desk.cluster(), "music", "practice", desk.log());
    Room { desk, presser }
}

fn studio() -> Value {
    json!({
        "metadata": {"name": "practice-room", "namespace": "music"},
        "spec": {
            "sources": [{"mixer": "rack", "channels": [
                {"number": 1, "name": "kick"}, {"number": 2, "name": "snare"},
            ]}],
            "groups": [{"name": "drums", "members": ["kick", "snare"]}],
        },
        "status": {
            "sources": [{"name": "rack", "class": "audio-source", "selector": "a", "source": "s", "node": "n"}],
            "conditions": [{"type": "Ready", "status": "True", "reason": "SourcesReady", "message": "",
                "observedGeneration": 1, "lastTransitionTime": "2026-12-22T00:00:00Z"}],
        },
    })
}

/// Returns a session of the room.
pub(in crate::room) fn session(name: &str, is_active: bool) -> Value {
    json!({
        "metadata": {"name": name, "namespace": "music"},
        "spec": {"studio": "practice-room", "armed": is_active, "outbox": {}, "archive": {}},
        "status": {"recorderAddress": "music.recorder:8080"},
    })
}

fn all<T: Object>(desk: &Desk, names: &[&str]) -> Vec<T> {
    let stored = names
        .iter()
        .filter_map(|name| desk.api.get::<T>("music", name));
    stored
        .map(|object| serde_json::from_value(object).unwrap())
        .collect()
}

impl Room {
    /// Returns what a watch shows that has everything.
    fn sight(&self) -> Sight {
        let held = Objects {
            recorders: all(&self.desk, &["practice"]),
            recordings: all(&self.desk, &[NAME, "tuesday"]),
            studios: all(&self.desk, &["practice-room"]),
            studio_kind_missing: false,
        };
        see("music", "practice", &held)
    }

    async fn press(&self, watched: Option<&Sight>, last: &Answer) -> Answer {
        let now = self.desk.clock.now();
        let ended = std::future::pending::<()>();
        self.presser.act(now, watched, last, ended).await
    }

    fn is_armed(&self, name: &str) -> bool {
        let held = self.desk.api.get::<Recording>("music", name).unwrap();
        held["spec"]["armed"] == true
    }
}

fn created(name: &str) -> Answer {
    Answer {
        created: name.into(),
        ..Answer::default()
    }
}

#[tokio::test(start_paused = true)]
async fn a_press_starts_a_session_with_the_settings_of_the_recorder() {
    let room = room();
    let answer = room.press(Some(&room.sight()), &Answer::default()).await;
    assert_eq!(answer, created(NAME));
    let created = &room.desk.api.writes()[0].body;
    let want = json!({
        "apiVersion": "recording.liken.sh/v1alpha1", "kind": "Recording",
        "metadata": {"name": NAME, "namespace": "music"},
        "spec": {
            "studio": "practice-room", "armed": true, "timeZone": "America/New_York",
            "maxDuration": "12h", "channels": {"include": ["drums"]},
            "outbox": {"claimName": "outbox"}, "archive": {"claimName": "recordings"},
            "clock": {"recorder": "practice"},
        },
    });
    assert_eq!(*created, want);
    let asked: Vec<_> = room
        .desk
        .api
        .asked()
        .iter()
        .map(|a| format!("{} {}", a.method, a.path.rsplit('/').next().unwrap()))
        .collect();
    assert_eq!(
        asked,
        [
            "GET recorders",
            "GET recordings",
            "GET studios",
            "POST recordings"
        ]
    );
}

/// The CRD of a Recording has only two fields of the chord finder's settings.
#[test]
fn a_session_has_the_inputs_and_the_model_of_the_chord_finder() {
    let of = |chords: Value| {
        let recorder = json!({"metadata": {"name": "practice"}, "spec": {"chords": chords}});
        let recorder: Recorder = serde_json::from_value(recorder).unwrap();
        let session = serde_json::to_value(super::recording_of(&recorder, NAME)).unwrap();
        session["spec"]["chords"].clone()
    };
    let chords = json!({"inputs": ["vocal"], "model": {"image": "example.org/chords:1"}});
    let mut more = chords.clone();
    more["playback"] = json!("phones");
    assert_eq!(of(chords.clone()), chords);
    assert_eq!(of(more), chords);
    assert_eq!(of(json!({"playback": "phones"})), Value::Null);
}

#[tokio::test(start_paused = true)]
async fn a_press_ends_the_session_on_the_screen_with_one_request() {
    let room = room();
    let uid = room.desk.api.put::<Recording>(session("tuesday", true));
    let uid = uid["metadata"]["uid"].as_str().unwrap().to_owned();
    let answer = room.press(Some(&room.sight()), &Answer::default()).await;
    let want = Answer {
        ended: uid,
        ..Answer::default()
    };
    assert_eq!(answer, want);
    assert!(!room.is_armed("tuesday"));
    assert_eq!(room.desk.api.asked().len(), 1);
}

/// Another Recording can have the name by now, and it goes on.
#[tokio::test(start_paused = true)]
async fn a_press_ends_no_other_session_with_the_same_name() {
    let room = room();
    room.desk.api.put::<Recording>(session("tuesday", true));
    let watched = room.sight();
    room.desk.api.delete::<Recording>("music", "tuesday");
    room.desk.api.put::<Recording>(session("tuesday", true));
    let answer = room.press(Some(&watched), &Answer::default()).await;
    assert_eq!(answer.complaint, NO_ANSWER);
    assert_eq!(answer.ended, "");
    assert!(room.is_armed("tuesday"));
}

/// The watch can be behind although it looks healthy.
#[tokio::test(start_paused = true)]
async fn a_press_starts_nothing_during_a_session_that_the_watch_does_not_show() {
    let room = room();
    let watched = room.sight();
    room.desk.api.put::<Recording>(session("tuesday", true));
    let answer = room.press(Some(&watched), &Answer::default()).await;
    let want = Answer {
        is_unseen: true,
        ..created("tuesday")
    };
    assert_eq!(answer, want);
    assert_eq!(room.desk.writes(), [""; 0]);
}

#[tokio::test(start_paused = true)]
async fn a_press_does_nothing_while_a_session_stops() {
    let room = room();
    room.desk.api.put::<Recording>(session("tuesday", false));
    let watched = room.sight();
    for watched in [Some(&watched), None] {
        let answer = room.press(watched, &Answer::default()).await;
        assert_eq!(answer, Answer::default());
    }
    assert_eq!(room.desk.writes(), [""; 0]);
}

/// The answer of the first press got lost, or the watch never showed its result.
#[tokio::test(start_paused = true)]
async fn a_second_press_wants_what_the_first_one_did() {
    let room = room();
    room.desk.api.answer(|_| Reply::Usual);
    let first = room.press(None, &Answer::default()).await;
    assert_eq!(room.press(None, &first).await, first);
    assert!(room.is_armed(NAME));
    let ended = room.press(None, &Answer::default()).await;
    assert_eq!(room.press(None, &ended).await, ended);
    assert_eq!(room.desk.writes().len(), 2);
}

#[tokio::test(start_paused = true)]
async fn a_press_whose_requests_fail_is_never_sent_again() {
    let quota = || Reply::Refused {
        status: 403,
        reason: "Forbidden",
        message: "exceeded quota".into(),
    };
    let refused =
        format!("That didn't work: the API server refused the Recording {NAME}: exceeded quota");
    for (reply, complaint, name) in [
        (quota(), &*refused, ""),
        (Reply::refused(409), NO_ANSWER, ""),
        (Reply::Lost, NO_ANSWER, NAME),
        (Reply::Never, NO_ANSWER, NAME),
        (Reply::Broken, NO_ANSWER, NAME),
    ] {
        let room = room();
        let given = reply.clone();
        room.desk.api.answer(move |asked| {
            if asked.is_write() {
                given.clone()
            } else {
                Reply::Usual
            }
        });
        let answer = room.press(Some(&room.sight()), &Answer::default()).await;
        let want = Answer {
            complaint: complaint.into(),
            ..created(name)
        };
        assert_eq!(answer, want, "{reply:?}");
        assert!(room.desk.clock.now() - room.desk.clock.began() <= Span::seconds(5));
        tokio::time::sleep(std::time::Duration::from_secs(120)).await;
        assert_eq!(room.desk.writes().len(), 1, "{reply:?}");
    }
}

/// All requests of a press have one limit.
#[tokio::test(start_paused = true)]
async fn a_slow_api_server_gets_no_late_create() {
    let room = room();
    let late = std::time::Duration::from_secs(2);
    room.desk.api.answer(move |_| Reply::Late(late));
    let answer = room.press(None, &Answer::default()).await;
    assert_eq!(answer.complaint, NO_ANSWER);
    assert_eq!(
        room.desk.clock.now() - room.desk.clock.began(),
        Span::seconds(5)
    );
    assert_eq!(room.desk.writes(), [""; 0]);
}

#[tokio::test(start_paused = true)]
async fn a_lost_end_can_have_ended_the_session() {
    let room = room();
    room.desk.api.put::<Recording>(session("tuesday", true));
    let watched = room.sight();
    room.desk.api.answer(|_| Reply::Lost);
    let answer = room.press(Some(&watched), &Answer::default()).await;
    assert_eq!(answer.complaint, NO_ANSWER);
    assert!(answer.asked());
    assert!(answer.is_visible(&all::<Recording>(&room.desk, &["tuesday"])));
}

/// The API server says that it carried out the write before the rest of its answer. The person
/// must not read that nothing happened.
#[tokio::test(start_paused = true)]
async fn half_an_answer_is_a_success() {
    let room = room();
    room.desk.api.put::<Recording>(session("tuesday", true));
    let watched = room.sight();
    room.desk.api.answer(|asked| match asked.is_write() {
        true => Reply::Half,
        false => Reply::Usual,
    });
    let ended = room.press(Some(&watched), &Answer::default()).await;
    assert_eq!((ended.complaint.as_str(), ended.asked()), ("", true));

    room.desk.api.delete::<Recording>("music", "tuesday");
    let began = room.press(None, &Answer::default()).await;
    assert_eq!((began.complaint.as_str(), began.asked()), ("", true));
    assert_eq!(room.desk.writes().len(), 2);
}

#[tokio::test(start_paused = true)]
async fn a_press_that_cannot_start_a_session_creates_nothing() {
    type Act = fn(&Desk);
    let cases: [(Act, &str); 4] = [
        (
            |desk| desk.api.delete::<Studio>("music", "practice-room"),
            "The namespace music has no Studio named practice-room",
        ),
        (
            |desk| desk.api.undefine::<Studio>(),
            "The cluster has no Studio kind. Install studio-operator",
        ),
        (
            |desk| {
                desk.api.edit::<Recorder>("music", "practice", |held| {
                    held["spec"]["timeZone"] = json!("Mars/Olympus")
                })
            },
            "spec.timeZone of the Recorder practice is \"Mars/Olympus\", which isn't an IANA time zone",
        ),
        (
            |desk| {
                desk.api.edit::<Studio>("music", "practice-room", |held| {
                    held["status"]["conditions"][0]["status"] = json!("False");
                    held["status"]["conditions"][0]["reason"] = json!("SourceNotReady");
                })
            },
            "The audio interface of practice-room isn't available. Turn the mixer on and check its USB cable",
        ),
    ];
    for (act, blocked) in cases {
        let room = room();
        let healthy = room.sight();
        act(&room.desk);
        let answer = room.press(Some(&healthy), &Answer::default()).await;
        let want = Answer {
            complaint: format!("Can't record. {blocked}"),
            cant_start: true,
            ..Answer::default()
        };
        assert_eq!(answer, want);
        // The screen says it already.
        let knows = Sight {
            blocked: blocked.into(),
            ..healthy
        };
        let answer = room.press(Some(&knows), &Answer::default()).await;
        assert_eq!(answer, Answer::default());
        assert_eq!(room.desk.writes(), [""; 0]);
    }
}

#[tokio::test(start_paused = true)]
async fn a_press_without_a_recorder_does_nothing() {
    let room = room();
    room.desk.api.delete::<Recorder>("music", "practice");
    assert_eq!(
        room.press(None, &Answer::default()).await,
        Answer::default()
    );
}

#[test]
fn how_long_the_key_waits() {
    let at = Time::from_nanoseconds(0);
    let failed = Answer {
        complaint: NO_ANSWER.into(),
        ..Answer::default()
    };
    let unseen = Answer {
        is_unseen: true,
        ..created("tuesday")
    };
    // The answer, the seconds since the press, whether the key waits, and whether the watch is
    // behind.
    for (answer, seconds, waits, is_lost) in [
        (None, 60, true, false),
        (Some(created(NAME)), 9, true, false),
        (Some(created(NAME)), 10, false, true),
        (Some(failed), 0, false, false),
        (Some(unseen), 0, true, true),
    ] {
        let press = Press { at, answer };
        let now = at + Span::seconds(seconds);
        assert_eq!(
            (press.waits(now), press.is_lost(now)),
            (waits, is_lost),
            "{press:?}"
        );
    }
}
