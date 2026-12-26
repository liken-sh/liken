use super::detail::curve;
use super::*;
use serde_json::{Value, json};

fn line(channels: Value) -> Line {
    serde_json::from_value(json!({
        "instruments": [{"name": "keys", "saving": true, "tracks": ["left","right"], "channels": channels}]
    }))
    .unwrap()
}

#[test]
fn only_a_note_brings_a_staff_and_its_lanes() {
    let mut score = Score::default();
    let mut music = line(json!([{"channel":2, "controllers":{"1":42,"64":127}}]));
    score.hear(&music, 1., None);
    assert!(!score.active());
    assert!(score.parts("keys").is_empty());

    music.instruments[0].channels[0]
        .notes
        .push((60, 80, 1100., None));
    score.hear(&music, 1.2, None);
    let part = &score.parts("keys")[0];
    assert_eq!(part.range(), 12.);
    assert!(part.pedal && part.wheel);
    assert!(score.active());
    assert!(!score.no_sound("keys", 3.09));
    assert!(score.no_sound("keys", 3.11));
    music.tracks.push(crate::contract::Track {
        name: "right".into(),
        peak: Some(-59.),
        ..Default::default()
    });
    score.hear(&music, 3.2, None);
    assert!(!score.no_sound("keys", 6.));
}

#[test]
fn the_pedal_extends_the_line_but_not_the_key_time() {
    let mut score = Score::default();
    let mut music =
        line(json!([{"channel":1,"controllers":{"64":127},"notes":[[60,100,900,null]]}]));
    score.hear(&music, 1., Some(1.));
    score.hear(&music, 1.125, Some(1.));
    music.instruments[0].channels[0].notes[0].3 = Some(1250.);
    score.hear(&music, 1.5, Some(1.));
    let part = &score.parts("keys")[0];
    assert_eq!(part.notes.len(), 1);
    assert_eq!(part.tail(1.25, 1.5), Some(1.5));
    assert_eq!(part.cells(110.)[0][60], 0.25);
    music.instruments[0].channels[0].notes.clear();
    music.instruments[0].channels[0].controllers.insert(64, 0);
    score.hear(&music, 1.75, Some(1.));
    assert_eq!(score.parts("keys")[0].tail(1.25, 2.), Some(1.75));
    assert!(!score.active());
}

#[test]
fn an_overview_fills_missing_seconds_and_keeps_the_detail_of_a_short_session() {
    let mut score = Score::default();
    let music = line(json!([{"channel":10,"notes":[[36,127,1000,1100]]}]));
    score.hear(&music, 1.2, Some(1.));
    let past: Vec<overview::Instrument> = serde_json::from_value(json!([
        {"name":"keys","channels":[
          {"channel":1,"seconds":[[301,[[0,500],[127,200]]]]},
          {"channel":10,"seconds":[[0,[[36,100]]]]}
        ]}
    ]))
    .unwrap();
    score.merge(&past);
    score.merge(&past);
    let parts = score.parts("keys");
    assert_eq!(parts[0].channel, 1);
    assert_eq!(parts[0].range(), 138.);
    assert_eq!(parts[0].cells(550.)[60][0], 0.1);
    assert!(parts[1].drums);
    let cells = parts[1].cells(55.);
    assert!((cells[0][36] - 0.2).abs() < 0.001);
    assert_eq!(cells[1][36], 0.);
}

#[test]
fn a_disconnected_keyboard_does_not_leave_a_held_note() {
    let mut score = Score::default();
    let music = line(json!([{"channel":1,"notes":[[61,120,0,null]]}]));
    score.hear(&music, 1., None);
    score.hear(&line(json!([])), 1.2, None);
    assert!(!score.no_sound("keys", 4.));
    score.hear(&line(json!([])), 100., None);
    let part = &score.parts("keys")[0];
    assert_eq!(part.range(), 6.);
    assert!(part.notes.is_empty());
}

#[test]
fn bend_interpolates_across_a_note_boundary_but_not_a_long_pause() {
    let events = [(0., 0.), (0.05, 2.), (1., 0.)];
    let mut trace = Vec::new();
    curve(&events, 0.025, 1.5, 0.1, |t, v| trace.push((t, v)));
    assert_eq!(
        trace,
        [(0.025, 1.), (0.05, 2.), (1., 2.), (1., 0.), (1.5, 0.)]
    );
}

#[test]
fn old_seconds_expire_without_shrinking_the_range() {
    let mut score = Score::default();
    let mut music = line(json!([{"channel":1,"notes":[[48,100,0,500]]}]));
    score.hear(&music, 1., Some(0.));
    music.session = Some(crate::contract::Session {
        seconds: 43202.,
        ..Default::default()
    });
    music.instruments[0].channels[0].notes = vec![(60, 100, 43201000., None)];
    score.hear(&music, 43202., Some(0.));
    score.merge(&[overview::Instrument {
        name: "keys".into(),
        channels: vec![overview::Channel {
            channel: 1,
            seconds: vec![(0, vec![(48, 500.)].into())].into(),
        }],
    }]);
    let voice = &score.parts("keys")[0];
    assert_eq!(voice.range(), 24.);
    let cells = voice.cells(55000.);
    assert_eq!(cells[0][48], 0.);
    assert_eq!(cells[86][60], 1. / 500.);
}

