//! What no picture has: the keys for the chords, and whether nobody plays.

use serde_json::json;

use crate::room::notebook::{Notebook, Notes, PastNote, milliseconds};
use crate::time::{Span, Time};

const BEGAN: Time = Time::from_nanoseconds(1_798_660_800_000_000_000);

fn seconds(count: i64) -> Span {
    Time::from_nanoseconds(count * 1_000_000_000) - Time::from_nanoseconds(0)
}

fn line(now: f64, ports: &[serde_json::Value]) -> Notes {
    let line = json!({"now": now, "ports": ports});
    serde_json::from_value(line).expect("the line parses")
}

#[test]
fn the_notes_that_count_for_a_chord() {
    for (name, channel, ago, want) in [
        ("a note", 1, 1, 1),
        ("the drums", 10, 1, 0),
        ("half a bar of 32 beats at 40", 1, 24, 1),
        ("long ago", 1, 31, 0),
    ] {
        let mut book = Notebook::new(BEGAN);
        let now = BEGAN + seconds(60);
        let past = |channel, key, start: i64, end: i64| PastNote {
            port: "keys".into(),
            channel,
            note: (
                key,
                80,
                milliseconds(seconds(start)),
                Some(milliseconds(seconds(end))),
            ),
        };
        book.remember(past(channel, 60, 0, 60 - ago), now - seconds(ago));
        // The next note makes room.
        book.remember(past(1, 76, 59, 60), now);
        assert_eq!(book.keys_played(now).len() - 1, want, "{name}");
    }
}

#[test]
fn a_key_that_is_down_sounds_until_now() {
    let mut book = Notebook::new(BEGAN);
    let now = BEGAN + seconds(1);
    let keys = json!({"name": "keys", "connected": true, "channels": [
        {"channel": 1, "notes": [[60, 80, 500, null]]}]});
    book.hear(line(1000.0, &[keys]), now);
    let played = book.keys_played(now);
    assert_eq!(played.len(), 1);
    assert!(played[0].down);
    assert_eq!((played[0].key, played[0].end), (60, now));
}

#[test]
fn a_keyboard_that_nobody_touches() {
    let port = |name, connected| json!({"name": name, "connected": connected});
    let on = vec![port("keys", true), port("stage", true)];
    let off = vec![port("keys", true), port("stage", false)];
    let mut played = on.clone();
    played[1]["channels"] = json!([{"channel": 1, "notes": [[60, 0, 1, null]]}]);
    let cases: [(&str, &[&Vec<_>], &[&str], bool); 8] = [
        ("before the first line", &[], &["keys"], false),
        ("right after the first line", &[&on], &["keys"], false),
        ("after a while", &[&on, &on], &["keys", "stage"], true),
        ("an instrument without a keyboard", &[&on, &on], &[], false),
        ("one of two is off", &[&on, &off], &["keys", "stage"], false),
        (
            "one of two came back",
            &[&on, &off, &on],
            &["keys", "stage"],
            false,
        ),
        ("somebody plays", &[&on, &played], &["stage"], false),
        (
            "somebody plays another instrument",
            &[&on, &played],
            &["keys"],
            true,
        ),
    ];
    for (name, lines, ports, want) in cases {
        let ports: Vec<String> = ports.iter().map(|&port| port.into()).collect();
        let mut now = BEGAN;
        let mut book = Notebook::new(now);
        for ports in lines {
            now = now + seconds(10);
            book.hear(line(0.0, ports), now);
        }
        assert_eq!(book.is_untouched(&ports, now), want, "{name}");
        book.close(now);
        let later = now + seconds(10);
        assert!(
            !book.is_untouched(&ports, later),
            "{name}, without the listener"
        );
    }
}
