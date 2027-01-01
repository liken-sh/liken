//! What a part hears of a clock.

use std::cell::RefCell;
use std::rc::Rc;

use chord::Chord;
use clock::room::{Room, Script, bytes};
use clock::{
    BAR_UNKNOWN, LoopBar, LoopChord, MILLISECOND, NOT_RUNNING, Notes, Part, Song,
    TICKS_PER_QUARTER_NOTE, Time,
};

const INTERVAL: Time = 20 * MILLISECOND;
const SECOND: Time = 1000 * MILLISECOND;

type Pages = Rc<RefCell<Vec<String>>>;

/// Writes down what the follower tells it. It plays a short note on each beat, half a tick
/// late.
#[derive(Default)]
struct Diary {
    pages: Pages,
    late: bool, // The note of this beat is still to come.
    sounds: bool,
}

const KEY: u8 = 60;

impl Diary {
    fn note(&self, at: Time, what: &str) {
        self.pages
            .borrow_mut()
            .push(format!("{} {what}", at / MILLISECOND));
    }
}

impl Part for Diary {
    fn overdue(&mut self, song: &Song, _: &mut Notes) {
        if self.late {
            self.note(song.now, "overdue");
            self.late = false;
        }
    }

    fn bar(&mut self, song: &Song, _: &mut Notes) {
        self.note(
            song.now,
            &format!("bar {} of {}/{}", song.bar_number, song.beats, song.unit),
        );
    }

    fn tick(&mut self, song: &Song, _: &mut Notes) {
        self.late = song.position % TICKS_PER_QUARTER_NOTE == 0;
    }

    fn due(&self, song: &Song) -> Option<Time> {
        self.late.then(|| song.at(1 << 15))
    }

    fn wake(&mut self, song: &Song, notes: &mut Notes) {
        if self.due(song).is_some_and(|due| due <= song.now) {
            self.note(song.now, &format!("wake at {}", song.position));
            (self.late, self.sounds) = (false, true);
            notes.begin(KEY, 90);
            notes.send();
        }
    }

    fn stop(&mut self, song: &Song, notes: &mut Notes) {
        self.late = false;
        if std::mem::take(&mut self.sounds) {
            notes.end(KEY);
            notes.send();
        }
        if song.running {
            self.note(song.now, "stop");
        }
    }

    fn program(&mut self, number: usize) {
        self.pages.borrow_mut().push(format!("program {number}"));
    }

    fn control(&mut self, controller: u8, value: u8) {
        self.pages
            .borrow_mut()
            .push(format!("control {controller} {value}"));
    }

    fn quarter_notes_per_minute(&self) -> i64 {
        125
    }

    /// Writes down the key, or what the song says of the chords: 0x80 and the tick of the
    /// bar ask for the chord then and the next one, and 0xFF asks for the bar of a pattern
    /// of 4.
    fn hear(&mut self, song: &Song, _: &mut Notes, from: &str, at: Time, byte: u8) {
        let name = |numbers: Option<[u8; 5]>| match numbers.and_then(Chord::from_numbers) {
            Some(chord) => chord.to_string(),
            None => "-".into(),
        };
        let position = i64::from(byte & 0x7F);
        match byte {
            0xFF => self.note(at, &format!("bar {} of the pattern", song.pattern_bar(4))),
            0x80.. => self.note(
                at,
                &format!(
                    "{} {}",
                    name(song.chord_at(position)),
                    name(song.chord_after(position))
                ),
            ),
            key => self.note(at, &format!("{from} {key}")),
        }
    }
}

/// Plays a script, and returns what the diary has, and the story of the room.
fn play(write: impl FnOnce(&mut Script)) -> (Vec<String>, String) {
    let mut script = Script::default();
    write(&mut script);
    let diary = Diary::default();
    let pages = diary.pages.clone();
    let story = Room::play(script, diary, 3);
    (pages.take(), story)
}

fn marker(script: &mut Script, number: i64) {
    script.clock(&[
        0xF0,
        0x7F,
        0x7F,
        3,
        1,
        (number & 0x7F) as u8,
        (number >> 7 & 0x7F) as u8,
        0xF7,
    ]);
}

