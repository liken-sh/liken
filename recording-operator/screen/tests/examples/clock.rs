//! The clock of the room: the beat in the place of the tuner's letter, and the rows of
//! what plays on it.

use std::collections::BTreeSet;

use serde_json::{Value, json};
use studio_screen::{look, studio::Status};

use crate::FROM;
use crate::play_along::{changed, colored, read};
use crate::studio::{LAPTOP, Studio};

fn drawn(name: &str, line: &Value) -> image::RgbImage {
    let mut studio = Studio::new(LAPTOP);
    studio.hear_until(&line.to_string(), 1);
    studio.draw(name)
}

/// Where the tuner has its letter, and the number of a count-in too.
const LETTER: [u32; 4] = [46, 160, 330, 235];

/// The line of the clock below it.
const LINE: [u32; 4] = [46, 398, 492, 54];

/// The number changes at each beat, and the rest of the page stands still.
#[test]
fn a_beat_changes_only_the_line_of_the_clock() {
    let mut line = read("page-main-clock-running");
    let one = drawn("beat-2", &line);
    line["page"]["clock"]["beat"] = json!(3);
    let two = drawn("beat-3", &line);
    let rows = changed(&one, &two);
    assert!(!rows.is_empty());
    assert!(
        rows.iter()
            .all(|y| (LINE[1]..LINE[1] + LINE[3]).contains(y)),
        "{rows:?}"
    );
    assert!(colored(&two, LINE, look::text()) > 500);
}

/// Somebody who tunes between two songs lets the drums go on.
#[test]
fn the_tuner_keeps_its_place_while_the_beat_runs() {
    let letter = |name: &str| {
        let mut line = read(name);
        line["tracks"][0]["pitch"] = json!({"note": 57, "cents": 0, "hertz": 220.});
        line["tracks"][0]["peak"] = json!(-14);
        colored(&drawn("tuner-and-beat", &line), LETTER, look::text())
    };
    let stands = letter("page-main-clock-ready");
    assert!(stands > 3000, "{stands}");
    assert_eq!(letter("page-main-clock-running"), stands);
}

#[test]
fn only_a_count_in_has_a_large_number() {
    let number = |name: &str| colored(&drawn("large-number", &read(name)), LETTER, look::text());
    assert!(number("page-main-clock-count-in") > 1000);
    assert_eq!(number("page-main-clock-running"), 0);
}

#[test]
fn a_clock_that_starts_moves_no_row() {
    // A Sequencer that begins to play is brighter, and a muted one never is.
    let muted = |name: &str| {
        let mut line = read(name);
        for row in line["page"]["rows"].as_array_mut().unwrap() {
            row["muted"] = json!(true);
        }
        line
    };
    let mut line = muted("page-main-clock-ready");
    let stands = drawn("clock-stands", &line);
    let foot = line["page"]["foot"].clone();
    line = muted("page-main-clock-count-in");
    line["page"]["foot"] = foot;
    let counts = drawn("clock-counts", &line);
    let changed = changed(&stands, &counts);
    assert!(!changed.is_empty());
    assert!(changed.iter().all(|y| *y < LINE[1] + LINE[3]));
}

/// The tempo, the bar, and the chords of a loop stay on the page while the list of all keys is
/// open. On a page with many rows, all of them are higher.
#[test]
fn the_list_of_all_keys_is_below_everything_about_the_clock() {
    for name in ["page-main-clock-help", "page-main-clock-loop-help"] {
        let line = read(name);
        let mut stands = line.clone();
        let page = stands["page"].as_object_mut().unwrap();
        page.remove("loop");
        page.remove("clock");
        let list = drawn("help-alone", &stands);
        stands["page"]["tempo"] = json!("120 bpm · 4/4");
        // The keys of the list are the first thing at the left edge below the header.
        let ground = *list.get_pixel(50, 200);
        let is_ink = |y: &u32| (60..160).any(|x| *list.get_pixel(x, *y) != ground);
        let top = (110..980).find(is_ink).unwrap();
        for (what, line) in [("a clock", &line), ("a tempo", &stands)] {
            let rows = changed(&list, &drawn("help-and-clock", line));
            assert!(!rows.is_empty(), "{name}: {what} isn't there");
            assert!(
                rows.iter().all(|y| *y + 8 < top),
                "{name}: {what} is on the rows {rows:?}, and the list begins at {top}"
            );
        }
    }
}

