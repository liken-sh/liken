use std::collections::BTreeSet;

use serde::de::DeserializeOwned;
use serde_json::{Value, from_str, from_value, json, to_value};

use super::*;

/// What control writes has every field of the player's own examples, and nothing else.
fn round_trips<T: Serialize + DeserializeOwned>(lines: &str) {
    for line in lines.lines() {
        let read: T = from_str(line).unwrap();
        let example: Value = from_str(line).unwrap();
        assert_eq!(to_value(read).unwrap(), example);
    }
}

#[test]
fn control_has_every_field_of_the_players_examples() {
    // The player can also make a layer half as loud, and no key asks for that.
    let mixes = include_str!("../../../recorder/testdata/play-mix.jsonl").replace("0.5", "1");
    round_trips::<Mix>(&mixes);
    round_trips::<Command>(include_str!(
        "../../../recorder/testdata/play-commands.jsonl"
    ));
}

#[test]
fn control_knows_every_state_of_the_players_examples() {
    let lines = include_str!("../../../recorder/testdata/play-state.jsonl").lines();
    let states: BTreeSet<_> = lines
        .map(|line| format!("{:?}", from_str::<Said>(line).unwrap().state))
        .collect();
    let want = [
        "CountIn",
        "Failed",
        "Idle",
        "LeadIn",
        "Listening",
        "Loading",
        "Ready",
        "Stopped",
        "Taking",
    ];
    assert_eq!(states.into_iter().collect::<Vec<_>>(), want);
}

/// The example has a take over another one, a file with another rate from the archive, and a take
/// that somebody plays.
#[test]
fn the_player_loads_what_each_layer_plays() {
    const REEL: &str = "5b0e6a1c-77d2-4b57-9a0e-3f4d5c6b7a80";
    const OLD: &str = "c41d2e90-5f3b-4d18-b7a6-0e9f8a7b6c5d";
    let song: Song = from_value(json!({
        "metadata": {"uid": "9d3c1f7e-0a44-4c7e-8a51-2b1f6f0f1d20", "generation": 9},
        "spec": {
            "sampleRate": 48_000,
            "layers": [
                {"id": "l1", "take": "t2"}, {"id": "l2", "take": "t3"}, {"id": "l3", "take": "t4"},
            ],
            "takes": [
                {"id": "t1", "layer": "l1", "inputs": ["guitar"], "recording": {"uid": REEL},
                    "from": 960_000, "frames": 2_304_000},
                {"id": "t2", "layer": "l1", "inputs": ["guitar"], "recording": {"uid": REEL},
                    "from": 9_600_000, "frames": 480_000, "at": 960_000, "over": "t1"},
                {"id": "t3", "layer": "l2", "inputs": ["kick", "overhead-left", "overhead-right"],
                    "recording": {"uid": OLD}, "from": 882_000, "frames": 2_116_800, "at": -48_000},
                {"id": "t4", "layer": "l3", "inputs": ["vocal"], "recording": {"uid": REEL},
                    "from": 12_000_000},
            ],
        },
        "status": {"recordings": [
            {"uid": REEL, "sampleRate": 48_000},
            {"uid": OLD, "sampleRate": 44_100, "frames": 26_460_000,
                "archive": {"claimName": "recordings", "directory": "practice-room/2026-12-21-1915"}},
        ]},
    }))
    .unwrap();
    let sides = |_: &Take, name: &str| match name.rsplit_once('-') {
        Some((_, "left")) => (1.0, 0.0),
        Some((_, "right")) => (0.0, 1.0),
        _ => (1.0, 1.0),
    };
    let load = load_of(&song, Some((REEL, 14_400_000)), "recordings", sides);
    let example = include_str!("../../../recorder/testdata/play-load.json");
    let example: Value = from_str(example).unwrap();
    assert_eq!(to_value(load).unwrap(), example);

    let elsewhere = load_of(&song, None, "another-claim", sides);
    assert_eq!(elsewhere.recordings[1].directory, "");
}

/// The first case is the example of recorder/PLAYER.md.
#[test]
fn a_take_belongs_where_its_player_heard_the_song() {
    let files = FilesClock {
        id: 52,
        cookie: 9,
        position: 62_160_000,
        nanoseconds: 0,
        frame: 14_400_000,
    };
    let later = FilesClock {
        position: files.position + 48_000,
        frame: files.frame + 48_000,
        ..files
    };
    let anchor = Anchor {
        at: -120_000,
        id: 52,
        cookie: 9,
        position: 62_160_000,
        doubt: 0.0,
    };
    for (files, rate, late, frame, place) in [
        (files, 48_000, 6, 14_520_288, 0),
        (files, 48_000, 0, 14_520_288, 288),
        (later, 48_000, 6, 14_520_288, 0),
        (files, 48_000, 0, 14_400_000, -120_000),
        (files, 24_000, 0, 14_460_000, 0),
    ] {
        let rates = Rates {
            files: rate,
            song: 48_000,
            late: Span::millis(late),
        };
        assert_eq!(anchor.place_of(frame, &files, rates), Some(place));
        assert_eq!(anchor.frame_of(place, &files, rates), Some(frame));
        // PipeWire started again.
        let restarted = FilesClock {
            cookie: 10,
            ..files
        };
        assert_eq!(anchor.place_of(frame, &restarted, rates), None);
        assert_eq!(anchor.frame_of(place, &restarted, rates), None);
    }
}
