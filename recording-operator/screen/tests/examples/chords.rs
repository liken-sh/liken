//! The chord loop of the clock, on its line between the tuner and the rows.

use serde_json::{Value, json};
use studio_screen::look;

use crate::play_along::{changed, colored, read};
use crate::studio::{LAPTOP, Studio};

fn drawn(name: &str, line: &Value) -> image::RgbImage {
    let mut studio = Studio::new(LAPTOP);
    studio.hear_until(&line.to_string(), 1);
    studio.draw(name)
}

/// The place of a bar on the line, when the loop has 4 of them.
fn bar(number: u32) -> [u32; 4] {
    [560 + (number - 1) * 325, 222, 318, 55]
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
    assert!(rows.iter().all(|y| (222..277).contains(y)), "{rows:?}");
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
    assert!(differs(205..222));
    assert!(!differs(222..277));
}

/// A long text gets smaller, or fewer bars are there, and it never leaves the chart.
#[test]
fn what_somebody_types_stays_in_its_bar() {
    let mut line = read("page-main-clock-loop-typing");
    line["page"]["loop"]["typing"] = json!({"bar": 4, "text": "F#mmaj7/C# Bbmaj7#11"});
    let picture = drawn("long-typing", &line);
    assert!(colored(&picture, [560, 222, 1300, 55], look::text()) > 100);
    assert_eq!(colored(&picture, [1861, 222, 59, 55], look::text()), 0);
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
        let mut rows = (222..277).filter(|y| colored(&picture, [560, *y, 1300, 1], color) > 0);
        rows.next_back().unwrap_or(0) - rows.next().unwrap_or(0)
    };
    // A capital letter is about 0.7 of the size.
    assert!(lit(look::text()) >= 21 && lit(look::HAND) >= 21);
}
