use std::sync::Arc;

use recording::Song;
use serde_json::{Value, json};

use super::*;
use crate::clock::Going;
use crate::effects::Effect;
use crate::keys::{KeyPress, NAMES};
use crate::pages::Open;
use crate::time::Time;

fn recorder(spec: Value) -> Recorder {
    serde_json::from_value(json!({"spec": spec})).expect("the Recorder parses")
}

fn with(keys: Value) -> Recorder {
    recorder(json!({"screen": {}, "pads": {"port": "keys", "channel": 10, "keys": keys}}))
}

#[test]
fn a_hint_names_its_pads() {
    let usual = || with(json!([]));
    let pad = |note, key, label| json!({"note": note, "key": key, "label": label});
    let cases = [
        (usual(), "space", "pad 5"),
        (usual(), "esc", "pad 1"),
        (usual(), "\\", "pad 2"),
        (usual(), "shift \\", ""),
        (usual(), "← →", ""),
        (usual(), "1 – 4", ""),
        (usual(), "B G V", "B pad 3"),
        (usual(), "[ ]", "] pad 4"),
        (with(json!([pad(40, "space", "")])), "space", "note 40"),
        (
            with(json!([pad(40, "left", "1"), pad(41, "right", "2")])),
            "← →",
            "pads 1, 2",
        ),
        (
            with(json!([pad(40, "left", "A1"), pad(41, "right", "")])),
            "← →",
            "← pad A1, → note 41",
        ),
        (
            with(json!([pad(40, "space", "5"), pad(56, "space", "13")])),
            "space",
            "pad 5 or 13",
        ),
        (
            with(json!([pad(40, "space", "5"), pad(56, "space", "")])),
            "space",
            "pad 5 or note 56",
        ),
        (with(json!([pad(37, "-", "")])), "− =", "− note 37"),
        (recorder(json!({"screen": {}})), "space", ""),
        (recorder(json!({"pads": {}})), "space", ""),
    ];
    for (of, shown, want) in cases {
        let have = pads_beside(Some(&of), shown).unwrap_or_default();
        assert_eq!(have, want, "beside {shown}");
    }
    assert_eq!(pads_beside(None, "space"), None);
}

/// A Recorder whose pads are the usual ones, with these changes to `spec.pads`.
fn usual(changes: &Value) -> Recorder {
    let mut pads = json!({"port": "keys", "channel": 10});
    for (field, value) in changes.as_object().unwrap() {
        pads[field] = value.clone();
    }
    recorder(json!({"screen": {}, "layers": {"playback": "song"}, "pads": pads}))
}

fn song() -> Song {
    let mut song = Song::default();
    song.metadata.name = "harbor".into();
    song.metadata.uid = "s1".into();
    song.spec.sample_rate = 48000;
    song
}

/// Drums play on the clock of the room, and somebody can teach a loop.
fn jam(changes: &Value) -> Facts {
    let drums = json!({
        "metadata": {"name": "drums"},
        "spec": {"clock": "desk", "plays": {"synthesizer": "sound-module", "channel": 10}},
        "status": {
            "conditions": [{"type": "Ready", "status": "True", "reason": "Playing"}],
            "patterns": [{"name": "one-drop"}, {"name": "steppers"}],
            "forms": [{"name": "plain", "number": 1}, {"name": "signpost", "number": 2}],
        },
    });
    let clock = json!({"name": "desk", "beatsPerMinute": 100, "startAt": "2026-12-28T20:01:00Z"});
    let now = Time::from_nanoseconds(1_798_488_100_000_000_000);
    let mut f = Facts {
        now,
        began: now,
        recorder: Some(Arc::new(usual(changes))),
        ..Facts::default()
    };
    f.songs = vec![Arc::new(song())];
    f.clock.ready.status = "True".into();
    f.clock.wanted = Some(serde_json::from_value(clock).unwrap());
    f.clock.sequencers = vec![Arc::new(serde_json::from_value(drums).unwrap())];
    f.clock.conductor.state = Going::Running;
    f
}

/// The same while somebody records the room.
fn recorded() -> Facts {
    let mut f = jam(&json!({}));
    let session =
        json!({"metadata": {"name": "an-evening", "uid": "u1"}, "status": {"state": "Recording"}});
    f.room.shown = Some(Arc::new(serde_json::from_value(session).unwrap()));
    f
}

fn squares(pages: &mut Pages, f: &Facts) -> Vec<String> {
    let pads = pages.draw(f).0.unwrap().pads.unwrap();
    let words = |square: Square| match &*square.does {
        "" => "-".to_owned(),
        does if square.ends => format!("{does}!"),
        does => does.to_owned(),
    };
    let rows = pads.rows.into_iter();
    rows.map(|row| row.into_iter().map(words).collect::<Vec<_>>().join(", "))
        .collect()
}

