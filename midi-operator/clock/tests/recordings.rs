//! The scripts and the recordings that the tests of the sequencers share.

use clock::log::{error, info, quoted_letter, quoted_list, warn};
use clock::room::{Recording, Room, Script, hex, logged};
use clock::{MILLISECOND, Notes, Part, Song, Time};

const TEXT: &str = "\
@ one note
% channel 10
% file rock/001-a.txt tempo 100|kick 8
c F0 7F 7F 03 01 01 00 F7
t 20000000 2
+ a file changed
f
t 20000000 1
> 0 99 3C 64
> 20000000 99 3C 64
> 40000000 99 3C 64
! level=WARN msg=\"A note\" at=40
= \"sending notes to the output: no such device\"
@ nothing
k 90
f
f.
w 5
x
";

/// Plays a note on each tick, and writes the third one down.
struct Metronome(i64);

impl Part for Metronome {
    fn overdue(&mut self, _: &Song, _: &mut Notes) {}
    fn bar(&mut self, _: &Song, _: &mut Notes) {}
    fn tick(&mut self, song: &Song, notes: &mut Notes) {
        self.0 += 1;
        if self.0 == 3 {
            warn("A note", &[("at", &(song.now / MILLISECOND))]);
        }
        notes.begin(60, 100);
        notes.send();
    }
    fn due(&self, _: &Song) -> Option<Time> {
        None
    }
    fn wake(&mut self, _: &Song, _: &mut Notes) {}
    fn stop(&mut self, _: &Song, _: &mut Notes) {}
    fn program(&mut self, _: usize) {}
    fn quarter_notes_per_minute(&self) -> i64 {
        125
    }
}

#[test]
fn a_recording() {
    let all = Recording::read_all(TEXT);
    let [note, nothing] = &all[..] else {
        panic!("the text has two recordings")
    };
    assert_eq!(
        (&note.name[..], note.channel(1), nothing.channel(1)),
        ("one note", 10, 1)
    );
    assert_eq!(
        note.files(),
        [("rock/001-a.txt", "tempo 100\nkick 8".to_owned())]
    );
    let room = Room::new(Script::read(&note.script)).on_step(|now, words| {
        assert_eq!((now, words), (40 * MILLISECOND, "a file changed"));
    });
    assert_eq!(room.follow(Metronome(0), note.channel(1)), note.story);
    assert_eq!(
        Room::play(Script::read(&nothing.script), Metronome(0), 1),
        nothing.story
    );
}

#[test]
fn bytes_in_one_word() {
    assert_eq!(hex("4d5468"), [0x4D, 0x54, 0x68]);
    assert_eq!(hex("-"), []);
}

#[test]
fn the_lines_of_a_log() {
    let ((), lines) = logged(|| {
        info("Playing", &[("file", &"a=b"), ("bars", &4)]);
        error(
            "It ended",
            &[("why", &"\"no\"\tbell \x07 \u{200b}"), ("name", &"")],
        );
    });
    let want = [
        "level=INFO msg=Playing file=\"a=b\" bars=4",
        r#"level=ERROR msg="It ended" why="\"no\"\tbell \a \u200b" name="""#,
    ];
    assert_eq!(lines, want);
    // A mark that joins the letter before it stays as it is, also at the start of a word.
    assert_eq!(quoted_list(&["\u{301}a".into()]), "[\"\u{301}a\"]");
    assert_eq!(
        quoted_list(&["play".into(), "\r\n".into()]),
        r#"["play" "\r\n"]"#
    );
    assert_eq!(
        ["x", "'", "\""].map(|each| quoted_letter(each.parse().unwrap())),
        ["'x'", r"'\''", "'\"'"]
    );
}
