//! The tuner: a trumpet melody that ends in a long note, which drifts sharp
//! with a vibrato, and a guitar string that is tuned from 30 cents flat.

use image::RgbImage;
use serde_json::{Value, json};

use crate::Kind::{Amber, Red};
use crate::studio::{LAPTOP, RACK, Studio, example};
use crate::{Edge, edge, melody, song};

/// A studio that heard an example until this millisecond of its clock.
fn playing(surface: (u32, u32), name: &str, until: f64) -> Studio {
    let (lines, overview) = song::example(name);
    let mut studio = Studio::new(surface);
    let stream = melody::until(&melody::play(name, &lines), until);
    studio.replay(&stream, overview.as_deref());
    studio
}

/// How many pixels of this part are lighter than half of all greys.
fn light(picture: &RgbImage, x: std::ops::Range<u32>, y: std::ops::Range<u32>) -> usize {
    x.flat_map(|x| y.clone().map(move |y| (x, y)))
        .filter(|(x, y)| picture.get_pixel(*x, *y).0[0] > 128)
        .count()
}

/// The box around the letter, and the trace of the last two seconds.
const BOX: (std::ops::Range<u32>, std::ops::Range<u32>) = (46..262, 195..407);
const TRACE: (std::ops::Range<u32>, std::ops::Range<u32>) = (1660..1860, 160..440);

#[test]
fn a_trumpet_has_its_pitch_on_ready_and_during_a_session() {
    for (name, until, picture, want) in [
        ("flowing-trumpet", 20_000., "flowing-trumpet", Edge::None),
        (
            "recording-trumpet",
            30_200.,
            "recording-trumpet-melody",
            Edge::Closed(Red),
        ),
        (
            "recording-trumpet",
            36_000.,
            "recording-trumpet",
            Edge::Closed(Red),
        ),
    ] {
        let picture = playing(LAPTOP, name, until).draw(picture);
        assert_eq!(edge(&picture), want, "{name}");
        assert!(light(&picture, BOX.0, BOX.1) > 1000, "{name}: the note");
        assert!(light(&picture, TRACE.0, TRACE.1) > 500, "{name}: the trace");
    }
}

/// Green is saved sound and red is a session, so a pitch has neither.
#[test]
fn a_pitch_is_grey_during_a_session() {
    let picture = playing(LAPTOP, "recording-trumpet", 36_000.).draw("grey-pitch");
    for (x, y) in (30..1890).flat_map(|x| (100..445).map(move |y| (x, y))) {
        let [r, g, b] = picture.get_pixel(x, y).0;
        let spread = r.max(g).max(b) - r.min(g).min(b);
        assert!(spread < 20, "{x},{y} is {r},{g},{b}");
    }
}

/// The box fills from the floor for a flat note and from the ceiling for a
/// sharp one. The points are at its left edge, near the top and the bottom.
#[test]
fn the_box_fills_from_below_and_from_above_and_turns_solid() {
    let look = |example: &str, until: f64, name: &str, top: u32| {
        let picture = playing(LAPTOP, example, until).draw(name);
        [top, 395].map(|y| picture.get_pixel(51, y).0[0])
    };
    // The letter of the trumpet is smaller, because others play as well.
    let flat = look("flowing-guitar", 5_500., "guitar-flat", 202);
    let sharp = look("recording-trumpet", 36_000., "trumpet-sharp", 282);
    let tuned = look("flowing-guitar", 12_400., "guitar-in-tune", 202);

    assert!(flat[0] < 40 && flat[1] > 60, "{flat:?}");
    assert!(sharp[0] > 60 && sharp[1] < 40, "{sharp:?}");
    assert!(tuned[0] > 200 && tuned[1] > 200, "{tuned:?}");
}