/// Sends the message about a bar with some chords, such as "Am" or "C G".
fn chords(script: &mut Script, bar: i64, place: i64, length: i64, round: i64, names: &str) {
    let mut said = LoopBar {
        bar,
        place,
        length,
        round,
        ..LoopBar::default()
    };
    for ((chord, name), beat) in said.chords.iter_mut().zip(names.split(' ')).zip([1, 3]) {
        *chord = LoopChord {
            beat,
            numbers: name.parse::<Chord>().unwrap().numbers(),
        };
    }
    script.clock(&said.message());
}

fn ask(script: &mut Script, position: u8) {
    script.other("chords", &[0x80 | position]);
}

/// Leaves out the pages about bars, notes, and stops.
fn answers(pages: &[String]) -> Vec<&str> {
    let told = pages.iter().map(|page| page.split_once(' ').unwrap().1);
    told.filter(|page| {
        !["bar ", "wake", "stop", "overdue"]
            .iter()
            .any(|word| page.starts_with(word))
            || page.ends_with("pattern")
    })
    .collect()
}

#[test]
fn a_part_on_the_clock() {
    let (pages, story) = play(|s| {
        s.clock(&bytes("F0 7F 7F 03 02 04 01 02 18 08 F7")); // a meter of 1/4
        marker(s, 0);
        s.ticks(24, INTERVAL);
        s.clock(&[0xC4, 7]);
        s.ticks(25, INTERVAL); // Without a Bar Marker, the bars go on.
        s.clock(&[0xFC]);
        s.ticks(1, INTERVAL);
    });
    assert_eq!(
        pages,
        [
            "0 bar 0 of 1/4",
            "10 wake at 1",
            "program 8",
            "480 bar 1 of 1/4",
            "490 wake at 1",
            "960 bar 2 of 1/4",
            "970 wake at 1",
            "980 stop"
        ]
    );
    assert_eq!(
        story,
        "> 10000000 92 3C 5A\n> 490000000 92 3C 5A\n> 970000000 92 3C 5A\n> 980000000 82 3C 00\n"
    );
}

/// The tempo rises, and the next tick is there before the note.
#[test]
fn a_tick_before_what_was_due() {
    let (pages, _) = play(|s| {
        marker(s, 1);
        s.ticks(1, INTERVAL / 4);
        s.clock(&[0xF8]);
    });
    assert_eq!(pages, ["0 bar 1 of 4/4", "5 overdue", "5 stop"]);
}

#[test]
fn another_input() {
    let (pages, _) = play(|s| {
        s.other("chords", &[1]); // The clock stands still.
        s.wait(SECOND);
        marker(s, 1);
        s.ticks(1, 5 * MILLISECOND);
        s.other("chords", &[2, 3]);
        s.wait(SECOND);
        s.other("drums", &[4]);
    });
    // The clock said nothing for half a second, and then looked again.
    assert_eq!(
        pages,
        [
            "0 chords 1",
            "1000 bar 1 of 4/4",
            "1005 chords 2",
            "1005 chords 3",
            "1010 wake at 1",
            "1530 stop",
            "2005 drums 4"
        ]
    );
}

/// A keyboard or other drums can have a clock and programs of their own.
#[test]
fn a_clock_on_another_input_moves_nothing() {
    let song = |s: &mut Script, other: &[u8]| {
        marker(s, 1);
        s.ticks(30, INTERVAL);
        for name in ["chords", "drums"] {
            s.other(name, other);
        }
        s.ticks(30, INTERVAL);
    };
    let (quiet, _) = play(|s| song(s, &[]));
    let (pages, _) = play(|s| {
        // Ticks, Start, a Bar Marker, Program Change, Control Change, and Stop.
        song(
            s,
            &bytes("F8 F8 FA F0 7F 7F 03 01 07 00 F7 F8 C2 07 B2 03 02 FC"),
        );
    });
    let moved = ["bar ", "wake", "stop", "overdue", "program", "control"];
    let of_the_song = |page: &&String| {
        let what = page.split_once(' ').unwrap().1;
        let is_answer = what.ends_with("pattern");
        !is_answer
            && moved
                .iter()
                .any(|word| what.starts_with(word) || page.starts_with(word))
    };
    let pages: Vec<&String> = pages.iter().filter(of_the_song).collect();
    assert_eq!(pages, quiet.iter().collect::<Vec<_>>());
}

