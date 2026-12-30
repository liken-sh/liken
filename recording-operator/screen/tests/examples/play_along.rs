//! A song whose parts somebody turns off: the line under the row of the
//! backing track, and the wave of what the player hears.

use image::{Rgb, RgbImage};
use serde_json::{Value, json};
use studio_screen::look;

use crate::Kind::Red;
use crate::studio::{LAPTOP, RACK, Studio, example};
use crate::{Edge, NUMBER, edge, pixels};

/// A level that moves like music, from the lowest to the highest.
fn music(now: u32, low: f64, high: f64, speed: f64) -> f64 {
    let t = f64::from(now) / 1000. * speed;
    let beat = (t * 1.9).fract();
    let wave = 1. - beat * 0.8 + 0.2 * (t * 7.3).sin() * (t * 2.1).cos();
    low + (high - low) * wave.clamp(0., 1.)
}

/// A studio that heard this example for a while. A player plays the guitar, and
/// each level that the example has moves.
fn playing(surface: (u32, u32), line: &Value) -> Studio {
    let mut studio = Studio::new(surface);
    let end = line["now"].as_f64().unwrap() as u32;
    for now in (end - 16_000..=end).step_by(50) {
        let mut line = line.clone();
        line["now"] = json!(now);
        if line["session"].is_object() {
            let seconds = line["session"]["seconds"].as_f64().unwrap();
            line["session"]["seconds"] = json!(seconds - f64::from(end - now) / 1000.);
        }
        let moves = |level: &mut Value, speed: f64| {
            if let Some(peak) = level.as_f64().filter(|peak| *peak > -40.) {
                *level = json!(music(now, peak - 25., peak, speed));
            }
        };
        moves(&mut line["tracks"][0]["peak"], 0.8);
        if line["playAlong"]["state"] == json!("direct") {
            for track in line["tracks"].as_array_mut().unwrap() {
                if track["name"].as_str().unwrap().starts_with("phone") {
                    moves(&mut track["peak"], 1.1);
                }
            }
        }
        for side in ["left", "right"] {
            if line["playAlong"]["heard"].is_object() {
                moves(&mut line["playAlong"]["heard"][side], 1.1);
            }
        }
        if let Some(pitch) = line["tracks"][0]["pitch"].as_object_mut() {
            pitch.remove("hertz");
            let t = f64::from(end - now) / 1000.;
            line["tracks"][0]["pitch"]["cents"] = json!(-2. + 3. * (t * 5.).sin());
        }
        studio.replay(&line.to_string(), None);
    }
    studio
}

pub fn read(name: &str) -> Value {
    serde_json::from_str(&example(name)).unwrap()
}

const STATES: [&str; 7] = [
    "ready-play-along",
    "ready-play-along-loading",
    "ready-play-along-silent",
    "ready-play-along-starting",
    "ready-play-along-late",
    "ready-play-along-failed",
    "recording-play-along",
];

/// The first and the last line that has ink in the column of the names.
fn names(picture: &RgbImage) -> Vec<(u32, u32)> {
    let ground = i32::from(picture.get_pixel(50, 440).0[1]);
    let ink = |y: u32| (58..90).any(|x| i32::from(picture.get_pixel(x, y).0[1]) - ground > 40);
    let mut names: Vec<(u32, u32)> = Vec::new();
    for y in (452..970).filter(|y| ink(*y)) {
        match names.last_mut() {
            Some((_, last)) if *last + 1 == y => *last = y,
            _ => names.push((y, y)),
        }
    }
    names
}

pub type Area = [u32; 4];

fn area(picture: &RgbImage, [x, y, width, height]: Area) -> RgbImage {
    image::imageops::crop_imm(picture, x, y, width, height).to_image()
}

/// The page above and below the row of the phone and its line.
const ABOVE: Area = [0, 0, 1920, 725];
const BELOW: Area = [0, 830, 1920, 250];
/// The row of the phone, and the line under it.
const ROW: Area = [46, 727, 1814, 43];
const LINE: Area = [46, 773, 1814, 44];

/// How many pixels of this place have this color.
pub fn colored(picture: &RgbImage, of: Area, color: iced_winit::core::Color) -> usize {
    pixels(&area(picture, of), color)
}

