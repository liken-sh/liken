//! What the types make of single values, as the Go types do.

use jiff::Timestamp;
use recording::{
    Clock, Conditions, MidiClock, Mixer, Object, Recorder, Recording, Song, SourceEntry, Tempo,
    USUAL_TEMPO,
};
use serde_json::{Value, json};

fn recorder(spec: Value) -> Recorder {
    serde_json::from_value(json!({"metadata": {"name": "practice"}, "spec": spec})).unwrap()
}

#[test]
fn a_whole_number_has_no_fraction() {
    let cases = [(100.0, "100"), (92.5, "92.5"), (0.1, "0.1"), (300.0, "300")];
    for (beats_per_minute, want) in cases {
        let tempo = Tempo {
            beats_per_minute,
            ..Tempo::default()
        };
        assert_eq!(
            serde_json::to_string(&tempo).unwrap(),
            format!(r#"{{"beatsPerMinute":{want}}}"#)
        );
    }
}

#[test]
fn a_field_that_is_missing_is_left_out() {
    let clock: Clock = serde_json::from_str("{}").unwrap();
    assert_eq!(clock, Clock::default());
    assert_eq!(serde_json::to_string(&clock).unwrap(), "{}");
}

#[test]
fn a_tempo_takes_what_it_does_not_have() {
    let half = Tempo {
        beats_per_minute: 72.0,
        ..Tempo::default()
    };
    assert_eq!(
        half.or(USUAL_TEMPO),
        Tempo {
            beats_per_minute: 72.0,
            beats: 4,
            unit: 4
        }
    );
    assert_eq!(Tempo::default().or(USUAL_TEMPO), USUAL_TEMPO);
}

#[test]
fn a_clock_needs_a_name_and_a_playback() {
    assert!(recorder(json!({})).spec.sends_clock().is_none());
    assert!(
        recorder(json!({"clock": {"name": "room"}}))
            .spec
            .sends_clock()
            .is_none()
    );
    assert!(
        recorder(json!({"clock": {"playback": "desk", "startAt": "x"}}))
            .spec
            .sends_clock()
            .is_none()
    );
    let both = recorder(json!({"clock": {"name": "room", "playback": "desk"}}));
    assert_eq!(both.spec.sends_clock(), both.spec.clock.as_ref());
}

#[test]
fn a_session_ends_when_somebody_disarms_or_deletes_it() {
    let session = |metadata: Value, spec: Value, status: Value| -> Recording {
        serde_json::from_value(json!({"metadata": metadata, "spec": spec, "status": status}))
            .unwrap()
    };
    let running = session(json!({}), json!({}), json!({}));
    assert!(running.armed() && running.active());
    let disarmed = session(json!({}), json!({"armed": false}), json!({}));
    assert!(!disarmed.armed() && !disarmed.active());
    let deleted = session(
        json!({"deletionTimestamp": "2026-12-31T10:00:00Z"}),
        json!({"armed": true}),
        json!({}),
    );
    assert!(!deleted.armed());
    let over = session(
        json!({}),
        json!({"armed": true}),
        json!({"endedAt": "2026-12-31T10:00:00Z"}),
    );
    assert!(over.armed() && !over.active());
}

#[test]
fn a_change_of_one_take_keeps_the_others_as_they_are() {
    let takes = json!([
        {"id": "t1", "number": 1, "layer": "l1", "inputs": ["bass"], "recording": {"name": "a", "uid": "u", "size": 3}, "from": 0, "at": 0, "mood": "calm"},
        {"id": "t2", "number": 2, "layer": "l1", "inputs": [], "recording": {"name": "a", "uid": "u"}, "from": 9, "frames": 0, "at": -4},
    ]);
    let mut song: Song =
        serde_json::from_value(json!({"metadata": {"name": "a-song"}, "spec": {"takes": takes}}))
            .unwrap();
    song.spec.takes[1].thrown_away = true;
    let mut want = takes;
    want[1]["thrownAway"] = json!(true);
    assert_eq!(serde_json::to_value(&song.spec.takes).unwrap(), want);
}

#[test]
fn a_time_keeps_its_fraction() {
    let text = json!({"metadata": {"name": "x"}, "spec": {"markers": [{"time": "2026-12-31T10:00:00.123456789Z", "label": "verse"}]}});
    let recording: Recording = serde_json::from_value(text).unwrap();
    let at: Timestamp = "2026-12-31T10:00:00.123456789Z".parse().unwrap();
    assert_eq!(recording.spec.markers[0].time, at);
    assert_eq!(
        serde_json::to_value(at).unwrap(),
        "2026-12-31T10:00:00.123456789Z"
    );
}

#[test]
fn a_condition_has_a_name() {
    let mixer: Mixer = serde_json::from_value(json!({"status": {"conditions": [
        {"type": "Ready", "status": "False", "reason": "NoAnswer", "message": "It's off", "lastTransitionTime": "2026-12-31T10:00:00Z"},
        {"type": "Reachable", "status": "True"},
    ]}})).unwrap();
    let conditions = &mixer.status.conditions;
    assert_eq!(
        conditions.named("Ready").map(|ready| ready.reason.as_str()),
        Some("NoAnswer")
    );
    assert!(conditions.named("Reachable").unwrap().is_true() && !conditions[0].is_true());
    assert!(conditions.named("Paired").is_none());
}

#[test]
fn a_kind_has_its_paths() {
    assert_eq!(
        Recorder::path("music", "practice"),
        "/apis/recording.liken.sh/v1alpha1/namespaces/music/recorders/practice"
    );
    assert_eq!(
        Recorder::collection(""),
        "/apis/recording.liken.sh/v1alpha1/recorders"
    );
    assert_eq!(
        Mixer::path("", "desk"),
        "/apis/studio.liken.sh/v1alpha1/mixers/desk"
    );
    assert_eq!(
        MidiClock::collection("music"),
        "/apis/midi.liken.sh/v1alpha1/midiclocks"
    );
    assert_eq!(
        serde_json::from_value::<Mixer>(json!({"metadata": {"name": "desk"}}))
            .unwrap()
            .metadata()
            .name,
        "desk"
    );
}

#[test]
fn an_entry_of_a_studio_has_the_name_of_its_mixer() {
    let entry = |value| serde_json::from_value::<SourceEntry>(value).unwrap();
    assert_eq!(
        entry(json!({"name": "stage-box"})).entry_name(),
        "stage-box"
    );
    assert_eq!(entry(json!({"mixer": "desk"})).entry_name(), "desk");
}
