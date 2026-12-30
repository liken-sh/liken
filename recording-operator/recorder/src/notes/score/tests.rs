use super::*;
use crate::notes::to_hex;
use crate::session::Session;
use crate::session::tests::WITH_INSTRUMENTS;

const SECOND: u64 = 1_000_000_000;
const RATE: u32 = 48_000;

fn synth() -> Instrument {
    Session::parse(WITH_INSTRUMENTS)
        .unwrap()
        .instruments
        .remove(0)
}

fn run(frame: u64) -> Line {
    Line::Run { frame }
}

/// The audio of the tests started when the machine did.
fn anchor(second: u64) -> Line {
    Line::Anchor {
        at: second * SECOND,
        frame: second * u64::from(RATE),
    }
}

fn message(frame: u64, port: &str, bytes: &[u8]) -> Line {
    Line::Message {
        // The first nanosecond of the frame.
        at: (frame * SECOND).div_ceil(RATE.into()),
        port: format!("synth/{port}"),
        bytes: to_hex(bytes),
    }
}

fn keys(frame: u64, bytes: &[u8]) -> Line {
    message(frame, "keys", bytes)
}

/// A finished file, and what it has.
struct Made {
    score: Score,
    file: Vec<u8>,
}

/// The file of these lines, for audio of 10 seconds. The space for tracks in
/// memory changes nothing.
fn score(lines: &[Line]) -> Made {
    let directory = tempfile::tempdir().unwrap();
    let log = directory.path().join("notes.jsonl");
    let lines: Vec<String> = lines
        .iter()
        .map(|line| serde_json::to_string(line).unwrap() + "\n")
        .collect();
    std::fs::write(&log, lines.concat()).unwrap();
    let [made, without, little] = [MOST_KEPT_BYTES, 0, 60].map(|space| {
        let mut file = Vec::new();
        let score = write_with_space(&log, &synth(), RATE, 480_000, &mut file, space).unwrap();
        Made { score, file }
    });
    assert!(made.file == without.file && made.file == little.file);
    made
}

/// Messages with their frames.
type Messages = Vec<(u64, Vec<u8>)>;

/// The names of the tracks and their messages.
fn tracks(made: &Made) -> Vec<(String, Messages)> {
    reader::read(&made.file)
        .into_iter()
        .skip(1)
        .map(|track| {
            assert_eq!(track.end, 480_000, "{} is as long as the audio", track.name);
            (track.name, track.messages)
        })
        .collect()
}

/// `midi-operator` releases all channels when somebody unplugs a keyboard.
#[test]
fn a_release_of_nothing_makes_no_track() {
    let mut lines = vec![run(0), anchor(1), keys(1000, &[0x90, 60, 100])];
    for channel in 0..16 {
        lines.push(keys(2000, &[0xB0 + channel, 64, 0]));
        lines.push(keys(2000, &[0xB0 + channel, 123, 0]));
        lines.push(keys(2000, &[0x80 + channel, 61, 64]));
    }
    lines.push(keys(3000, &[0x93, 62, 100]));
    lines.push(anchor(3));
    let names: Vec<String> = tracks(&score(&lines))
        .into_iter()
        .map(|(name, _)| name)
        .collect();
    assert_eq!(names, ["keys 1: Warm Piano + Soft Strings", "keys 4"]);
}

#[test]
fn each_port_and_channel_has_a_track_with_its_patches() {
    let made = score(&[
        run(0),
        anchor(1),
        keys(1000, &[0x99, 36, 100]),
        keys(2000, &[0x90, 60, 100]),
        message(2500, "panel", &[0xF0, 0x41, 0xF7]),
        message(2600, "panel", &[0xB0, 7, 100]),
        keys(3000, &[0x80, 60, 64]),
        keys(3001, &[0x99, 36, 0]),
        keys(3002, &[0x91, 61, 1]),
        keys(3003, &[0x91, 61, 0]),
        anchor(3),
    ]);
    assert_eq!(
        (made.score.count, made.score.lost, made.score.outside),
        (3, 0, 0)
    );
    assert_eq!(
        tracks(&made),
        [
            (
                "keys 1: Warm Piano + Soft Strings".to_owned(),
                vec![(2000, vec![0x90, 60, 100]), (3000, vec![0x80, 60, 64])]
            ),
            (
                "keys 2".to_owned(),
                vec![(3002, vec![0x91, 61, 1]), (3003, vec![0x91, 61, 0])]
            ),
            (
                "keys 10: Room Kit".to_owned(),
                vec![(1000, vec![0x99, 36, 100]), (3001, vec![0x99, 36, 0])]
            ),
            ("panel".to_owned(), vec![(2500, vec![0xF0, 0x41, 0xF7])]),
            ("panel 1".to_owned(), vec![(2600, vec![0xB0, 7, 100])]),
        ]
    );
}

/// The bass of `midi-operator` sends one after the last note of each bar.
#[test]
fn all_notes_off_with_no_note_on_is_left_out() {
    let (on, off) = ([0x91, 33, 100], [0x81, 33, 0]);
    let made = score(&[
        run(0),
        anchor(1),
        keys(1000, &on),
        keys(2000, &off),
        keys(2000, &[0xB1, 123, 0]),
        keys(3000, &on),
        keys(4000, &[0xB1, 123, 0]),
        anchor(3),
    ]);
    let messages = tracks(&made).remove(0).1;
    let want = [
        (1000, on.to_vec()),
        (2000, off.to_vec()),
        (3000, on.to_vec()),
        (4000, vec![0x81, 33, 64]),
        (4000, vec![0xB1, 123, 0]),
    ];
    assert_eq!(messages, want);
}