#[test]
fn each_state_of_a_song_changes_only_its_row_and_its_line() {
    let pictures = STATES.map(|name| playing(LAPTOP, &read(name)).draw(&format!("live-{name}")));
    let [first, .., recording] = &pictures;
    for (picture, name) in pictures.iter().zip(STATES).take(6) {
        assert_eq!(edge(picture), Edge::None, "{name}");
        for place in [ABOVE, BELOW] {
            assert!(area(picture, place) == area(first, place), "{name}");
        }
    }
    assert_eq!(edge(recording), Edge::Closed(Red));
    assert_eq!(names(recording), names(first));

    let words: Area = [46, 773, 480, 44];
    let parts: Area = [540, 773, 1320, 44];
    let empty = Rgb([0; 3]);
    let ink = |picture: &RgbImage, place| {
        let place = area(picture, place);
        let ground = *place.get_pixel(0, 0);
        assert_ne!(ground, empty);
        place.pixels().filter(|pixel| **pixel != ground).count()
    };
    for (picture, name) in pictures.iter().zip(STATES) {
        let says = ["loading", "starting", "late", "failed"];
        let says = says.iter().any(|state| name.ends_with(state));
        assert_eq!(ink(picture, words) > 300, says, "{name}");
        let amber = colored(picture, LINE, look::amber());
        assert_eq!(amber > 300, name.ends_with("failed"), "{name}");
        // The reason of a failure has the place of the parts.
        let chosen = !name.ends_with("failed");
        assert_eq!(colored(picture, parts, look::OUT) > 500, chosen, "{name}");
    }
}

/// The main page with the keys, and with a synthesizer that plays two parts when
/// `synthesizer` is set.
fn with_keys(name: &str, synthesizer: bool) -> Value {
    let mut line = read(name);
    if synthesizer {
        let like = read("ready-play-along");
        line["instruments"] = like["instruments"].clone();
        let sides = like["tracks"].as_array().unwrap()[8..].to_vec();
        line["tracks"].as_array_mut().unwrap().extend(sides);
        let row = json!({
            "kind": "input", "cap": "5", "name": "jv-2080", "print": ["in 7·8"],
            "tracks": ["synth-left", "synth-right"],
        });
        line["page"]["rows"].as_array_mut().unwrap().push(row);
    }
    line
}

/// The lines of pixels that are different.
pub fn changed(one: &RgbImage, other: &RgbImage) -> Vec<u32> {
    let pixels = one.enumerate_pixels();
    let mut lines: Vec<_> = pixels
        .filter(|(x, y, pixel)| *pixel != other.get_pixel(*x, *y))
        .map(|(_, y, _)| y)
        .collect();
    lines.dedup();
    lines
}

/// People hear the phone at once, and then the song without its parts. The key at the
/// foot has the name of the other mode, and only the song's row and line change.
#[test]
fn a_song_that_is_heard_directly_moves_nothing() {
    for (synthesizer, row, below) in [(false, 772, 852), (true, 670, 725)] {
        let name = |mode: &str| {
            format!(
                "mode-{mode}{}",
                if synthesizer { "-synthesizer" } else { "" }
            )
        };
        let draw = |mode: &str| {
            let line = with_keys(&format!("page-main-{mode}"), synthesizer);
            playing(LAPTOP, &line).draw(&name(mode))
        };
        let (split, direct) = (draw("split"), draw("direct"));
        let foot = 985..1045;
        let elsewhere = changed(&split, &direct)
            .into_iter()
            .find(|y| !(row..below + 46).contains(y) && !foot.contains(y));
        assert_eq!(elsewhere, None, "{}", name("direct"));
        // The names of the parts are dim, and none looks like it has a key.
        let line: Area = [540, below + 1, 1320, 44];
        assert!(colored(&split, line, look::text()) > 200);
        assert_eq!(colored(&direct, line, look::text()), 0);
        assert!(colored(&direct, line, look::OUT) > 500);
        let label: Area = [46, row, 480, below - row];
        assert!(colored(&direct, label, look::muted()) > colored(&split, label, look::muted()));
    }
}

