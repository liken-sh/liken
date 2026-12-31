use std::sync::Arc;

use serde_json::{Value, from_value, json};

use super::*;

/// A room whose session belongs to a song, and in which nobody does anything.
struct Room {
    pages: Pages,
    facts: Facts,
}

impl Room {
    fn new(song: &str) -> Self {
        let mut facts = Facts {
            now: Time::from_nanoseconds(1_797_898_502_000_000_000),
            ..Facts::default()
        };
        let session: Value = json!({
            "metadata": {"name": "practice-now", "uid": "5b0e"}, "spec": {"song": song},
        });
        facts.room.shown = Some(Arc::new(from_value(session).unwrap()));
        Self {
            pages: Pages::default(),
            facts,
        }
    }

    /// Lets some minutes go by, with one level of a track.
    fn wait(&mut self, minutes: i64, track: &str, peak: f64) {
        self.facts.levels = vec![Level {
            name: track.into(),
            peak,
        }];
        for _ in 0..minutes * 60 {
            self.facts.now = self.facts.now + Span::seconds(1);
            self.facts.levels_at = self.facts.now;
            let levels = self.facts.levels.clone();
            self.pages.end_idle(&self.facts, &levels);
        }
    }

    fn stops(&self) -> usize {
        self.pages.effects.len()
    }
}

#[test]
fn a_forgotten_song_ends_once() {
    let mut room = Room::new("harbor-lights");
    room.wait(29, "vocal", -46.0);
    assert_eq!(room.stops(), 0);
    room.wait(60, "vocal", -46.0);
    let stop = Effect::StopRecording {
        name: "practice-now".into(),
        uid: "5b0e".into(),
    };
    assert_eq!(room.pages.effects, [stop]);
    let complaint = "Recording stopped after 30 minutes without playing";
    assert_eq!(room.pages.complaint, complaint);
}

#[test]
fn a_song_goes_on_while_somebody_is_there() {
    let mut room = Room::new("harbor-lights");
    room.wait(20, "vocal", -70.0);
    room.wait(1, "vocal", -45.0);
    room.wait(20, "vocal", -70.0);
    room.pages.idle.use_now(room.facts.now);
    room.wait(20, "vocal", -70.0);
    assert_eq!(room.stops(), 0);
}

/// The drums of a Sequencer play without anybody.
#[test]
fn a_sequencer_is_nobody() {
    for (is_sequencer, stops) in [(true, 1), (false, 0)] {
        let mut room = Room::new("harbor-lights");
        if is_sequencer {
            room.facts.clock.by_sequencers = vec!["overhead".into()];
        }
        room.wait(31, "overhead", -12.0);
        assert_eq!(room.stops(), stops);
    }
}

#[test]
fn a_session_without_a_song_never_ends_here() {
    let mut room = Room::new("");
    room.wait(120, "vocal", -70.0);
    assert_eq!(room.stops(), 0);
}

/// Somebody can be playing then.
#[test]
fn a_song_goes_on_while_nobody_knows_the_levels() {
    let mut room = Room::new("harbor-lights");
    for _ in 0..7200 {
        room.facts.now = room.facts.now + Span::seconds(1);
        room.pages.end_idle(&room.facts, &[]);
    }
    assert_eq!(room.stops(), 0);
}

#[test]
fn a_stop_that_failed_comes_again_after_a_minute() {
    let mut room = Room::new("harbor-lights");
    room.wait(31, "vocal", -70.0);
    room.pages
        .stopping_failed(&room.facts, "5b0e", "Can't reach the cluster");
    assert_eq!(room.pages.complaint, "Can't reach the cluster");
    room.wait(2, "vocal", -70.0);
    assert_eq!(room.stops(), 2);
}