/// The sender stood still, and its next tick is almost half a second late.
#[test]
fn a_late_tick_keeps_the_part_in_its_place() {
    let (pages, _) = play(|s| {
        marker(s, 1);
        s.ticks(3, INTERVAL);
        s.wait(499 * MILLISECOND);
        s.ticks(22, INTERVAL);
    });
    assert_eq!(
        pages,
        [
            "0 bar 1 of 4/4",
            "10 wake at 1",
            "989 wake at 25",
            "999 stop"
        ]
    );
}

/// The sender was killed in the middle of a note. A slow clock doesn't keep the note much
/// longer than a fast one.
#[test]
fn a_part_ends_soon_after_its_sender() {
    for (tick, silence) in [(10, 520), (25, 535), (100, 610), (400, 610)] {
        let (pages, _) = play(|s| {
            marker(s, 1);
            s.ticks(2, tick * MILLISECOND);
            s.clock(&[0xF8]);
            s.wait(SECOND);
        });
        assert_eq!(
            pages.last(),
            Some(&format!("{} stop", 2 * tick + silence)),
            "a tick of {tick} ms"
        );
    }
}

/// A keyboard sends the pressure of a key all the time. The note ends as soon as without it.
#[test]
fn a_busy_input_keeps_no_part_going() {
    for apart in [3, 9, 200] {
        let (pages, _) = play(|s| {
            marker(s, 1);
            s.ticks(3, 10 * MILLISECOND);
            for _ in 0..SECOND / (apart * MILLISECOND) {
                s.other("chords", &[0xD0, 64]);
                s.wait(apart * MILLISECOND);
            }
        });
        let stop = pages.iter().find(|page| page.ends_with(" stop")).unwrap();
        assert_eq!(stop, "540 stop", "every {apart} ms");
    }
}

#[test]
fn the_end_of_an_input() {
    for (script, want) in [
        ("c.", "= \"reading the clock: EOF\"\n"),
        (
            "f\nc F0 7F 7F 03 01 01 00 F7\nt 20000000 1",
            "= \"sending notes to the output: no such device\"\n",
        ),
    ] {
        let story = Room::play(Script::read(script), Diary::default(), 3);
        assert!(story.ends_with(want), "{story}");
    }
}

/// The messages of a clock that nobody expects. The recordings of the drums have more.
#[test]
fn messages_that_say_nothing() {
    let (pages, _) = play(|s| {
        s.clock(&bytes("FE F7 05 90 3C 64 F0 01 F7 C4 F7 07"));
        s.clock(&[&[0xF0][..], &[0; 40], &[0xF7]].concat());
        s.clock(&bytes("F0 7F 7F 03 02 06 04 02 18 08 03 03 F7")); // several meters in one bar
        marker(s, BAR_UNKNOWN);
        s.ticks(1, INTERVAL);
        marker(s, BAR_UNKNOWN);
        s.ticks(1, INTERVAL);
        marker(s, NOT_RUNNING);
    });
    assert_eq!(
        pages,
        [
            "0 bar 1 of 0/0",
            "10 wake at 1",
            "20 bar 2 of 0/0",
            "30 wake at 1",
            "40 stop"
        ]
    );
}

/// A program can begin just before a bar that nobody described.
#[test]
fn a_message_about_another_bar_says_nothing_about_this_one() {
    let (pages, _) = play(|s| {
        chords(s, 9, 1, 4, 0, "Am F");
        marker(s, 5);
        s.ticks(1, INTERVAL);
        ask(s, 0);
    });
    assert_eq!(answers(&pages), ["- -"]);
}

