//! Which notes of a listener's lines press a key. Moments are in milliseconds from the start,
//! and the listener's clock is five seconds ahead.

use std::collections::BTreeMap;

use serde_json::json;

use super::*;
use crate::keys::{KeyPress, name_of};
use crate::recorder::mapped;
use crate::room::notebook::{Note, Notes, PortNotes};
use crate::time::{Span, Time};

const SPACE: u8 = 40;
const ENTER: u8 = 41;
const PATTERN: u8 = 39;
const FORM: u8 = 37;
const BEAT: u8 = 38;
const ESC: u8 = 36;
const NO_KEY: u8 = 60;

/// A line of the listener: when it was made, when it arrives, and its channel with the notes.
type Line = (i64, i64, i64, Vec<Note>);

fn began() -> Time {
    Time::from_nanoseconds(1_798_000_000_000_000_000)
}

fn at(moment: i64) -> Time {
    began() + Span::millis(moment)
}

fn there(moment: i64) -> f64 {
    crate::numbers::real(moment + 5000)
}

fn struck(number: u8, velocity: u8, moment: i64) -> Note {
    (number, velocity, there(moment), None)
}

fn over(note: Note, moment: i64) -> Note {
    (note.0, note.1, note.2, Some(there(moment)))
}

/// A line of the pads that arrives after 5 ms.
fn drums(made: i64, notes: Vec<Note>) -> Line {
    (made, made + 5, 10, notes)
}

/// The first line of a connection.
fn first() -> Line {
    drums(0, vec![])
}

fn space() -> Note {
    struck(SPACE, 90, 1000)
}

/// Another port plays the same channel, and its notes are no keys.
fn heard((made, _, channel, notes): &Line) -> Notes {
    let port = |name: &str, channel: i64, notes: &[Note]| -> PortNotes {
        let channels = json!([{"channel": channel, "notes": notes}]);
        serde_json::from_value(json!({"name": name, "connected": true, "channels": channels}))
            .unwrap()
    };
    Notes {
        now: there(*made),
        ports: vec![
            port("other", 10, &[struck(ENTER, 127, *made)]),
            port("keys", *channel, notes),
        ],
    }
}

fn wired(codes: BTreeMap<i64, u16>) -> PadReader {
    let wiring = PadWiring {
        port: "keys".into(),
        channel: 10,
        plays: vec![],
        codes,
    };
    PadReader::new(Some(wiring), at(-3_600_000))
}

/// The pads of a new `Recorder`, and one more that leaves a page.
fn usual() -> PadReader {
    let pads = mapped(&recording::Pads::default());
    let codes = pads
        .iter()
        .map(|pad| (pad.note, code_of(&pad.key).unwrap()));
    wired(
        codes
            .chain([(ESC.into(), code_of("esc").unwrap())])
            .collect(),
    )
}

fn say(press: &KeyPress) -> String {
    let moment = (press.at - began()).as_nanoseconds() / 1_000_000;
    format!("{} at {moment}", name_of(press.code))
}

/// What a connection brings: the keys, and the notes that are left for the screen or the reason
/// why the connection has to begin again.
struct Read {
    keys: String,
    music: Result<Vec<Note>, String>,
}

/// Reads the lines as `control` does, which asks for the open hits when they have settled.
fn read(lines: &[Line]) -> Read {
    let mut reader = usual();
    reader.asks(began());
    let (mut keys, mut music, mut opened) = (vec![], Ok(vec![]), None);
    for line in lines {
        let now = at(line.1);
        if let Some(settled) = opened.map(|opened: Time| opened + SETTLED)
            && settled < now
        {
            keys.extend(reader.settle(settled).iter().map(say));
            opened = None;
        }
        let mut notes = heard(line);
        match reader.hear(&mut notes, now) {
            Ok(hits) => keys.extend(hits.iter().map(say)),
            Err(why) => {
                music = Err(why);
                break;
            }
        }
        music = Ok(notes.ports[1].channels[0].notes.clone());
        opened = reader.is_open().then(|| opened.unwrap_or(now));
    }
    if let Some(opened) = opened {
        keys.extend(reader.settle(opened + SETTLED).iter().map(say));
    }
    Read {
        keys: keys.join(", "),
        music,
    }
}