/// The reading dims when its note is over, and leaves before the trace does.
#[test]
fn a_reading_fades_and_leaves() {
    let mut studio = playing(LAPTOP, "flowing-guitar", 12_400.);
    let silent = |now: u32| {
        format!(
            r#"{{"now":{now},"state":"ready","live":true,"tracks":[{{"name":"guitar","number":5,"peak":-81}}],"tuner":{{"state":"listening","reference":440}}}}"#
        )
    };
    let mut look = |now: Option<u32>, name: &str| {
        now.into_iter()
            .for_each(|now| studio.replay(&silent(now), None));
        let picture = studio.draw(name);
        let brightest = (BOX.0)
            .flat_map(|x| (BOX.1).map(move |y| (x, y)))
            .map(|(x, y)| picture.get_pixel(x, y).0[0])
            .max();
        (brightest, light(&picture, 420..476, 120..150) > 100)
    };
    let sounding = look(None, "guitar-ends");
    let (over, gone) = (
        look(Some(14_400), "guitar-over"),
        look(Some(15_600), "guitar-gone"),
    );
    assert!(sounding.0 > over.0 && over.0 > gone.0);
    assert_eq!([sounding.1, over.1, gone.1], [false, true, false], "last");
}

#[test]
fn other_surfaces_have_the_pitch() {
    for (surface, name) in [
        (RACK, "rack-trumpet"),
        ((800, 1280), "portrait-trumpet"),
        ((3840, 2160), "large-trumpet"),
    ] {
        let picture = playing(surface, "recording-trumpet", 36_000.).draw(name);
        assert_eq!(edge(&picture), Edge::Closed(Red), "{name}");
    }
}

/// The tuner has its place whether or not there is a pitch, so no other part
/// of the page changes with it.
#[test]
fn a_pitch_moves_nothing_else() {
    for (example, tuner) in [("recording-crowded", 104..284), ("recording-rig", 104..450)] {
        let (lines, overview) = song::example(example);
        let picture = |lines: &str, name: &str| {
            let mut studio = Studio::new(LAPTOP);
            studio.replay(lines, overview.as_deref());
            studio.draw(name)
        };
        let sings = r#""pitch":{"note":66,"cents":-14.2},"name":"vocal""#;
        let with = lines.replace(r#""name":"vocal""#, sings);
        let (with, without) = (
            picture(&with, &format!("{example}-pitch")),
            picture(&lines, example),
        );
        let changed: Vec<_> = with
            .enumerate_pixels()
            .filter(|(x, y, pixel)| *pixel != without.get_pixel(*x, *y))
            .map(|(x, y, _)| (x, y))
            .collect();
        assert!(changed.len() > 10_000, "{example}");
        let moved = changed.iter().find(|(_, y)| !tuner.contains(y));
        assert_eq!(moved, None, "{example}");
    }
}

#[test]
fn a_tuner_that_cannot_listen_has_one_quiet_line() {
    let picture = |name: &str| {
        let mut studio = Studio::new(LAPTOP);
        studio.hear_until(&example(name), 1);
        studio.draw(name)
    };
    let (starting, failed) = (
        picture("ready-tuner-starting"),
        picture("ready-tuner-failed"),
    );
    let heading = |picture: &RgbImage| picture.as_raw()[..1920 * 3 * 150].to_vec();
    assert!(heading(&starting) == heading(&failed));
    assert_eq!(light(&starting, 60..1856, 980..1060), 0);
    assert!(light(&failed, 60..1856, 980..1060) > 500);
}

#[test]
fn a_page_without_a_level_leaves_the_table_for_a_pitch() {
    let mut studio = Studio::new(LAPTOP);
    let lines: Vec<String> = (0..60)
        .map(|line| {
            format!(
                r#"{{"now":{},"state":"ready","tracks":[{{"name":"kick","number":1}},{{"name":"violin","number":2,"pitch":{{"note":76,"cents":-6.2}}}}],"tuner":{{"state":"listening","reference":442.5}}}}"#,
                1000 + line * 50
            )
        })
        .collect();
    studio.replay(&lines.join("\n"), None);
    let picture = studio.draw("violin-without-levels");
    assert!(light(&picture, TRACE.0, TRACE.1) > 500);
}

/// The trumpet of `recording-trumpet` at 35 s, after a change to each line.
fn changed(name: &str, change: impl Fn(&mut Value, f64)) -> RgbImage {
    let (lines, overview) = song::example("recording-trumpet");
    let stream = melody::until(&melody::play("recording-trumpet", &lines), 35_000.);
    let stream: Vec<String> = stream
        .lines()
        .map(|line| {
            let mut line: Value = serde_json::from_str(line).unwrap();
            let now = line["now"].as_f64().unwrap();
            change(&mut line, now);
            line.to_string()
        })
        .collect();
    let mut studio = Studio::new(LAPTOP);
    studio.replay(&stream.join("\n"), overview.as_deref());
    studio.draw(name)
}

#[test]
fn the_tuner_has_its_place_in_every_state() {
    let state = |state: &'static str, from: f64| {
        move |line: &mut Value, now: f64| {
            if now > from {
                line["state"] = json!(state);
                line["session"]["seconds"] = json!((from - 22_000.) / 1000. + 2518.);
            }
        }
    };
    let starting = |line: &mut Value, _: f64| {
        line["state"] = json!("starting");
        line["session"] = json!({"name": "evening", "seconds": 0});
    };
    let warning = |line: &mut Value, _: f64| {
        line["message"] = json!("The disk has room for 20 more minutes of this session");
        line["session"]["free_seconds"] = json!(1230);
    };
    for (picture, want) in [
        (changed("trumpet-starting", starting), Edge::None),
        (
            changed("trumpet-stopping", state("stopping", 33_500.)),
            Edge::Dashed(Red),
        ),
        (
            changed("trumpet-interrupted", state("interrupted", 30_300.)),
            Edge::Top(Amber),
        ),
        (changed("trumpet-warning", warning), Edge::Closed(Red)),
    ] {
        assert_eq!(edge(&picture), want);
        assert!(light(&picture, BOX.0, BOX.1) > 1000, "{want:?}");
    }
}

