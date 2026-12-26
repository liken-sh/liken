//! The pitch of a player on the live page: a trumpet melody that ends in a
//! long note, which drifts sharp with a vibrato, and a guitar string that is
//! tuned from 30 cents flat.

use image::RgbImage;
use serde_json::{Value, json};

use crate::Kind::{Amber, Ground, Pale, Red};
use crate::studio::{LAPTOP, RACK, Studio, example};
use crate::{border, melody, song};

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

#[test]
fn a_trumpet_has_its_pitch_on_ready_and_during_a_session() {
    for (name, until, picture, want) in [
        ("flowing-trumpet", 20_000., "flowing-trumpet", Ground),
        (
            "recording-trumpet",
            30_200.,
            "recording-trumpet-melody",
            Red,
        ),
        ("recording-trumpet", 36_000., "recording-trumpet", Red),
    ] {
        let picture = playing(LAPTOP, name, until).draw(picture);
        assert_eq!(border(&picture), (want, want), "{name}");
        assert!(
            light(&picture, 352..560, 400..530) > 1000,
            "{name}: the note"
        );
        assert!(
            light(&picture, 1320..1716, 400..530) > 500,
            "{name}: the trace"
        );
    }
}

/// Green is saved sound and red is a session, so a pitch has neither.
#[test]
fn a_pitch_is_grey_during_a_session() {
    let picture = playing(LAPTOP, "recording-trumpet", 36_000.).draw("grey-pitch");
    for (x, y) in (346..1856).flat_map(|x| (396..526).map(move |y| (x, y))) {
        let [r, g, b] = picture.get_pixel(x, y).0;
        let spread = r.max(g).max(b) - r.min(g).min(b);
        assert!(spread < 20, "{x},{y} is {r},{g},{b}");
    }
}

#[test]
fn a_string_in_tune_has_a_plate_and_a_level_line() {
    let mut looks = Vec::new();
    for (until, name) in [
        (5_500., "guitar-flat"),
        (9_300., "guitar-sharp"),
        (12_400., "guitar-in-tune"),
    ] {
        let picture = playing(LAPTOP, "flowing-guitar", until).draw(name);
        let word = light(&picture, 626..790, 490..560);
        let line = light(&picture, 1750..1856, 400..500);
        looks.push((word > 4000, line > 400));
    }
    assert_eq!(looks, [(false, false), (false, false), (true, true)]);
}

/// The reading dims when its note is over. The trace goes on to the left, and
/// the reading goes before the last of it.
#[test]
fn a_reading_fades_and_leaves() {
    let mut studio = playing(LAPTOP, "flowing-guitar", 12_400.);
    let silent = |now: u32| {
        format!(
            r#"{{"now":{now},"state":"ready","live":true,"tracks":[{{"name":"guitar","number":5,"peak":-81}}],"tuner":{{"state":"listening","reference":440}}}}"#
        )
    };
    let mut note = |now: u32, name: &str| {
        studio.replay(&silent(now), None);
        let picture = studio.draw(name);
        (356..520)
            .flat_map(|x| (330..600).map(move |y| (x, y)))
            .map(|(x, y)| picture.get_pixel(x, y).0[0])
            .max()
    };
    let sounding = note(12_450, "guitar-ends");
    let (over, gone) = (note(14_400, "guitar-over"), note(20_900, "guitar-gone"));
    assert!(
        sounding > over && over > gone,
        "{sounding:?} {over:?} {gone:?}"
    );
}

#[test]
fn other_surfaces_have_the_pitch() {
    for (surface, name) in [
        (RACK, "rack-trumpet"),
        ((800, 1280), "portrait-trumpet"),
        ((3840, 2160), "large-trumpet"),
    ] {
        let picture = playing(surface, "recording-trumpet", 36_000.).draw(name);
        assert_eq!(border(&picture), (Red, Red), "{name}");
    }
}