/// The pad stands beside the key that does the same.
#[test]
fn a_pad_is_beside_its_key() {
    const HEADER: [u32; 4] = [1300, 20, 580, 60];
    const FOOT: [u32; 4] = [46, 980, 1820, 60];
    let line = read("page-main-clock-band-ready");
    let mut without = line.clone();
    let page = without["page"].as_object_mut().unwrap();
    page.remove("pad");
    for hint in page["foot"].as_array_mut().unwrap() {
        hint.as_object_mut().unwrap().remove("pad");
    }
    let ink = |picture, place| colored(picture, place, look::UNSAVED_HOT);
    let (with, without) = (drawn("pads", &line), drawn("no-pads", &without));
    for place in [HEADER, FOOT] {
        let (with, without) = (ink(&with, place), ink(&without, place));
        // The edges of brighter letters have some of this color too.
        assert!(with > without + 100, "{place:?}: {with} and {without}");
    }
}

/// The squares have all pads, so nothing else says "pad 5", and a new one that nobody hears
/// leaves the foot as it was before there were any.
#[test]
fn a_pad_has_a_square_while_somebody_hears_it() {
    const SPACE: [u32; 4] = [60, 960, 322, 39];
    const CORNER: [u32; 4] = [1300, 20, 580, 60];
    let line = read("page-main-pads");
    let mut lost = line.clone();
    lost["page"].as_object_mut().unwrap().remove("pads");
    let (pads, lost) = (drawn("squares", &line), drawn("squares-lost", &lost));
    let square = look::lit(look::background(Status::Ready));
    assert!(colored(&pads, SPACE, square) > 9000);
    // The edges of the letters have a little of it.
    assert!(colored(&lost, SPACE, square) < 500);
    let label = |picture| colored(picture, CORNER, look::UNSAVED_HOT);
    assert!(label(&lost) > label(&pads) + 100);
}

/// Nobody can stop a session that stops already. `control` doesn't know what the corner says, so
/// its square of the space bar is still the red one.
#[test]
fn a_session_that_stops_has_no_red_square() {
    const SPACE: [u32; 4] = [60, 960, 322, 39];
    let mut line = read("page-main-pads-recording");
    assert!(colored(&drawn("stops", &line), SPACE, look::RED) > 9000);
    line["state"] = json!("stopping");
    assert_eq!(colored(&drawn("stopping", &line), SPACE, look::RED), 0);
}

/// The names of the places would look like titles of the squares.
#[test]
fn the_places_of_a_song_keep_away_from_the_squares() {
    const BETWEEN: [u32; 4] = [550, 951, 1100, 9];
    let ground = look::background(Status::Ready);
    let picture = drawn("places", &read("page-song-pads"));
    assert_eq!(colored(&picture, BETWEEN, ground), 1100 * 9);
}

/// A hit of a red square ends the recording, and nothing else at the foot is red.
#[test]
fn only_the_pad_that_ends_a_recording_is_red() {
    const FOOT: [u32; 4] = [46, 955, 1820, 93];
    for (name, red) in [
        ("page-main-pads", 0),
        ("page-main-pads-recording", 1),
        ("page-main-pads-recording-warning", 1),
        ("page-song-pads-take", 1),
        ("page-song-pads-between-takes", 1),
        ("page-song-pads", 0),
    ] {
        let found = colored(&drawn("red-squares", &read(name)), FOOT, look::RED);
        // The words and the key hide a part of it.
        assert_eq!(found > 9000, red == 1, "{name}: {found}");
        assert!(found < 13_000, "{name}: {found}");
    }
}