/// The song comes in, and the player waits for it. The screen counts between two
/// lines, and only the words and their bar change.
#[test]
fn the_seconds_until_the_song_is_heard_count_down() {
    let mut line = read("ready-play-along-starting");
    line["playAlong"]["delay"] = json!(8);
    line["playAlong"]["left"] = json!(8);
    let mut studio = Studio::new(LAPTOP);
    let hear = |studio: &mut Studio, ahead: f64, left: f64| {
        let mut line = line.clone();
        line["now"] = json!(line["now"].as_f64().unwrap() + 1000. * ahead);
        line["playAlong"]["left"] = json!(left);
        studio.replay(&line.to_string(), None);
    };
    let pictures = [7, 4, 1].map(|left| {
        // A second passes without a line.
        hear(&mut studio, f64::from(7 - left), f64::from(left) + 1.);
        studio.wait(1);
        studio.draw(&format!("countdown-{left}"))
    });
    let bar: Area = [283, 790, 233, 14];
    let lengths = pictures.iter().map(|picture| {
        let bar = area(picture, bar);
        let row = (0..233).filter(|x| bar.get_pixel(*x, 8).0[1] > 90);
        row.count() as f32
    });
    let lengths: Vec<f32> = lengths.collect();
    // The bar of a song that is heard after 8 s, with 1, 4 and 7 of them over.
    assert!(lengths[0] > 15., "{lengths:?}");
    assert!((lengths[1] / lengths[0] - 4.).abs() < 0.2, "{lengths:?}");
    assert!((lengths[2] / lengths[0] - 7.).abs() < 0.3, "{lengths:?}");
    for picture in &pictures {
        let key: Area = [540, 773, 1320, 44];
        assert!(area(picture, key) == area(&pictures[0], key));
    }

    // A line that is a little off changes nothing, and a longer delay does.
    let mut wait = |ahead: f64, left: f64| {
        hear(&mut studio, ahead, left);
        studio.draw("countdown-again")
    };
    let words: Area = [46, 773, 480, 44];
    let usual = area(&wait(7.4, 0.6), words);
    assert!(usual == area(&wait(7.4, 0.8), words));
    assert!(usual != area(&wait(7.4, 4.6), words));
}

/// A key changes the look of its part, and moves nothing.
#[test]
fn a_part_that_goes_out_changes_only_its_own_place() {
    let picture = |out: &[&str], name: &str| {
        let mut line = read("ready-play-along");
        for part in line["playAlong"]["parts"].as_array_mut().unwrap() {
            part["out"] = json!(out.contains(&part["name"].as_str().unwrap()));
        }
        playing(LAPTOP, &line).draw(name)
    };
    let all = picture(&[], "play-along-all-parts");
    let without = picture(&["drums"], "play-along-without-drums");
    let drums = 984..1216;
    let changed: Vec<_> = (all.enumerate_pixels())
        .filter(|(x, y, pixel)| *pixel != without.get_pixel(*x, *y))
        .map(|(x, y, _)| (x, y))
        .collect();
    assert!(changed.len() > 500);
    let [_, top, _, height] = LINE;
    let elsewhere =
        (changed.iter()).find(|(x, y)| !drums.contains(x) || !(top..top + height).contains(y));
    assert_eq!(elsewhere, None);
}

#[test]
fn the_wave_of_a_song_is_what_the_player_hears() {
    let picture = |name: &str, own: Value, heard: Value, saved: bool| {
        let mut line = read("recording-play-along");
        for i in [6, 7] {
            line["tracks"][i]["peak"] = own.clone();
        }
        line["playAlong"]["heard"] = json!({"left": heard, "right": -90});
        line["playAlong"]["saved"] = json!(saved);
        playing(LAPTOP, &line).draw(name)
    };
    let (loud, silent) = (json!(-6), json!(null));
    for (name, own, heard, saved, green, grey) in [
        ("play-along-saved", &silent, &loud, true, true, false),
        ("play-along-unsaved", &silent, &loud, false, false, true),
        ("play-along-not-yet", &loud, &silent, true, false, false),
    ] {
        let picture = picture(name, own.clone(), heard.clone(), saved);
        let of = |color| colored(&picture, ROW, color) > 500;
        assert_eq!(
            (of(look::SAVED), of(look::UNSAVED)),
            (green, grey),
            "{name}"
        );
        let level: Area = [NUMBER - 56, 727, 60, 43];
        assert_eq!(colored(&picture, level, look::text()) > 20, green || grey);
    }
}