#[test]
fn an_idle_part_can_change_its_patch_before_the_next_note() {
    let mut score = Score::default();
    let mut music = line(json!([]));
    music.instruments[0].parts.push(crate::contract::Part {
        channel: 4,
        patch: "Grand".into(),
        ..Default::default()
    });
    score.hear(&music, 1., None);
    music.instruments[0].parts[0].patch = "Harp".into();
    music.instruments[0].channels.push(Channel {
        channel: 4,
        notes: vec![(64, 127, 1500., None)],
        ..Default::default()
    });
    score.hear(&music, 2., None);
    score.hear(&music, 3., None);
    assert_eq!(
        score.parts("keys")[0].changes,
        [(2., "Harp".to_owned(), false)]
    );
}

#[test]
fn a_repeated_line_does_not_move_the_release() {
    let mut score = Score::default();
    let music = line(json!([{"channel":1,"notes":[[65,100,200,700]]}]));
    score.hear(&music, 0.75, Some(0.));
    score.hear(&music, 0.8, Some(0.));
    assert_eq!(score.parts("keys")[0].cells(110.)[0][65], 0.5);
}

#[test]
fn a_key_held_in_sound_check_stops_warning_when_the_recording_has_sound() {
    let mut score = Score::default();
    let mut music = line(json!([{"channel":1,"notes":[[65,100,0,null]]}]));
    score.hear(&music, 2., None);
    assert!(score.no_sound("keys", 2.));
    music.tracks.push(crate::contract::Track {
        name: "left".into(),
        peak: Some(-22.),
        ..Default::default()
    });
    score.hear(&music, 3., Some(2.5));
    assert!(!score.no_sound("keys", 3.));
    assert_eq!(score.parts("keys")[0].cells(110.)[0][65], 0.5);
}

#[test]
fn an_absent_instrument_cannot_leave_a_key_down() {
    let mut score = Score::default();
    let music = line(json!([{"channel":1,"notes":[[61,120,0,null]]}]));
    score.hear(&music, 1., Some(0.));
    score.hear(&Line::default(), 1.2, Some(0.));
    assert!(!score.no_sound("keys", 4.));
    assert_eq!(score.parts("keys")[0].notes[0].end, Some(1.));
}

#[test]
fn an_unplugged_keyboard_cannot_repeat_a_stale_chord() {
    let mut score = Score::default();
    let mut music = line(json!([{"channel":1,"notes":[[61,120,0,null]]}]));
    score.hear(&music, 1., Some(0.));
    music.instruments[0].connected = Some(false);
    score.hear(&music, 1.2, Some(0.));
    assert!(!score.active());
    assert!(!score.no_sound("keys", 4.));
}

#[test]
fn a_long_session_groups_whole_minutes_without_losing_chords() {
    let mut p = Voice::default();
    p.saved.add(60, 600., 660.);
    p.saved.add(72, 620., 650.);
    let cells = p.cells(13200.);
    assert!((cells[5][60] - 0.50).abs() < 1e-6);
    assert!((cells[5][72] - 0.25).abs() < 1e-6);
}

#[test]
fn listener_notes_without_a_saving_flag_stay_out_of_the_session() {
    use crate::{stream::Heard, studio::Studio};
    let mut studio = Studio::default();
    let line = json!({
        "state":"recording","now":7500,"session":{"name":"a","seconds":7.5},"live":true,
        "instruments":[{"name":"keys","connected":true,
            "channels":[{"channel":1,"notes":[[60,96,7100,7300]]}]}]
    });
    studio.hear(&Heard::Line(line.to_string()), 7.5);
    let overview = serde_json::from_str(r#"{"session":"a","instruments":[]}"#).unwrap();
    studio.hear(&Heard::Overview(Box::new(overview)), 7.6);
    let part = &studio.history.score.parts("keys")[0];
    assert_eq!(part.notes.len(), 1);
    assert_eq!(part.cells(110.)[7][60], 0.);
}

#[test]
fn a_held_key_counts_only_the_intervals_its_instrument_saves() {
    let mut score = Score::default();
    let mut music = line(json!([{"channel":1,"notes":[[60,100,500,null]]}]));
    score.hear(&music, 1., Some(0.));
    music.instruments[0].saving = false;
    score.hear(&music, 2., Some(0.));
    music.instruments[0].saving = true;
    music.instruments[0].channels[0].notes[0].3 = Some(2500.);
    score.hear(&music, 2.5, Some(0.));
    let cells = score.parts("keys")[0].cells(110.);
    assert_eq!([cells[0][60], cells[1][60], cells[2][60]], [0.5, 0., 0.5]);
}

#[test]
fn a_late_first_note_cannot_fill_time_when_the_instrument_was_not_saved() {
    let mut score = Score::default();
    let mut live = line(json!([]));
    live.instruments[0].saving = false;
    score.hear(&live, 2., Some(0.));
    let saved = line(json!([{"channel":1,"notes":[[60,100,1500,2500]]}]));
    score.hear(&saved, 2.5, Some(0.));
    let cells = score.parts("keys")[0].cells(110.);
    assert_eq!([cells[1][60], cells[2][60]], [0., 0.5]);
}