/// What is wrong has the place of other keys on every page, and the pad that ends a recording stays.
#[test]
fn every_page_with_pads_has_room_for_what_is_wrong() {
    const UPPER: [u32; 4] = [1400, 955, 460, 45];
    const LOWER: [u32; 4] = [46, 1001, 1500, 45];
    const STOP: [u32; 4] = [60, 960, 322, 39];
    for name in [
        "page-main-pads",
        "page-main-pads-recording",
        "page-main-pads-teaching",
        "page-main-pads-crowded",
        "page-song-pads",
        "page-song-pads-take",
        "page-songs-pads",
    ] {
        let mut line = read(name);
        let red = colored(&drawn("no-warning", &line), STOP, look::RED);
        for (message, place) in [
            ("The mixer is off", UPPER),
            (
                "Can't mute the bass from here. It would silence the recording too, because the \
                recorder hears the same channel",
                LOWER,
            ),
        ] {
            line["message"] = json!(message);
            // A quiet Ready page has sentences in the place of the tuner.
            line["tracks"][0]["peak"] = json!(-12);
            // Nothing else is wrong.
            for instrument in line
                .get_mut("instruments")
                .and_then(Value::as_array_mut)
                .into_iter()
                .flatten()
            {
                instrument["saving"] = json!(true);
            }
            let picture = drawn(&format!("warning-{}-{name}", message.len()), &line);
            assert!(
                colored(&picture, place, look::amber()) > 300,
                "{name}: {message}"
            );
            assert_eq!(colored(&picture, STOP, look::RED), red, "{name}: {message}");
        }
    }
}

/// The pad does what the second of the two keys does, so it stands closer to that one.
#[test]
fn a_pad_of_one_key_of_a_pair_stands_apart_from_the_other() {
    let line = read("page-main-clock-band-ready");
    let mut both = line.clone();
    let foot = both["page"]["foot"].as_array_mut().unwrap();
    let pair = foot.iter_mut().find(|hint| hint["keys"] == "[ ]").unwrap();
    assert_eq!(pair["pad"], "] pad 4");
    pair["pad"] = json!("pads 3, 4");
    // The empty columns after the first key.
    let gap = |line| {
        let picture = drawn("pad-of-a-pair", line);
        let empty =
            |x: &u32| (990..1030).all(|y| *picture.get_pixel(*x, y) == *picture.get_pixel(1040, y));
        (1080..1200)
            .skip_while(|x| !empty(x))
            .take_while(empty)
            .count()
    };
    let (one, two) = (gap(&line), gap(&both));
    assert!(one >= two + 10, "{one} and {two}");
}

/// The lines of the tree end at the ground of a label that says what is wrong.
#[test]
fn no_line_runs_over_a_clip() {
    let mut line = read("page-main-clock-band");
    line["tracks"][5]["peak"] = json!(0);
    let picture = drawn("clip-in-a-group", &line);
    let label = [104, 607, 26, 28];
    assert_eq!(colored(&picture, label, look::RED), 26 * 28);
}

/// A performance of 16 parts shows two of them, as one of two parts does.
#[test]
fn a_part_that_nothing_plays_has_no_row() {
    let line = read("page-main-clock-parts");
    let mut few = line.clone();
    let parts = few["instruments"][0]["parts"].as_array_mut().unwrap();
    parts.retain(|part| part["idle"] != json!(true));
    assert_eq!(parts.len(), 2);
    assert_eq!(
        changed(&drawn("parts-16", &line), &drawn("parts-2", &few)),
        [0_u32; 0]
    );
}

