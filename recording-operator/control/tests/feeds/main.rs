//! Runs the feeds against a program in memory, on a clock that only the tests move.
//!
//! The scripts of `testdata/feeds` say what the program does. What the feeds have to know
//! after each step is what the Go feeds knew, which Go wrote down before it went away.

mod observe;
mod program;
mod run;
mod script;

use std::fs::read_to_string;

use run::run;
use script::{Script, plain};

async fn check(feed: &str) {
    let path = format!("{}/testdata/feeds/{feed}.jsonl", env!("CARGO_MANIFEST_DIR"));
    for line in read_to_string(path).unwrap().lines() {
        let mut script: Script = serde_json::from_str(line).unwrap();
        let seen = run(feed, &script).await;
        for (want, seen) in script.want.iter_mut().zip(&seen) {
            plain(&mut want.taken);
            assert_eq!(seen, want, "{feed}: {}", script.name);
        }
        assert_eq!(seen.len(), script.steps.len());
    }
}

#[tokio::test(start_paused = true)]
async fn the_recorder() {
    check("recorder").await;
}

#[tokio::test(start_paused = true)]
async fn the_listener() {
    check("listener").await;
}

#[tokio::test(start_paused = true)]
async fn the_chord_finder() {
    check("chords").await;
}

#[tokio::test(start_paused = true)]
async fn the_tuner() {
    check("tuner").await;
}

#[tokio::test(start_paused = true)]
async fn the_splitter() {
    check("splitter").await;
}

#[tokio::test(start_paused = true)]
async fn the_conductor() {
    check("conductor").await;
}

#[tokio::test(start_paused = true)]
async fn the_player() {
    check("player").await;
}

#[tokio::test(start_paused = true)]
async fn the_sounds_of_an_old_session() {
    check("sounds").await;
}