fn press(pages: &mut Pages, f: &Facts, key: &str, pad: bool) -> Vec<Effect> {
    let (code, _) = NAMES.iter().find(|(_, name)| *name == key).unwrap();
    let press = KeyPress {
        code: *code,
        pad,
        at: f.now,
        page: pages.id(),
        ..KeyPress::default()
    };
    pages.press(f, &press)
}

#[test]
fn each_square_says_what_its_pad_does_now() {
    let band = ["-, next form, tap tempo, next pattern"];
    let mut pages = Pages::default();
    let f = jam(&json!({}));
    let upper = "record, songs, teach loop, stop the drums";
    assert_eq!(squares(&mut pages, &f), [upper, band[0]]);
    let upper = "stop!, -, teach loop, stop the drums";
    assert_eq!(squares(&mut pages, &recorded()), [upper, band[0]]);
}

/// Esc leads back out of everything that a pad opens, and does nothing on the live view.
#[test]
fn the_pad_for_esc_does_only_what_its_square_says() {
    let f = jam(&json!({}));
    let mut pages = Pages::default();
    let before = squares(&mut pages, &f);
    assert!(press(&mut pages, &f, "esc", true).is_empty());
    assert_eq!(squares(&mut pages, &f), before);

    press(&mut pages, &f, "/", false);
    assert!(squares(&mut pages, &f)[1].starts_with("close, "));
    press(&mut pages, &f, "esc", true);
    assert_eq!(squares(&mut pages, &f), before);

    press(&mut pages, &f, "enter", true);
    assert_eq!(pages.open, Open::Songs);
    assert!(squares(&mut pages, &f)[1].starts_with("live view, "));
    press(&mut pages, &f, "esc", true);
    assert_eq!(squares(&mut pages, &f), before);
}

/// A song has its own click, so the clock stops for it. The foot of a page without pads has no
/// room to say that.
#[test]
fn the_squares_of_the_list_say_that_the_drums_stop() {
    let mut f = jam(&json!({}));
    let mut pages = Pages::default();
    press(&mut pages, &f, "enter", true);
    let upper = "record, stop drums, open, stop drums, -, -";
    assert_eq!(squares(&mut pages, &f)[0], upper);
    let foot = pages.draw(&f).0.unwrap().foot;
    assert_eq!((&*foot[0].keys, &*foot[0].does), ("enter", "open"));
    f.clock.conductor.state = Going::Stopped;
    assert_eq!(squares(&mut pages, &f)[0], "record, open, -, -");
}

/// Somebody types a name on the computer keyboard. A hit by accident changes none of it.
#[test]
fn only_the_pad_for_space_works_while_somebody_types_a_name() {
    let f = jam(&json!({}));
    let mut pages = Pages::default();
    press(&mut pages, &f, "enter", false);
    pages.open_field(&f, "s1".into(), "Harbor".into());
    let drawn = squares(&mut pages, &f);
    assert_eq!(drawn[1], "-, -, -, -");
    assert!(drawn[0].ends_with(", -, -, -"), "{drawn:?}");
    for key in ["esc", "enter", "backspace", "b"] {
        let before = pages.draw(&f);
        press(&mut pages, &f, key, true);
        assert_eq!(pages.draw(&f), before, "{key}");
    }
}

/// The bars of a loop are for the computer keyboard. A pad doesn't open one, and only what its
/// square says closes one.
#[test]
fn an_open_bar_of_the_loop_is_on_the_squares() {
    let arrows = json!({"keys": [{"note": 36, "key": "left"}, {"note": 37, "key": "esc"}]});
    let mut f = jam(&arrows);
    let mut pages = Pages::default();
    assert_eq!(squares(&mut pages, &f)[1], "-, -, -, -");
    press(&mut pages, &f, "left", true);
    assert!(pages.chords.is_none());
    press(&mut pages, &f, "left", false);
    assert!(pages.chords.is_some());
    assert_eq!(squares(&mut pages, &f)[1], "bar before, cancel, -, -");
    f.recorder = jam(&json!({})).recorder;
    let lower = "cancel, next form, tap tempo, next pattern";
    assert_eq!(squares(&mut pages, &f)[1], lower);
    press(&mut pages, &f, "esc", true);
    assert!(pages.chords.is_none());
}

/// A song from the phone plays without its guitar, and the drums rest. B is its bass.
fn split_song() -> Facts {
    let mut f = jam(&json!({"keys": [{"note": 40, "key": "b"}, {"note": 41, "key": "g"}]}));
    f.clock.conductor.state = Going::Stopped;
    f.parts = [(48, "bass".to_owned()), (34, "guitar".to_owned())].into();
    let recorder = Arc::make_mut(f.recorder.as_mut().unwrap());
    let play = json!({"backingTrack": "phone", "without": ["guitar"]});
    recorder.spec.play_along = Some(serde_json::from_value(play).unwrap());
    f
}