#[test]
fn what_is_held_ends_where_nothing_more_is_known() {
    let (on, off) = ([0x90, 60, 100], vec![0x80, 60, 64]);
    let (down, up) = ([0xB0, 64, 127], vec![0xB0, 64, 0]);
    let lost = Line::Lost {
        at: SECOND / 4,
        port: "synth/keys".into(),
    };
    let elsewhere = Line::Lost {
        at: SECOND / 4,
        port: "synth/panel".into(),
    };
    for (name, line, want) in [
        ("a loss", lost, 12_000),
        ("a loss on another port", elsewhere, 480_000),
        ("the next recorder", run(30_000), 30_000),
        ("all notes off", keys(20_000, &[0xB0, 123, 0]), 20_000),
    ] {
        let made = score(&[run(0), anchor(1), keys(100, &on), keys(200, &down), line]);
        let messages = tracks(&made).remove(0).1;
        assert_eq!(messages[2], (want, off.clone()), "after {name}");
        let pedal = messages.iter().find(|(_, message)| *message == up);
        let want = if name == "all notes off" {
            480_000
        } else {
            want
        };
        assert_eq!(pedal, Some(&(want, up.clone())), "after {name}");
    }
}

#[test]
fn only_the_notes_of_the_audio_are_in_the_file() {
    let made = score(&[
        run(0),
        // This recorder saved no audio.
        keys(10, &[0x90, 50, 1]),
        run(48_000),
        keys(47_000, &[0x90, 51, 1]),
        keys(48_500, &[0x90, 51, 0]),
        keys(48_600, &[0x90, 60, 1]),
        anchor(2),
        keys(480_000, &[0x90, 52, 1]),
        Line::Message {
            at: SECOND,
            port: "sampler/keys".into(),
            bytes: "903c64".into(),
        },
        Line::Message {
            at: SECOND,
            port: "synth/keys".into(),
            bytes: "nothing".into(),
        },
    ]);
    assert_eq!((made.score.count, made.score.outside), (1, 3));
    let messages = tracks(&made).remove(0).1;
    let want = [(48_600, vec![0x90, 60, 1]), (480_000, vec![0x80, 60, 64])];
    assert_eq!(messages, want);
}

#[test]
fn a_note_struck_twice_ends_twice() {
    let made = score(&[
        run(0),
        anchor(1),
        keys(1, &[0x90, 60, 1]),
        keys(2, &[0x90, 60, 2]),
        keys(3, &[0x90, 60, 0]),
    ]);
    let ends = tracks(&made).remove(0).1;
    let ends: Vec<u64> = ends[2..].iter().map(|(frame, _)| *frame).collect();
    assert_eq!(ends, [3, 480_000]);
}

#[test]
fn an_instrument_that_nobody_played_has_a_file_without_tracks() {
    let made = score(&[run(0), anchor(1)]);
    assert_eq!((made.score.count, tracks(&made)), (0, vec![]));
}

/// Reads MIDI files by the format's own rules, and not with the writer's
/// code.
pub mod reader {
    pub struct Track {
        pub name: String,
        pub messages: Vec<(u64, Vec<u8>)>,
        pub end: u64,
    }

    struct Bytes<'a>(&'a [u8]);

    impl<'a> Bytes<'a> {
        fn take(&mut self, count: usize) -> &'a [u8] {
            let (taken, rest) = self.0.split_at(count);
            self.0 = rest;
            taken
        }

        fn number(&mut self) -> usize {
            let mut number = 0;
            loop {
                let byte = usize::from(self.take(1)[0]);
                number = number << 7 | byte & 0x7F;
                if byte < 0x80 {
                    return number;
                }
            }
        }
    }

    fn read_track(bytes: &[u8]) -> Track {
        let mut bytes = Bytes(bytes);
        let mut track = Track {
            name: String::new(),
            messages: Vec::new(),
            end: 0,
        };
        while !bytes.0.is_empty() {
            track.end += bytes.number() as u64;
            let status = bytes.take(1)[0];
            match status {
                0xFF => {
                    let kind = bytes.take(1)[0];
                    let length = bytes.number();
                    let data = bytes.take(length);
                    if kind == 3 {
                        track.name = String::from_utf8(data.to_vec()).unwrap();
                    }
                }
                0xF0 | 0xF7 => {
                    let length = bytes.number();
                    let mut message = bytes.take(length).to_vec();
                    if status == 0xF0 {
                        message.insert(0, status);
                    }
                    track.messages.push((track.end, message));
                }
                _ => {
                    let length = if (0xC0..0xE0).contains(&status) { 1 } else { 2 };
                    let message = [&[status], bytes.take(length)].concat();
                    track.messages.push((track.end, message));
                }
            }
        }
        track
    }

    pub fn read(file: &[u8]) -> Vec<Track> {
        let mut bytes = Bytes(file);
        assert_eq!(bytes.take(10), b"MThd\0\0\0\x06\0\x01");
        let count = u16::from_be_bytes(bytes.take(2).try_into().unwrap());
        bytes.take(2);
        let tracks: Vec<Track> = (0..count)
            .map(|_| {
                assert_eq!(bytes.take(4), b"MTrk");
                let length = u32::from_be_bytes(bytes.take(4).try_into().unwrap());
                read_track(bytes.take(length as usize))
            })
            .collect();
        assert!(bytes.0.is_empty());
        tracks
    }
}