/// With 18 inputs and 16 parts there is no room for a staff. The note is in
/// the row of the singer, and no row gives anything up.
#[test]
fn a_crowded_page_keeps_every_row() {
    let (lines, overview) = song::example("recording-crowded");
    let picture = |lines: &str, name: &str| {
        let mut studio = Studio::new(LAPTOP);
        studio.replay(lines, overview.as_deref());
        studio.draw(name)
    };
    let sings = r#""pitch":{"note":66,"cents":-14.2},"name":"vocal""#;
    let with = lines.replace(r#""name":"vocal""#, sings);
    let (with, without) = (picture(&with, "crowded-pitch"), picture(&lines, "crowded"));
    let changed: Vec<_> = with
        .enumerate_pixels()
        .filter(|(x, y, pixel)| *pixel != without.get_pixel(*x, *y))
        .map(|(x, y, _)| (x, y))
        .collect();
    assert!(changed.len() > 100);
    let row = |&(x, y): &(u32, u32)| (836..960).contains(&x) && (358..396).contains(&y);
    assert!(changed.iter().all(row));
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
    let above = |picture: &RgbImage| picture.as_raw()[..1920 * 3 * 980].to_vec();
    assert!(above(&starting) == above(&failed));
    assert_eq!(light(&starting, 64..1856, 990..1040), 0);
    assert!(light(&failed, 64..1856, 990..1040) > 500);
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
    assert!(light(&picture, 1500..1716, 400..600) > 500);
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

/// The session starts while the trumpet begins its long C5, and the red line
/// at the start would cross that name.
#[test]
fn the_start_of_a_session_leaves_a_name_legible() {
    let picture = changed("trumpet-session-starts", |line, now| {
        if now < 30_700. {
            line["state"] = json!("ready");
            line.as_object_mut().unwrap().remove("session");
        } else {
            line["session"]["seconds"] = json!((now - 30_700.) / 1000.);
        }
    });
    let red = |y: u32| {
        (1350..1420).any(|x| {
            let [r, g, _] = picture.get_pixel(x, y).0;
            r > 150 && r - g.min(r) > 60
        })
    };
    let (above, name, below) = (300, 404, 440);
    assert!(red(above) && red(below) && !red(name));
}

#[test]
fn a_pitch_is_on_the_page_of_every_state() {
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
    };
    for (picture, want) in [
        (changed("trumpet-starting", starting), (Pale, Pale)),
        (
            changed("trumpet-stopping", state("stopping", 33_500.)),
            (Red, Ground),
        ),
        (
            changed("trumpet-interrupted", state("interrupted", 30_300.)),
            (Amber, Amber),
        ),
        (changed("trumpet-warning", warning), (Red, Red)),
    ] {
        assert_eq!(border(&picture), want);
        assert!(light(&picture, 352..700, 390..530) > 1000, "{want:?}");
    }
}

/// The end of the trace is as dim as the sound below it is grey.
#[test]
fn a_trace_is_dim_where_nothing_was_saved() {
    let stopped = changed("trumpet-stopped", |line, now| {
        if now > 33_500. {
            line["state"] = json!("stopping");
        }
    });
    let brightest = |x: std::ops::Range<u32>| {
        x.flat_map(|x| (420..485).map(move |y| (x, y)))
            .map(|(x, y)| stopped.get_pixel(x, y).0[0])
            .max()
    };
    assert!(brightest(1540..1590) > Some(200));
    assert!(brightest(1610..1700) < Some(150));
}

#[test]
fn three_players_have_three_staffs() {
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
    for rows in [280..370, 430..520, 580..670] {
        assert!(light(&picture, 352..700, rows.clone()) > 500, "{rows:?}");
        assert!(light(&picture, 836..1716, rows.clone()) > 500, "{rows:?}");
    }
}

#[test]
fn a_session_that_is_not_saved_stays_at_the_foot_under_a_pitch() {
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
    assert!(light(&picture, 352..560, 200..700) > 1000);
    assert!(light(&picture, 64..1400, 940..1040) > 1000);
}
