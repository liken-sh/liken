//! The chord loop of the clock, on its line between the tuner and the rows.

use serde_json::{Value, json};
use studio_screen::{look, stream::Heard};

use crate::play_along::{changed, colored, read};
use crate::studio::{LAPTOP, Studio};

fn drawn(name: &str, line: &Value) -> image::RgbImage {
    let mut studio = Studio::new(LAPTOP);
    studio.hear_until(&line.to_string(), 1);
    studio.draw(name)
}

/// The rows of the line on a page with many inputs, and on one with few.
const DENSE: std::ops::Range<u32> = 216..310;
const ROOMY: std::ops::Range<u32> = 356..450;

/// The place of a bar on the line, when the loop has 4 of them.
fn bar(number: u32) -> [u32; 4] {
    bar_in(&DENSE, number)
}

fn bar_in(line: &std::ops::Range<u32>, number: u32) -> [u32; 4] {
    [
        560 + (number - 1) * 325,
        line.start,
        318,
        line.end - line.start,
    ]
}

fn without_loop(line: &Value) -> Value {
    let mut line = line.clone();
    line["page"].as_object_mut().unwrap().remove("loop");
    line
}

/// Nobody loses their place on the page when a loop comes or goes.
#[test]
fn a_loop_moves_no_row() {
    let line = read("page-main-clock-loop");
    let (with, without) = (drawn("loop", &line), drawn("no-loop", &without_loop(&line)));
    let rows = changed(&with, &without);
    assert!(!rows.is_empty());
    assert!(rows.iter().all(|y| DENSE.contains(y)), "{rows:?}");
}

/// The bar that plays is the brightest, and the next one is brighter than the others.
#[test]
fn the_line_shows_the_chord_of_now_and_the_next_one() {
    let mut line = read("page-main-clock-loop");
    line["page"]["loop"]["now"] = json!({"bar": 2, "chord": 1});
    line["page"]["loop"]["next"] = json!({"bar": 3, "chord": 1});
    line["page"]["loop"]["bars"] = json!([["F"], ["F"], ["F"], ["F"]]);
    let picture = drawn("now-and-next", &line);
    let bright = [1, 2, 3, 4].map(|number| colored(&picture, bar(number), look::text()));
    assert!(
        bright[1] > 100 && bright[0] == 0 && bright[2] == 0,
        "{bright:?}"
    );
    let next = [1, 3, 4].map(|number| colored(&picture, bar(number), look::HAND));
    assert!(next[1] > 100 && next[0] == 0 && next[2] == 0, "{next:?}");
}

/// Somebody who is very flat has the line of the pitch above the chords.
#[test]
fn a_flat_note_stays_above_the_chords() {
    let mut line = read("page-main-clock-loop");
    line["tracks"][0]["pitch"] = json!({"note": 57, "cents": -45, "hertz": 214.});
    line["tracks"][0]["peak"] = json!(-14);
    let picture = |line: &Value| {
        let mut studio = Studio::new(LAPTOP);
        studio.hear_until(&line.to_string(), 60);
        studio.draw("flat-note")
    };
    let mut quiet = line.clone();
    quiet["tracks"][0]["pitch"] = Value::Null;
    let (flat, quiet) = (picture(&line), picture(&quiet));
    let differs = |rows: std::ops::Range<u32>| {
        let mut all = rows.flat_map(|y| (561..1860).map(move |x| (x, y)));
        all.any(|(x, y)| flat.get_pixel(x, y) != quiet.get_pixel(x, y))
    };
    assert!(differs(204..216));
    assert!(!differs(DENSE));
}

/// A long text gets smaller, or fewer bars are there, and it never leaves the chart.
#[test]
fn what_somebody_types_stays_in_its_bar() {
    let mut line = read("page-main-clock-loop-typing");
    line["page"]["loop"]["typing"] = json!({"bar": 4, "text": "F#mmaj7/C# Bbmaj7#11"});
    let picture = drawn("long-typing", &line);
    assert!(colored(&picture, [560, 216, 1300, 94], look::text()) > 100);
    assert_eq!(colored(&picture, [1861, 216, 59, 94], look::text()), 0);
}

/// Two bars with four long chords leave a legible line for a loop of four.
#[test]
fn long_names_show_the_bar_that_plays_and_the_next_one() {
    let mut line = read("page-main-clock-loop");
    line["page"]["loop"]["bars"] = json!([
        ["F#m7b5/C#", "Bbmaj7#11/Eb"],
        ["Am"],
        ["F#mmaj7/A#", "G#maj7#5/D#"],
        ["G"]
    ]);
    line["page"]["loop"]["now"] = json!({"bar": 1, "chord": 2});
    line["page"]["loop"]["next"] = json!({"bar": 2, "chord": 1});
    let picture = drawn("long-names", &line);
    let lit = |color| {
        let mut rows = DENSE.filter(|y| colored(&picture, [560, *y, 1300, 1], color) > 0);
        rows.next_back().unwrap_or(0) - rows.next().unwrap_or(0)
    };
    // A capital letter is about 0.7 of the size.
    assert!(lit(look::text()) >= 21 && lit(look::HAND) >= 21);
}