/// The song has a place of its own, so what the page says about a session is
/// the same with it.
#[test]
fn a_song_that_fails_hides_nothing_about_a_session() {
    let unsaved = read("ready-both-unsaved");
    let picture = |state: &str, name: &str, peak: f64| {
        let mut line = read(state);
        line["last"] = unsaved["last"].clone();
        line["unsaved"] = unsaved["unsaved"].clone();
        line["message"] = json!("The key press did nothing. The mixer didn't answer in 5 seconds");
        line["tracks"][0].as_object_mut().unwrap().remove("pitch");
        for track in line["tracks"].as_array_mut().unwrap() {
            track["peak"] = json!(peak);
        }
        playing(LAPTOP, &line).draw(name)
    };
    for (peak, name) in [(-90., "quiet"), (-20., "playing")] {
        let silent = picture("ready-play-along-silent", "play-along-silent-unsaved", peak);
        let name = format!("play-along-failed-unsaved-{name}");
        let failed = picture("ready-play-along-failed", &name, peak);
        for place in [ABOVE, BELOW] {
            assert!(area(&failed, place) == area(&silent, place), "{name}");
        }
        assert!(colored(&failed, LINE, look::amber()) > 300, "{name}");
    }
}

/// The rows and the line have their places also until `control` names the
/// tracks of a session.
#[test]
fn a_session_that_starts_keeps_the_line_of_the_parts() {
    let ready = read("ready-play-along-silent");
    let mut studio = playing(LAPTOP, &ready);
    let before = studio.draw("play-along-before-session");
    let starting = json!({
        "now": 81300, "state": "starting", "session": {"name": "a", "seconds": 0},
        "tuner": ready["tuner"],
    });
    studio.replay(&starting.to_string(), None);
    let after = studio.draw("play-along-session-starts");
    assert_eq!(names(&after), names(&before));
    assert!(area(&after, LINE) == area(&before, LINE));
    let out = colored(&after, LINE, look::OUT);
    assert!(out > 500, "the parts that are out");
}

/// With 18 inputs and an instrument with parts, the rows are low and the line
/// is too. With 16 parts they have two columns.
#[test]
fn a_crowded_page_and_other_surfaces_have_room_for_the_parts() {
    for (count, surface, state, name) in [
        (3, LAPTOP, "recording-play-along", "play-along-crowded"),
        (
            3,
            LAPTOP,
            "ready-play-along-loading",
            "play-along-crowded-loading",
        ),
        (
            3,
            LAPTOP,
            "ready-play-along-failed",
            "play-along-crowded-failed",
        ),
        (16, LAPTOP, "recording-play-along", "play-along-two-columns"),
        (
            16,
            LAPTOP,
            "ready-play-along-loading",
            "play-along-two-columns-loading",
        ),
        (2, RACK, "recording-play-along", "rack-play-along"),
        (
            2,
            (800, 1280),
            "recording-play-along",
            "portrait-play-along",
        ),
        (
            2,
            (800, 1280),
            "ready-play-along-failed",
            "portrait-play-along-failed",
        ),
    ] {
        let mut line = read(state);
        if count > 2 {
            let tracks = line["tracks"].as_array_mut().unwrap();
            let more = [
                "snare", "hi-hat", "tom-1", "tom-2", "tom-3", "bass", "violin", "viola", "cello",
                "flute", "room",
            ];
            for (name, number) in more.iter().zip(20..) {
                tracks.insert(6, json!({"name": name, "number": number, "peak": -80}));
            }
            assert_eq!(
                tracks.len(),
                21,
                "18 inputs, two of them and the synthesizer are pairs"
            );
        }
        let part = |channel: u8| json!({"channel": channel, "patch": format!("Harbor {channel}"), "bank": "PR-A 4"});
        line["instruments"][0]["parts"] = (1..=count).map(part).collect();
        let recording = state.starts_with("recording");
        let mut studio = playing(surface, &line);
        let picture = studio.draw(name);
        let want = [Edge::None, Edge::Closed(Red)][usize::from(recording)];
        assert_eq!(edge(&picture), want, "{name}");
        line["playAlong"]["parts"] = json!([]);
        studio.replay(&line.to_string(), None);
        let without = studio.draw("play-along-no-parts");
        let parts = (picture.pixels().zip(without.pixels())).filter(|(one, other)| one != other);
        // A failure has the place of the parts.
        assert_eq!(parts.count() > 300, !state.ends_with("failed"), "{name}");
        let failed = pixels(&picture, look::amber()) > 100;
        assert_eq!(failed, state.ends_with("failed"), "{name}");
    }
}
