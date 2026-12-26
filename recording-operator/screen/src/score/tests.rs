use super::*;
use serde_json::{Value, json};

fn line(channels: Value) -> Line {
    serde_json::from_value(json!({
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
    score.hear(&music, 1.);
    assert!(!score.active());

    music.instruments[0].channels[0]
        .notes
        .push((60, 80, 1100., None));
    score.hear(&music, 1.2);
    assert!(score.active());
    assert!(!score.no_sound("keys", 3.09));
    assert!(score.no_sound("keys", 3.11));
    music.tracks.push(crate::contract::Track {
        name: "right".into(),
        peak: Some(-59.),
        ..Default::default()
    });
    score.hear(&music, 3.2);
    assert!(!score.no_sound("keys", 6.));
}

#[test]
fn the_pedal_holds_a_note_whose_key_is_up() {
    let mut score = Score::default();
    let mut music =
        line(json!([{"channel":1,"controllers":{"64":127},"notes":[[60,100,900,null]]}]));
    score.hear(&music, 1.);
    let tail = |score: &Score, now: f64| {
        let voice = voice(score, 1);
        voice.tail(&voice.notes[0], now)
    };
    assert_eq!(tail(&score, 1.), None);
    music.instruments[0].channels[0].notes[0].3 = Some(1250.);
    score.hear(&music, 1.5);
    assert_eq!(tail(&score, 1.5), Some(1.5));
    music.instruments[0].channels[0].notes.clear();
    score.hear(&music, 20.);
    assert_eq!(tail(&score, 20.), Some(20.), "the pedal still holds it");
    music.instruments[0].channels[0].controllers.insert(64, 0);
    score.hear(&music, 21.);
    assert_eq!(tail(&score, 22.), Some(21.));
    score.hear(&music, 21. + KEPT + 1.);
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
    score.hear(&music, 0.75);
    score.hear(&music, 0.8);
    let notes = &voice(&score, 1).notes;
    assert_eq!((notes.len(), notes[0].end), (1, Some(0.7)));
}

#[test]
fn a_key_held_in_sound_check_stops_warning_when_the_recording_has_sound() {
    let mut score = Score::default();
    let mut music = line(json!([{"channel":1,"notes":[[65,100,0,null]]}]));
    score.hear(&music, 2.);
    assert!(score.no_sound("keys", 2.));
    music.tracks.push(crate::contract::Track {
        name: "left".into(),
        peak: Some(-22.),
        ..Default::default()
    });
    score.hear(&music, 3.);
    assert!(!score.no_sound("keys", 3.));
}

#[test]
fn an_absent_instrument_cannot_leave_a_key_down() {
    let mut score = Score::default();
    let music = line(json!([{"channel":1,"notes":[[61,120,0,null]]}]));
    score.hear(&music, 1.);
    score.hear(&Line::default(), 1.2);
    assert!(!score.no_sound("keys", 4.));
    assert_eq!(voice(&score, 1).notes[0].end, Some(1.));
}

#[test]
fn an_unplugged_keyboard_cannot_repeat_a_stale_chord() {
    let mut score = Score::default();
    let mut music = line(json!([{"channel":1,"notes":[[61,120,0,null]]}]));
    score.hear(&music, 1.);
    music.instruments[0].connected = Some(false);
    score.hear(&music, 1.2);
    assert!(!score.active());
    assert!(!score.no_sound("keys", 4.));
}