/// Three people play, and the loudest one has the only place.
#[test]
fn three_players_share_one_tuner() {
    let tuned = |line: &mut Value, now: f64| {
        for (track, key, off, late) in [(4, 40, -8., 0.), (2, 64, 6., 700.)] {
            let step = (now + late) / 1700.;
            if step.fract() < 0.88 {
                let slide = 30. * (-step.fract() * 28.).exp();
                let note = key + 2 * (step as u8 % 3);
                line["tracks"][track]["pitch"] = json!({"note": note, "cents": off - slide});
            }
        }
    };
    let picture = changed("three-players", tuned);
    assert!(light(&picture, TRACE.0, TRACE.1) > 500);
    // The letter is smaller in company.
    assert_eq!(light(&picture, 46..262, 195..260), 0);
}

#[test]
fn a_session_that_is_not_saved_stays_on_the_page_of_a_player() {
    let unsaved: Value = serde_json::from_str(&example("ready-both-unsaved")).unwrap();
    let (lines, _) = song::example("flowing-guitar");
    let stream = melody::until(&melody::play("flowing-guitar", &lines), 12_400.);
    let stream: Vec<String> = stream
        .lines()
        .map(|line| {
            let mut line: Value = serde_json::from_str(line).unwrap();
            line["last"] = unsaved["last"].clone();
            line["unsaved"] = unsaved["unsaved"].clone();
            line.to_string()
        })
        .collect();
    let mut studio = Studio::new(LAPTOP);
    studio.replay(&stream.join("\n"), None);
    let picture = studio.draw("guitar-unsaved-session");
    assert!(light(&picture, BOX.0, BOX.1) > 1000);
    assert!(light(&picture, 1000..1640, 16..80) > 5000, "the tile");
    assert!(light(&picture, 60..1400, 690..1060) > 1000, "the sentence");
}
