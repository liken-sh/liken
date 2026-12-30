use super::*;
use serde_json::{Value, json};

fn line(channels: Value) -> Line {
    serde_json::from_value(json!({
        "tracks": [{"name": "left", "peak": -90}, {"name": "right", "peak": -90}],
        "instruments": [{"name": "keys", "saving": true, "tracks": ["left","right"], "channels": channels}]
    }))
    .unwrap()
}

fn voice(score: &Score, channel: u8) -> &Voice {
    let mut voices = score.voices("keys");
    voices.find(|voice| voice.channel == channel).unwrap()
}

#[test]
fn a_key_without_sound_is_a_fault_after_two_seconds() {
    let mut score = Score::default();
    let mut music = line(json!([{"channel":2, "controllers":{"1":42,"64":127}}]));
    score.hear(&music, false, 1.);
    assert!(!score.active());

    music.instruments[0].channels[0]
        .notes
        .push((60, 80, 1100., None));
    score.hear(&music, false, 1.2);
    assert!(score.active());
    assert!(!score.no_sound("keys", false, 3.09));
    assert!(score.no_sound("keys", false, 3.11));
    music.tracks.push(crate::contract::Track {
        name: "right".into(),
        peak: Some(-59.),
        ..Default::default()
    });
    score.hear(&music, false, 3.2);
    assert!(!score.no_sound("keys", false, 6.));
}

#[test]
fn the_pedal_holds_a_note_whose_key_is_up() {
    let mut score = Score::default();
    let mut music =
        line(json!([{"channel":1,"controllers":{"64":127},"notes":[[60,100,900,null]]}]));
    score.hear(&music, false, 1.);
    let tail = |score: &Score, now: f64| {
        let voice = voice(score, 1);
        voice.tail(&voice.notes[0], now)
    };
    assert_eq!(tail(&score, 1.), None);
    music.instruments[0].channels[0].notes[0].3 = Some(1250.);
    score.hear(&music, false, 1.5);
    assert_eq!(tail(&score, 1.5), Some(1.5));
    music.instruments[0].channels[0].notes.clear();
    score.hear(&music, false, 20.);
    assert_eq!(tail(&score, 20.), Some(20.), "the pedal still holds it");
    music.instruments[0].channels[0].controllers.insert(64, 0);
    score.hear(&music, false, 21.);
    assert_eq!(tail(&score, 22.), Some(21.));
    score.hear(&music, false, 21. + KEPT + 1.);
    assert!(voice(&score, 1).notes.is_empty());
}

/// A pedal can stay down for an hour, under a book or in a stuck contact.
#[test]
fn a_pedal_that_stays_down_keeps_one_tail_for_each_key() {
    let mut score = Score::default();
    for second in 0..3600 {
        let start = f64::from(second) * 1000.0;
        let key = 60 + second % 12;
        score.hear(
            &line(json!([{"channel":2, "controllers":{"64":127},
                "notes":[[key, 80, start, start + 500.0]]}])),
            false,
            f64::from(second) + 0.6,
        );
    }
    let voice = voice(&score, 2);
    assert!(voice.notes.len() <= 12 + 16, "{}", voice.notes.len());
    let sounds = |key: u8| voice.notes.iter().any(|note| note.key == key);
    assert!((60..72).all(sounds));
}

#[test]
fn the_keys_of_the_session_so_far_come_from_the_overview() {
    let mut score = Score::default();
    let past: Vec<overview::Instrument> = serde_json::from_value(json!([
        {"name":"keys","channels":[
          {"channel":1,"seconds":[[301,[[0,500],[127,200],[60,0]]]]},
          {"channel":10,"seconds":[[0,[[36,100]]]]}
        ]}
    ]))
    .unwrap();
    score.merge(&past);
    assert_eq!(voice(&score, 1).keys, 1 | 1 << 127);
    assert!(voice(&score, 10).drums);
}

#[test]
fn a_repeated_line_keeps_one_note_with_its_release() {
    let mut score = Score::default();
    let music = line(json!([{"channel":1,"notes":[[65,100,200,700]]}]));
    score.hear(&music, false, 0.75);
    score.hear(&music, false, 0.8);
    let notes = &voice(&score, 1).notes;
    assert_eq!((notes.len(), notes[0].end), (1, Some(0.7)));
}