/// What is wrong with a sequencer is amber, and what passes by itself isn't.
#[test]
fn only_a_fault_of_a_sequencer_is_amber() {
    let line = read("page-main-clock-not-ready");
    let picture = drawn("sequencers-not-ready", &line);
    let row = |top| [560, top, 1300, 60];
    assert_eq!(colored(&picture, row(745), look::amber()), 0);
    assert!(colored(&picture, row(814), look::amber()) > 200);
}

/// The click has no pattern to name, so what it waits for begins where a pattern would.
#[test]
fn a_reason_without_a_pattern_begins_the_row() {
    let picture = drawn("sequencers-not-ready", &read("page-main-clock-not-ready"));
    assert!(colored(&picture, [560, 745, 15, 60], look::muted()) > 10);
}

/// The row of the player has the level. Below the clock, a bar would look like the way
/// through the bar of the music.
#[test]
fn the_main_page_has_the_level_only_in_the_rows() {
    for name in ["page-main-clock-ready", "page-main-clock-running"] {
        let track = colored(&drawn("no-level", &read(name)), LINE, look::RULE);
        assert!(track < 200, "{name}: {track}");
    }
}

/// The rows of the drums and of the click have the same channel.
#[test]
fn each_sequencer_has_its_own_notes_in_its_row() {
    let quiet = |line: &mut Value, at: usize| line["sequencers"][at]["plays"]["notes"] = json!([]);
    let mut line = read("page-main-clock-band");
    line["page"]["rows"][8]["channel"] = json!(10);
    line["page"]["rows"][8]["muted"] = json!(false);
    line["sequencers"][2] = json!({"name": "click", "drums": true, "plays": {
        "channel": 10, "notes": [[76, 100, 838_000.5, 838_040.5], [77, 90, 838_600.5, 838_640.5]],
    }});
    let full = drawn("sequencers-with-notes", &line);
    // From the left end of the time axis, because a name says who plays too.
    let rows = [0, 1, 2].map(|at| {
        let mut without = line.clone();
        quiet(&mut without, at);
        let other = drawn("sequencer-that-rests", &without);
        let there = full.enumerate_pixels();
        let changed = there.filter(|(x, y, pixel)| *x > FROM && *pixel != other.get_pixel(*x, *y));
        let ys: Vec<_> = changed.map(|(_, y, _)| y).collect();
        let edge = |y: Option<&u32>| *y.expect("notes in the row");
        (edge(ys.iter().min()), edge(ys.iter().max()))
    });
    assert!(rows[0].1 < rows[1].0 && rows[1].1 < rows[2].0, "{rows:?}");
}

/// A pattern can have a staccato note that is over before a line of the screen is.
#[test]
fn a_note_of_a_few_milliseconds_has_a_mark() {
    let mut line = read("page-main-clock-band");
    let now = line["now"].as_f64().unwrap();
    let mut columns = |start: f64, end: f64| {
        let mut with = |notes: Value| {
            line["sequencers"][1]["plays"]["notes"] = notes;
            drawn("short-note", &line)
        };
        // The other note keeps the range of the keys.
        let rest = with(json!([[40, 90, now - 9000., now - 8000.]]));
        let full = with(json!([
            [40, 90, now - 9000., now - 8000.],
            [40, 90, start, end]
        ]));
        let there = full.enumerate_pixels();
        // From the left end of the time axis, because a name says who plays too.
        let changed = there.filter(|(x, y, pixel)| *x > FROM && *pixel != rest.get_pixel(*x, *y));
        let all: BTreeSet<u32> = changed.map(|(x, _, _)| x).collect();
        all
    };
    let at = now - 3000.;
    for length in [0., 5., 12., 20., 22., 30.] {
        let got = columns(at, at + length).len();
        assert!((2..=4).contains(&got), "{length} ms: {got} columns");
    }
    // The gap before the next note stays.
    let long = columns(at, at + 500.).len();
    assert!((47..=49).contains(&long), "{long}");
    let new = columns(now, now + 1.);
    assert!(new.last() < Some(&1860), "{new:?}: a part is right of now");
}