#[test]
fn the_chords_of_now_and_next() {
    let (pages, _) = play(|s| {
        marker(s, 0);
        s.ticks(73, INTERVAL);
        chords(s, 1, 1, 2, 0, "Am");
        ask(s, 72); // in the count-in
        s.ticks(11, INTERVAL);
        chords(s, 2, 2, 2, 0, "C G");
        s.ticks(12, INTERVAL);
        marker(s, 1);
        s.ticks(1, INTERVAL);
        ask(s, 0);
        s.ticks(95, INTERVAL);
        marker(s, 2);
        s.ticks(1, INTERVAL);
        ask(s, 0);
        ask(s, 47); // just before the middle
        ask(s, 48); // in the middle, when the next bar is unknown
        chords(s, 3, 1, 2, 1, "Am");
        ask(s, 48);
        chords(s, 2, 2, 2, 0, "F"); // a correction
        ask(s, 48);
        s.clock(
            &LoopBar {
                bar: 2,
                ..LoopBar::default()
            }
            .message(),
        );
        s.clock(
            &LoopBar {
                bar: 3,
                ..LoopBar::default()
            }
            .message(),
        );
        ask(s, 48); // after the loop went away
    });
    assert_eq!(
        answers(&pages),
        ["- Am", "Am C", "C G", "C G", "G -", "G Am", "F Am", "- -"]
    );
}

/// A loop that a sender said before it stopped, or before it was killed, says nothing about
/// the bars of its next start.
#[test]
fn a_loop_ends_with_its_clock() {
    let ends: [fn(&mut Script); 3] = [
        |s| s.clock(&[0xFC]),
        |s| marker(s, NOT_RUNNING),
        |s| s.wait(SECOND),
    ];
    for end in ends {
        let (pages, _) = play(|s| {
            chords(s, 1, 1, 1, 0, "Am");
            marker(s, 1);
            s.ticks(1, INTERVAL);
            ask(s, 0);
            end(s);
            marker(s, 1);
            s.ticks(1, INTERVAL);
            ask(s, 0);
        });
        assert_eq!(answers(&pages), ["Am -", "- -"]);
    }
}

/// A tick can come between the bytes of a message, and the part gets each of them.
#[test]
fn a_tick_in_the_middle_of_a_message() {
    let a_minor = LoopChord {
        beat: 1,
        numbers: [9, 9, 3, 7, 0],
    };
    let message = LoopBar {
        bar: 1,
        place: 1,
        length: 4,
        chords: [a_minor, LoopChord::default()],
        ..LoopBar::default()
    }
    .message();
    let (pages, _) = play(|s| {
        marker(s, 1);
        s.ticks(1, INTERVAL);
        s.clock(&message[..9]);
        s.ticks(1, INTERVAL);
        s.clock(&message[9..]);
        ask(s, 1);
        s.clock(&[0xC4, 7, 8]); // The kernel leaves out the status byte that repeats.
    });
    assert_eq!(
        pages,
        [
            "0 bar 1 of 4/4",
            "10 wake at 1",
            "40 Am -",
            "program 8",
            "program 9",
            "40 stop"
        ]
    );
}

#[test]
fn the_pattern_without_a_loop_follows_the_number_of_the_bar() {
    let (pages, _) = play(|s| {
        marker(s, 7);
        s.ticks(1, INTERVAL);
        s.other("chords", &[0xFF]);
        chords(s, 7, 1, 4, 0, "Am");
        s.other("chords", &[0xFF]);
    });
    assert_eq!(
        answers(&pages),
        ["bar 2 of the pattern", "bar 0 of the pattern"]
    );
}

/// The part plays on channel 3. The kernel leaves out a first byte that repeats, and a tick
/// can come between the bytes.
#[test]
fn a_control_change_on_the_channel_of_the_part() {
    for (sent, want) in [
        ("B2 03 05", vec!["control 3 5"]),
        (
            "B2 03 05 03 06 07 7F",
            vec!["control 3 5", "control 3 6", "control 7 127"],
        ),
        (
            "B2 03 F8 05 FE 03 F8 06",
            vec!["control 3 5", "control 3 6"],
        ),
        ("B0 03 05 03 06 BF 03 05", vec![]),
        (
            "B2 03 C2 04 05 B2 03 01",
            vec!["program 5", "program 6", "control 3 1"],
        ),
        ("B2 03 F0 7D 03 05 F7 03 05", vec![]),
        ("B2 03 05 F7 03 06", vec!["control 3 5"]),
        ("B2 03", vec![]),
    ] {
        let (pages, _) = play(|script| script.clock(&bytes(sent)));
        assert_eq!(pages, want, "{sent}");
    }
}