#[test]
fn a_pad_takes_a_part_of_a_song_out_and_brings_it_back() {
    let mut f = split_song();
    let mut pages = Pages::default();
    let upper = "take bass out, bring guitar back, -, -";
    assert_eq!(squares(&mut pages, &f)[0], upper);
    for (key, name) in [("b", "bass"), ("g", "guitar")] {
        let name = name.to_owned();
        let pressed = press(&mut pages.clone(), &f, key, false);
        assert_eq!(pressed, [Effect::FlipPart { name }]);
        assert_eq!(press(&mut pages, &f, key, true), pressed);
    }
    // No letter is a part while the drums play.
    f.clock.conductor.state = Going::Running;
    assert_eq!(squares(&mut pages, &f)[0], "tap tempo, -, -, -");
}

#[test]
fn the_list_of_keys_names_the_pad_of_a_part() {
    let mut f = split_song();
    f.recorder = jam(&json!({})).recorder;
    let mut pages = Pages::default();
    press(&mut pages, &f, "/", false);
    let help = pages.draw(&f).0.unwrap().help.unwrap();
    let parts = help.into_iter().find(|hint| hint.keys == "B G").unwrap();
    assert_eq!(parts.pad.as_deref(), Some("B pad 3"));
    assert!(!press(&mut pages, &f, "b", true).is_empty());
}

/// The usual rows are the ones of another keyboard than the one with these pads.
#[test]
fn pads_that_are_not_in_the_usual_rows_have_no_picture_without_rows() {
    let pads = |first: i64| {
        let keys = ["space", "enter", "backspace", "j", "esc", "\\", "b", "]"];
        let keys = keys.iter().zip(first..);
        let keys: Vec<_> = keys
            .map(|(key, note)| json!({"note": note, "key": key, "label": (note - first + 1).to_string()}))
            .collect();
        let page = Pages::default().draw(&jam(&json!({"keys": keys}))).0;
        let page = page.unwrap();
        let has_name = |hint: &Hint| hint.keys == "j" && hint.pad.as_deref() == Some("pad 4");
        assert!(page.foot.iter().any(has_name), "from {first}");
        page.pads
    };
    assert!(pads(36).is_some());
    assert_eq!(pads(40), None);
}

#[test]
fn the_picture_has_the_rows_of_the_recorder() {
    let keys = json!([{"note": 1, "key": "space"}, {"note": 2, "key": "s", "label": "B"}, {"note": 9, "key": "j", "label": "C"}]);
    for (rows, drawn, outside) in [
        (
            json!([[2, 1, 3]]),
            Some(vec!["-, record, -"]),
            Some("pad C"),
        ),
        (
            json!([[1], [9]]),
            Some(vec!["record", "stop the drums"]),
            None,
        ),
        (json!([[3, 4]]), None, None),
    ] {
        let f = jam(&json!({"keys": keys, "rows": rows}));
        let mut pages = Pages::default();
        let page = pages.draw(&f).0.unwrap();
        // An older screen needs the pads beside the keys all the same.
        let named = |hint: &&Hint| hint.keys == "j" && hint.pad.as_deref() == Some("pad C");
        assert!(page.foot.iter().any(|hint| named(&hint)), "{rows}");
        let others = page.pads.as_ref().map(|pads| pads.others.clone());
        let other = others
            .unwrap_or_default()
            .into_iter()
            .find(|hint| hint.keys == "j");
        assert_eq!(
            other.and_then(|hint| hint.pad).as_deref(),
            outside,
            "{rows}"
        );
        let squares = page.pads.map(|_| squares(&mut pages, &f));
        assert_eq!(
            squares,
            drawn.map(|rows| rows.into_iter().map(str::to_owned).collect())
        );
    }
}

#[test]
fn no_picture_says_what_pads_do_that_nobody_hears() {
    let mut f = jam(&json!({}));
    f.pads_lost = true;
    let page = Pages::default().draw(&f).0.unwrap();
    assert_eq!(page.pads, None);
    assert!(page.foot.iter().all(|hint| hint.pad.is_none()));
}

/// The keys beside the squares are the ones that no pad has.
#[test]
fn a_key_is_beside_the_squares_or_on_one() {
    let page = Pages::default().draw(&jam(&json!({}))).0.unwrap();
    let others: Vec<_> = page.pads.unwrap().others;
    let keys: Vec<_> = others.iter().map(|hint| &*hint.keys).collect();
    assert_eq!(keys, ["− =", "r", "/"]);
    assert!(others.iter().all(|hint| hint.pad.is_none()));
}