#[test]
fn a_key_held_in_sound_check_stops_warning_when_the_recording_has_sound() {
    let mut score = Score::default();
    let mut music = line(json!([{"channel":1,"notes":[[65,100,0,null]]}]));
    score.hear(&music, false, 0.);
    score.hear(&music, false, 2.);
    assert!(score.no_sound("keys", false, 2.));
    music.tracks.push(crate::contract::Track {
        name: "left".into(),
        peak: Some(-22.),
        ..Default::default()
    });
    score.hear(&music, true, 3.);
    assert!(!score.no_sound("keys", true, 3.));
}

#[test]
fn an_absent_instrument_cannot_leave_a_key_down() {
    let mut score = Score::default();
    let music = line(json!([{"channel":1,"notes":[[61,120,0,null]]}]));
    score.hear(&music, false, 1.);
    score.hear(&Line::default(), false, 1.2);
    assert!(!score.no_sound("keys", false, 4.));
    assert_eq!(voice(&score, 1).notes[0].end, Some(1.));
}

#[test]
fn an_unplugged_keyboard_cannot_repeat_a_stale_chord() {
    let mut score = Score::default();
    let mut music = line(json!([{"channel":1,"notes":[[61,120,0,null]]}]));
    score.hear(&music, false, 1.);
    music.instruments[0].connected = Some(false);
    score.hear(&music, false, 1.2);
    assert!(!score.active());
    assert!(!score.no_sound("keys", false, 4.));
}

/// A key that was down from second 1 to 4 without any sound.
fn silent_key(session: bool) -> Score {
    let mut score = Score::default();
    for (now, end) in [(1., None), (2.5, None), (4., Some(4000.))] {
        let music = line(json!([{"channel":1,"notes":[[60,100,1000,end]]}]));
        score.hear(&music, session, now);
    }
    score
}

#[test]
fn a_key_without_sound_warns_for_the_session_and_ten_seconds_without_one() {
    for (session, now, want) in [
        (false, 13.9, true),
        (false, 14.1, false),
        (true, 14.1, true),
        (true, 600., true),
    ] {
        let mut score = silent_key(session);
        assert!(score.no_sound("keys", session, 4.));
        score.hear(&line(json!([])), session, now);
        let got = score.no_sound("keys", session, now);
        assert_eq!(got, want, "session {session} at {now}");
    }
}

#[test]
fn a_session_does_not_warn_of_a_key_long_before_it() {
    let mut score = silent_key(false);
    score.hear(&line(json!([])), false, 60.);
    score.hear(&line(json!([])), true, 61.);
    assert!(!score.no_sound("keys", true, 61.));
}

/// With `live.notes` and without `live.levels`, the notes come alone.
#[test]
fn an_instrument_whose_sound_nobody_measures_is_not_judged() {
    let mut score = Score::default();
    let mut music = line(json!([{"channel":1,"notes":[[60,100,1000,null]]}]));
    music.tracks.iter_mut().for_each(|track| track.peak = None);
    score.hear(&music, false, 1.);
    score.hear(&music, false, 5.);
    assert!(!score.no_sound("keys", false, 9.));
    // The key can have sounded before the levels came.
    music.tracks[1].peak = Some(f64::NEG_INFINITY);
    score.hear(&music, false, 10.);
    assert!(!score.no_sound("keys", false, 11.9));
    assert!(score.no_sound("keys", false, 12.1));
}

/// The keyboard is unplugged, and the drums play on. The bass that holds a note isn't
/// somebody who gets no sound from the keys.
#[test]
fn a_sequencer_plays_without_the_keyboard() {
    let mut score = Score::default();
    let mut music = line(json!([]));
    music.instruments[0].connected = Some(false);
    let plays = json!([
        {"name": "drums", "drums": true, "plays": {"channel": 9, "notes": [[36, 96, 900, 940]]}},
        {"name": "bass", "plays": {"channel": 2, "notes": [[40, 84, 900, null]]}},
    ]);
    music.sequencers = serde_json::from_value(plays).unwrap();
    score.hear(&music, false, 1.);
    score.hear(&music, false, 5.);
    assert!(score.active());
    assert!(!score.no_sound("keys", false, 5.));
    assert_eq!(score.voices("keys").count(), 0);
    let ends = |score: &Score, name| score.sequencer(name).unwrap().notes[0].end;
    assert!(score.sequencer("drums").unwrap().drums);
    assert_eq!(ends(&score, "bass"), None);
    // Nobody listens any more.
    music.sequencers.clear();
    score.hear(&music, false, 6.);
    assert_eq!(ends(&score, "bass"), Some(5.));
    assert!(!score.active());
}