/// The line at the lower edge of a lit bar, this many seconds after the line came.
fn filled(line: &Value, later: u32) -> usize {
    let mut studio = Studio::new(LAPTOP);
    studio.hear(&Heard::Line(line.to_string()));
    studio.wait(later);
    let at = bar_in(&ROOMY, 3);
    colored(
        &studio.draw("filled"),
        [at[0], at[1] + at[3] - 5, at[2], 4],
        look::HAND,
    ) / 4
}

/// Nothing moves on this page but the line below the chord.
fn in_a_quiet_room() -> Value {
    let mut line = read("page-main-chords");
    for track in line["tracks"].as_array_mut().unwrap() {
        track["peak"] = json!(-90);
    }
    line["playAlong"].as_object_mut().unwrap().remove("heard");
    line
}

/// Without numbers, the line says about when the chord changes. It is there also when the
/// room is quiet, and full when the change is late.
#[test]
fn the_line_below_the_chord_grows_until_the_change() {
    let mut line = in_a_quiet_room();
    let now = line["now"].as_f64().unwrap();
    let mut long = |from: f64, until: f64| {
        line["page"]["loop"]["from"] = json!(now + from);
        line["page"]["loop"]["until"] = json!(now + until);
        filled(&line, 0)
    };
    let grows = [long(0., 2000.), long(-500., 1500.), long(-1500., 500.)];
    assert!(
        grows[0] < 10 && (70..85).contains(&grows[1]) && (220..240).contains(&grows[2]),
        "{grows:?}"
    );
    let late = [long(-2000., 0.), long(-2500., -500.)];
    assert_eq!(late, [307; 2]);
    line["page"]["loop"]
        .as_object_mut()
        .unwrap()
        .remove("until");
    assert_eq!(filled(&line, 0), 0);
}

#[test]
fn the_line_grows_between_two_lines_of_control() {
    let line = in_a_quiet_room();
    let (before, after) = (filled(&line, 0), filled(&line, 1));
    assert!((150..157).contains(&(after - before)), "{before} {after}");
    let mut studio = Studio::new(LAPTOP);
    studio.hear(&Heard::Line(line.to_string()));
    assert_eq!(studio.next_frame(), Some(0.), "while it grows");
}

/// Nothing says a guess as if somebody knew it.
#[test]
fn a_chord_that_nobody_is_sure_of_has_an_empty_place() {
    let picture = drawn("not-sure", &read("page-main-chords-not-sure"));
    let inks = [look::text(), look::HAND, look::DIM, look::muted()];
    let place = |number| bar_in(&ROOMY, number);
    let empty = |number| {
        inks.iter()
            .all(|ink| colored(&picture, place(number), *ink) == 0)
    };
    assert_eq!([1, 2, 3, 4].map(empty), [false, false, false, true]);
}

/// They aren't the third of four bars that come around again.
#[test]
fn only_a_form_has_places_that_count() {
    let mut line = read("page-main-chords");
    line["page"]["loop"]["bars"][3] = json!(["F#mmaj7/C# Bbmaj7#11/Eb"]);
    let words =
        |line: &Value| colored(&drawn("counted", line), [1730, 356, 130, 94], look::muted());
    assert_eq!(words(&line), 0);
    line["page"]["loop"]
        .as_object_mut()
        .unwrap()
        .remove("heard");
    assert!(words(&line) > 100);
}

/// Beside the chords of a song, the tempo of a clock that stands would be the one of the
/// song.
#[test]
fn the_chords_of_a_song_say_whose_they_are() {
    let mut line = read("page-main-chords-not-the-loop");
    line["page"]["tempo"] = json!("100 bpm · 4/4");
    let with = drawn("whose", &line);
    let chords = line["page"]["loop"].as_object_mut().unwrap();
    let name = chords.remove("name").unwrap();
    line["page"]["tempo"] = name;
    assert!(changed(&with, &drawn("whose-not", &line)).is_empty());
}

/// Everybody reads the chord of now and the next one from across the room, on a page with
/// many rows and on one with few.
#[test]
fn now_and_next_are_large_and_the_others_are_not() {
    for (page, rows) in [
        ("page-main-chords", ROOMY),
        ("page-main-chords-not-the-loop", DENSE),
    ] {
        let mut line = read(page);
        line["page"]["loop"]["bars"] = json!([["F"], ["F"], ["F"], ["F"]]);
        let picture = drawn("large", &line);
        let high = |number: u32, ink| {
            let [x, y, wide, _] = bar_in(&rows, number);
            // The line that grows is below the names.
            let inked = (y..y + 80).filter(|y| colored(&picture, [x, *y, wide, 1], ink) > 0);
            inked.count()
        };
        let sizes = [
            high(1, look::DIM),
            high(3, look::text()),
            high(4, look::HAND),
        ];
        assert!(
            sizes[0] < 38 && sizes[1] >= 55 && sizes[2] >= 55,
            "{page}: {sizes:?}"
        );
    }
}
