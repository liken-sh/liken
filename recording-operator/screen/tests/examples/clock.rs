//! The clock of the room: the beat in the place of the tuner's letter, and the rows of
//! what plays on it.

use serde_json::{Value, json};
use studio_screen::look;

use crate::play_along::{changed, colored, read};
use crate::studio::{LAPTOP, Studio};

fn drawn(name: &str, line: &Value) -> image::RgbImage {
    let mut studio = Studio::new(LAPTOP);
    studio.hear_until(&line.to_string(), 1);
    studio.draw(name)
}

/// Where the tuner has its letter, and the beat too.
const LETTER: [u32; 4] = [46, 100, 492, 312];

/// The numbers change at each beat, and the rest of the page stands still.
#[test]
fn a_beat_changes_only_its_number() {
    let mut line = read("page-main-clock-running");
    let one = drawn("beat-2", &line);
    line["page"]["clock"]["beat"] = json!(3);
    let two = drawn("beat-3", &line);
    let rows = changed(&one, &two);
    assert!(!rows.is_empty());
    assert!(
        rows.iter()
            .all(|y| (LETTER[1]..LETTER[1] + LETTER[3]).contains(y))
    );
    // A number that a player only glances at is not as bright as the count-in.
    assert!(colored(&two, LETTER, look::muted()) > 1000);
}

#[test]
fn a_clock_that_starts_moves_no_row() {
    let mut line = read("page-main-clock-ready");
    let stands = drawn("clock-stands", &line);
    let foot = line["page"]["foot"].clone();
    line = read("page-main-clock-count-in");
    line["page"]["foot"] = foot;
    let counts = drawn("clock-counts", &line);
    // The bar with the level goes, and it is between the letter and the first row.
    let first_row = 440;
    assert!(changed(&stands, &counts).iter().all(|y| *y < first_row));
    assert!(colored(&counts, LETTER, look::text()) > 1000);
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

/// The bar with the level is below the letter of the tuner. Below a beat it would look
/// like the way through the bar.
#[test]
fn the_level_is_away_while_the_clock_runs() {
    const LEVEL: [u32; 4] = [46, 417, 492, 10];
    let stands = drawn("level-stands", &read("page-main-clock-ready"));
    assert!(colored(&stands, LEVEL, look::RULE) > 1000);
    let runs = drawn("level-runs", &read("page-main-clock-running"));
    assert_eq!(colored(&runs, LEVEL, look::RULE), 0);
}