#[test]
fn a_hit_presses_its_key_once() {
    let (soft_enter, neighbor) = (struck(ENTER, 20, 1000), struck(SPACE, 110, 1002));
    let again = |moment| drums(moment + 10, vec![struck(SPACE, 90, moment)]);
    let cases: [(&str, Vec<Line>, &str); 24] = [
        ("a hit", vec![drums(1010, vec![space()])], "space at 1005"),
        (
            "a hit that is over in its first line",
            vec![drums(1010, vec![over(space(), 1008)])],
            "space at 1005",
        ),
        (
            "a pad that somebody holds",
            vec![
                drums(1010, vec![space()]),
                drums(2010, vec![space()]),
                drums(3010, vec![space()]),
                drums(3500, vec![over(space(), 3490)]),
            ],
            "space at 1005",
        ),
        (
            "the same line twice",
            vec![
                drums(1010, vec![over(space(), 1008)]),
                drums(1010, vec![over(space(), 1008)]),
            ],
            "space at 1005",
        ),
        (
            "two hits",
            vec![
                drums(1010, vec![space()]),
                drums(1810, vec![over(space(), 1100), struck(SPACE, 90, 1800)]),
            ],
            "space at 1005, space at 1805",
        ),
        (
            "a pad that bounces",
            vec![
                drums(1010, vec![space()]),
                drums(1050, vec![over(space(), 1020), struck(SPACE, 60, 1050)]),
            ],
            "space at 1005",
        ),
        (
            "a roll",
            vec![
                drums(1010, vec![space()]),
                again(1200),
                again(1800),
                again(2400),
            ],
            "space at 1005",
        ),
        (
            "two quick hits of the pad that opens the songs",
            vec![
                drums(1010, vec![struck(ENTER, 90, 1000)]),
                drums(1210, vec![struck(ENTER, 90, 1200)]),
            ],
            "enter at 1005",
        ),
        (
            "two quick hits of the pad that leaves a page",
            vec![
                drums(1010, vec![struck(ESC, 90, 1000)]),
                drums(1210, vec![struck(ESC, 90, 1200)]),
            ],
            "esc at 1005",
        ),
        (
            "two quick hits of a key that can come again",
            vec![
                drums(1010, vec![struck(PATTERN, 90, 1000)]),
                drums(1210, vec![struck(PATTERN, 90, 1200)]),
            ],
            "] at 1005, ] at 1205",
        ),
        (
            "two pads in one line",
            vec![drums(
                1100,
                vec![
                    struck(PATTERN, 90, 1090),
                    over(struck(FORM, 90, 1000), 1080),
                ],
            )],
            "\\ at 1005, ] at 1095",
        ),
        (
            "neighbors that sound along",
            vec![drums(
                1010,
                vec![
                    soft_enter,
                    struck(SPACE, 90, 1004),
                    struck(PATTERN, 15, 1005),
                ],
            )],
            "space at 1009",
        ),
        (
            "a neighbor that comes first",
            vec![
                drums(1000, vec![soft_enter]),
                drums(1020, vec![soft_enter, neighbor]),
            ],
            "space at 1007",
        ),
        (
            "a neighbor that comes first, and a hit whose line waited",
            vec![
                drums(1000, vec![soft_enter]),
                (1003, 1035, 10, vec![soft_enter, neighbor]),
            ],
            "space at 1007",
        ),
        (
            "a neighbor in the next line",
            vec![
                drums(1010, vec![space()]),
                drums(1030, vec![space(), struck(ENTER, 100, 1020)]),
            ],
            "space at 1005",
        ),
        (
            "a harder hit after the first one counted",
            vec![
                drums(1000, vec![soft_enter]),
                drums(1020, vec![soft_enter, struck(SPACE, 110, 1015)]),
            ],
            "enter at 1005",
        ),
        (
            "a harder hit of a pad without a key",
            vec![drums(
                1010,
                vec![struck(SPACE, 20, 1000), struck(NO_KEY, 90, 1001)],
            )],
            "",
        ),
        (
            "a pad without a key",
            vec![drums(1010, vec![struck(NO_KEY, 90, 1000)])],
            "",
        ),
        ("another channel", vec![(1010, 1015, 1, vec![space()])], ""),
        (
            "a pad that was down before",
            vec![
                drums(10, vec![struck(SPACE, 90, -500)]),
                drums(1010, vec![struck(SPACE, 90, -500)]),
            ],
            "",
        ),
        (
            "a hit right after the connection",
            vec![drums(30, vec![struck(SPACE, 90, 9)])],
            "",
        ),
        (
            "a line that waited a little",
            vec![(1010, 1900, 10, vec![space()])],
            "space at 1005",
        ),
        (
            "a line that waited a second",
            vec![(1010, 2010, 10, vec![space()])],
            "",
        ),
        (
            "lines that come together after an outage",
            vec![
                (1010, 3300, 10, vec![space()]),
                (2010, 3300, 10, vec![space()]),
                (
                    3290,
                    3300,
                    10,
                    vec![over(space(), 1500), struck(PATTERN, 90, 3280)],
                ),
            ],
            "] at 3285",
        ),
    ];
    for (what, mut lines, keys) in cases {
        lines.insert(0, first());
        let read = read(&lines);
        assert_eq!(read.keys, keys, "{what}");
        assert!(read.music.is_ok(), "{what}: {:?}", read.music);
    }
}

