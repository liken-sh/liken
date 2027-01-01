//! Which files the drums can play, and what they are called.

use std::fs;
use std::path::Path;

use drums::{describe, load_patterns};
use midifile::{File, Note};

fn note(start: i64, length: i64, channel: u8, key: u8, velocity: u8) -> Note {
    Note {
        start,
        length,
        channel,
        key,
        velocity,
        open: false,
    }
}

fn write(directory: &Path, name: &str, data: &[u8]) {
    let path = directory.join(name);
    fs::create_dir_all(path.parent().unwrap()).unwrap();
    fs::write(path, data).unwrap();
}

/// A file that the drums can play. A case changes one thing in it.
fn a_file() -> File {
    File {
        ticks_per_quarter_note: 96,
        quarter_notes_per_minute: 90.4,
        beats: 4,
        unit: 4,
        length: 384,
        notes: vec![note(0, 0, 9, 36, 100)],
    }
}

#[test]
fn the_patterns_of_a_directory() {
    let directory = tempfile::tempdir().unwrap();
    let mut file = a_file();
    // The end of the last note is a little after the bar.
    file.notes.push(note(380, 50, 9, 49, 90));
    file.length = 430;
    write(directory.path(), "metal/101-double-kick.mid", &file.bytes());
    write(directory.path(), "rock/1-first.mid", &file.bytes());
    let patterns = load_patterns(directory.path()).unwrap();
    assert_eq!(
        describe(&patterns, &[]),
        "patterns:\n  - { name: \"first\", style: \"rock\", program: 1, beats: 4, unit: 4, quarterNotesPerMinute: 90 }\n  \
         - { name: \"double-kick\", style: \"metal\", program: 101, beats: 4, unit: 4, quarterNotesPerMinute: 90 }\n"
    );
    assert_eq!(patterns[1].bars.len(), 1);
    let hits: Vec<_> = patterns[1].bars[0]
        .iter()
        .map(|hit| (hit.tick, hit.after, hit.length, hit.note, hit.velocity))
        .collect();
    assert_eq!(hits, [(0, 0, 1, 36, 100), (95, 0, 12, 49, 90)]);
}

#[test]
fn a_file_that_the_drums_cannot_play() {
    type Change = fn(&mut File);
    let same: Change = |_| {};
    let cases: [(&str, Change, &str); 10] = [
        (
            "rock/groove.mid",
            same,
            "rock/groove.mid: the file's name isn't <style>/<program>-<name>.mid",
        ),
        (
            "101-groove.mid",
            same,
            "101-groove.mid: the file's name isn't",
        ),
        (
            "rock/readme.txt",
            same,
            "rock/readme.txt: the file's name isn't",
        ),
        (
            "rock/000-groove.mid",
            same,
            "the program is 0, want 1 to 128",
        ),
        (
            "rock/129-groove.mid",
            same,
            "the program is 129, want 1 to 128",
        ),
        (
            "blues/100-groove.mid",
            same,
            "rock/100-taken.mid: blues/100-groove.mid already has the program 100, choose another",
        ),
        (
            "blues/101-taken.mid",
            same,
            "rock/100-taken.mid: blues/101-taken.mid already has the name \"taken\", choose another",
        ),
        (
            "rock/101-groove.mid",
            |file| file.notes.clear(),
            "rock/101-groove.mid: the file has no notes",
        ),
        (
            "rock/101-groove.mid",
            |file| file.notes.push(note(10, 10, 1, 40, 90)),
            "the file has notes on channels 10 and 2, want only the drums",
        ),
        (
            "rock/101-groove.mid",
            |file| (file.beats, file.unit, file.ticks_per_quarter_note) = (3, 64, 480),
            "a MIDI clock can't count a bar of 3/64",
        ),
    ];
    for (name, change, want) in cases {
        let (directory, mut file) = (tempfile::tempdir().unwrap(), a_file());
        write(directory.path(), "rock/100-taken.mid", &file.bytes());
        change(&mut file);
        write(directory.path(), name, &file.bytes());
        let error = load_patterns(directory.path()).err().unwrap();
        assert!(error.contains(want), "{error}");
    }
}

#[test]
fn every_bad_file_is_named() {
    let directory = tempfile::tempdir().unwrap();
    write(directory.path(), "rock/101-song.mid", b"an MP3");
    write(directory.path(), "rock/102-empty.mid", b"");
    let want = format!(
        "the drums can't use these files in {}:\nrock/101-song.mid: this isn't a Standard MIDI File\n\
         rock/102-empty.mid: this isn't a Standard MIDI File",
        directory.path().display()
    );
    assert_eq!(load_patterns(directory.path()).err().unwrap(), want);
}

#[test]
fn no_files() {
    let empty = tempfile::tempdir().unwrap();
    let error = load_patterns(empty.path()).err().unwrap();
    assert!(
        error.ends_with(" has no patterns, want some such as rock/001-straight-eighths.txt"),
        "{error}"
    );
    let error = load_patterns(&empty.path().join("other")).err().unwrap();
    assert!(error.contains("no such file or directory"), "{error}");
}

/// A file from anywhere can have a byte over 127 where a note should be.
#[test]
fn a_key_that_is_no_key_is_refused() {
    let (directory, mut data) = (tempfile::tempdir().unwrap(), a_file().bytes());
    let at = data
        .windows(3)
        .position(|bytes| bytes == [0x99, 36, 100])
        .unwrap();
    data[at + 1] = 200;
    write(directory.path(), "rock/101-groove.mid", &data);
    let error = load_patterns(directory.path()).err().unwrap();
    assert!(error.contains("has a byte over 127"), "{error}");
}