/// The tempo comes from the moments of the hits, not from those of the lines.
#[test]
fn a_beat_has_the_time_of_its_hit() {
    let late = [5, 19, 60, 2, 33].iter().zip(0..);
    let taps = late.map(|(late, beat)| {
        let moment = 1000 + beat * 500;
        let notes = vec![struck(BEAT, 90, moment)];
        (moment, moment + 5 + late, 10, notes)
    });
    let lines: Vec<_> = std::iter::once(first()).chain(taps).collect();
    let want = "b at 1005, b at 1505, b at 2005, b at 2505, b at 3005";
    assert_eq!(read(&lines).keys, want);
}

#[test]
fn a_note_without_a_key_is_music() {
    let music = struck(NO_KEY, 80, 1002);
    let notes = vec![space(), music, over(struck(PATTERN, 90, 900), 950)];
    assert_eq!(read(&[first(), drums(1010, notes)]).music, Ok(vec![music]));
}

#[test]
fn a_connection_without_a_known_clock_begins_again() {
    let slow = [(10, 2500, 10, vec![]), (1010, 2500, 10, vec![space()])];
    let back_in_time = [first(), (1010, 400, 10, vec![space()])];
    for (lines, reason) in [(slow, "too long"), (back_in_time, "another one")] {
        let read = read(&lines);
        assert_eq!(read.keys, "");
        assert!(read.music.unwrap_err().contains(reason));
    }
}

/// A roll that starts a session must not end it, also when the connection broke in the middle.
#[test]
fn a_roll_presses_the_space_bar_once() {
    let cases: [(&str, u8, &[i64], &str); 4] = [
        (
            "a roll over the outage",
            SPACE,
            &[800, 1100, 1400, 1700, 2000, 2300],
            "space at 805",
        ),
        (
            "a roll that began in the outage",
            SPACE,
            &[1490, 1790, 2090, 2390],
            "",
        ),
        (
            "a hit after a rest",
            SPACE,
            &[800, 1100, 1400, 2300],
            "space at 805, space at 2305",
        ),
        (
            "a key that can come again",
            PATTERN,
            &[800, 1700],
            "] at 805, ] at 1705",
        ),
    ];
    for (what, pad, hits, want) in cases {
        let (mut reader, mut keys) = (usual(), vec![]);
        for made in (0..2500).step_by(10) {
            if (1201..1500).contains(&made) {
                continue;
            }
            if made == 0 || made == 1500 {
                reader.asks(at(made));
            }
            let new = hits.iter().filter(|hit| (made - 9..=made).contains(*hit));
            let notes = new.map(|hit| over(struck(pad, 90, *hit), *hit)).collect();
            let now = at(made + 5);
            let pressed = reader.hear(&mut heard(&drums(made, notes)), now).unwrap();
            keys.extend(pressed.iter().map(say));
            keys.extend(reader.settle(now + SETTLED).iter().map(say));
        }
        assert_eq!(keys.join(", "), want, "{what}");
    }
}

#[test]
fn a_roll_counts_once_only_for_a_key_that_ends_deletes_or_leaves_something() {
    let once = [
        "space",
        "enter",
        "esc",
        "backspace",
        "delete",
        "x",
        "j",
        "l",
    ];
    let again = ["b", "left", "down", "=", "]", "m"];
    let counts = once.map(|key| (key, 1)).into_iter();
    for (key, want) in counts.chain(again.map(|key| (key, 8))) {
        let mut reader = wired([(50, code_of(key).unwrap())].into());
        reader.asks(began());
        reader.hear(&mut heard(&first()), at(5)).unwrap();
        let mut presses = 0;
        for made in (1125..).step_by(125).take(8) {
            let line = drums(made, vec![struck(50, 90, made)]);
            presses += reader.hear(&mut heard(&line), at(line.1)).unwrap().len();
            presses += usize::from(reader.settle(at(line.1) + SETTLED).is_some());
        }
        assert_eq!(presses, want, "{key}");
    }
}
