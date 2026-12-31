//! The names, the numbers, and the list of the files in a directory.

use std::fs;
use std::os::unix::fs::symlink;
use std::path::Path;

use file_player::{Library, Numbers, Shelf, describe, read_library};
use midifile::{File, Note};
use rustix::fs::{CWD, Mode, mkfifoat};
use tempfile::{TempDir, tempdir};

const QUARTER: i64 = 96;

/// A file in 4/4 with a note on beat 1 of each bar, for each key.
fn quarters(channel: u8, keys: &[u8]) -> Vec<u8> {
    in_meter(4, 4, 100.0, channel, keys)
}

fn in_meter(beats: i64, unit: i64, tempo: f64, channel: u8, keys: &[u8]) -> Vec<u8> {
    let bar = 4 * QUARTER * beats / unit;
    let note = |(index, &key)| Note {
        start: index as i64 * bar,
        length: QUARTER,
        channel,
        key,
        velocity: 80,
        open: false,
    };
    let file = File {
        ticks_per_quarter_note: QUARTER,
        quarter_notes_per_minute: tempo,
        beats,
        unit,
        length: bar * keys.len() as i64,
        notes: keys.iter().enumerate().map(note).collect(),
    };
    file.bytes()
}

fn put(directory: &Path, name: &str, data: &[u8]) {
    let path = directory.join(name);
    fs::create_dir_all(path.parent().unwrap()).unwrap();
    fs::write(path, data).unwrap();
}

fn shelf_of(files: &[(&str, &[u8])]) -> TempDir {
    let directory = tempdir().unwrap();
    for (name, data) in files {
        put(directory.path(), name, data);
    }
    directory
}

fn read(directory: &Path, known: &Numbers) -> Library {
    read_library(directory, 1, known, &mut Default::default(), &mut |_| {})
}

/// The files as "number style/name path".
fn found(library: &Library) -> Vec<String> {
    let line =
        |e: &file_player::Entry| format!("{} {}/{} {}", e.program, e.style, e.name, e.file.text);
    library.entries.iter().map(line).collect()
}

fn refusals(library: &Library) -> Vec<String> {
    library
        .refused
        .iter()
        .map(|each| format!("{}: {}", each.file, each.why))
        .collect()
}

#[test]
fn the_names_of_files() {
    let (tune, long) = (quarters(0, &[60]), "a".repeat(70));
    let long_file = format!("{long}.mid");
    let names = [
        "riff.mid",
        "Für Elise (v2).MIDI",
        "Classical/Ode_to Joy.mid",
        "Classical/ode-to-joy.midi",
        "Films/70s/Can't Count!.mid",
        "!!!.mid",
        &long_file,
        ".hidden.mid",
        ".git/x.mid",
        "readme.txt",
    ];
    let directory = shelf_of(&names.map(|name| (name, &tune[..])));
    assert_eq!(
        found(&read(directory.path(), &Numbers::new())),
        [
            "1 /song !!!.mid",
            "2 /für-elise-v2 Für Elise (v2).MIDI",
            &format!("3 /{} {long}.mid", &long[..63]),
            "4 /riff riff.mid",
            "5 classical/ode-to-joy Classical/Ode_to Joy.mid",
            "6 classical/ode-to-joy-2 Classical/ode-to-joy.midi",
            "7 70s/cant-count Films/70s/Can't Count!.mid",
        ]
    );
}

/// Two Sequencers with the same files, and the next pod of one, have the same names,
/// whenever a file came. So a name never moves to another song.
#[test]
fn two_songs_with_one_name_have_their_folder_in_it() {
    let tune = quarters(0, &[60]);
    let directory = shelf_of(&[("rock/x.mid", &tune)]);
    let first = read(directory.path(), &Numbers::new());
    assert_eq!(found(&first), ["1 rock/x rock/x.mid"]);
    put(directory.path(), "blues/x.mid", &tune);
    put(directory.path(), "blues/X!.mid", b"half of a co");
    let same_pod = read(directory.path(), &first.numbers());
    assert_eq!(
        found(&same_pod),
        ["2 blues/blues-x-2 blues/x.mid", "1 rock/rock-x rock/x.mid"]
    );
    let next_pod = read(directory.path(), &Numbers::new());
    assert_eq!(
        found(&next_pod),
        ["1 blues/blues-x-2 blues/x.mid", "2 rock/rock-x rock/x.mid"]
    );
}

fn list_of(list: &Path) -> String {
    fs::read_to_string(list.join("sequencer.yaml")).unwrap()
}

/// A copy that takes a while is a broken file for a moment.
#[test]
fn a_file_keeps_its_number_while_it_is_copied() {
    let directory = shelf_of(&[
        ("a.mid", &quarters(0, &[60])),
        ("b.mid", &quarters(0, &[61])),
    ]);
    let list = tempdir().unwrap();
    let mut shelf = Shelf::new(directory.path(), Some(list.path().into()), 1);
    shelf.read(&mut |_| {});
    let before = list_of(list.path());
    let copy = quarters(0, &[60, 62]);
    put(directory.path(), "a.mid", &copy[..40]);
    shelf.read(&mut |_| {});
    assert_ne!(list_of(list.path()), before);
    put(directory.path(), "a.mid", &copy);
    shelf.read(&mut |_| {});
    assert_eq!(list_of(list.path()), before);
}

/// The operator refuses a list over 64 KiB.
#[test]
fn the_list_is_never_too_long() {
    let tune = quarters(0, &[60]);
    for letter in ["&", "\"", "ü"] {
        let (directory, long) = (tempdir().unwrap(), letter.repeat(200 / letter.len()));
        for number in 0..128 {
            put(
                directory.path(),
                &format!("{long}/{long}{number:03}.mid"),
                &tune,
            );
            put(
                directory.path(),
                &format!("{long}/z{long}{number:03}.mid"),
                b"x",
            );
        }
        let list = describe(&read(directory.path(), &Numbers::new()));
        assert!(
            list.len() <= 1 << 16,
            "with {letter} in the names, the list has {} bytes",
            list.len()
        );
        assert_eq!(list.matches("program").count(), 128);
    }
}

#[test]
fn a_file_keeps_its_number() {
    let directory = shelf_of(&[
        ("b.mid", &quarters(0, &[60])),
        ("c.mid", &quarters(0, &[61])),
    ]);
    let mut used = Default::default();
    let first = read_library(directory.path(), 1, &Numbers::new(), &mut used, &mut |_| {});
    put(directory.path(), "a.mid", &quarters(0, &[62]));
    put(directory.path(), "rock/b.mid", &quarters(0, &[63]));
    fs::remove_file(directory.path().join("c.mid")).unwrap();
    let next = read_library(
        directory.path(),
        1,
        &first.numbers(),
        &mut used,
        &mut |_| {},
    );
    assert_eq!(
        found(&next),
        ["3 /a a.mid", "1 /b b.mid", "4 rock/rock-b rock/b.mid"]
    );
}

#[test]
fn the_others_play_beside_a_file_that_cannot() {
    let (good, large) = (quarters(0, &[60]), vec![0; (2 << 20) + 1]);
    let directory = shelf_of(&[
        ("good.mid", &good),
        ("empty.mid", b""),
        ("song.mid", b"an MP3"),
        ("large.mid", &large),
        ("half.mid", &good[..40]),
    ]);
    mkfifoat(CWD, directory.path().join("pipe.mid"), Mode::RWXU).unwrap();
    symlink("/etc/hostname", directory.path().join("secret.mid")).unwrap();
    symlink("nothing", directory.path().join("gone.mid")).unwrap();
    let library = read(directory.path(), &Numbers::new());
    assert_eq!(found(&library), ["1 /good good.mid"]);
    assert_eq!(
        refusals(&library),
        [
            "gone.mid: no such file or directory",
            "secret.mid: path escapes from parent",
            "empty.mid: this isn't a Standard MIDI File",
            "half.mid: the file is cut off in the middle, export or copy it again",
            "large.mid: the file has more than 2 MiB, and no song is that large",
            "pipe.mid: this isn't a file",
            "song.mid: this isn't a Standard MIDI File",
        ]
    );
    let want = "refused:\n  - { file: \"gone.mid\", why: \"no such file or directory\" }\n";
    assert!(describe(&library).contains(want));
}

#[test]
fn more_files_than_numbers() {
    let (directory, tune) = (tempdir().unwrap(), quarters(0, &[60]));
    for number in 0..130 {
        put(directory.path(), &format!("{number:03}.mid"), &tune);
    }
    let library = read(directory.path(), &Numbers::new());
    assert_eq!(
        (library.entries.len(), library.entries[127].program),
        (128, 128)
    );
    let why = "a Sequencer can have 128 patterns, and other files have them";
    assert_eq!(
        refusals(&library),
        [format!("128.mid: {why}"), format!("129.mid: {why}")]
    );
    // A new file takes no number from one that has it.
    put(directory.path(), "000a.mid", &tune);
    assert_eq!(
        found(&read(directory.path(), &library.numbers())),
        found(&library)
    );
}

/// The kubelet makes these links for a ConfigMap, and replaces ..data.
#[test]
fn the_links_of_a_config_map() {
    let directory = shelf_of(&[("..2026_12_30/riff.mid", &quarters(0, &[60]))]);
    symlink("..2026_12_30", directory.path().join("..data")).unwrap();
    symlink("..data/riff.mid", directory.path().join("riff.mid")).unwrap();
    symlink(".", directory.path().join("again")).unwrap(); // And somebody else made this one.
    let library = read(directory.path(), &Numbers::new());
    assert_eq!(found(&library), ["1 /riff riff.mid"]);
    assert_eq!(refusals(&library), [""; 0]);
}

#[test]
fn a_directory_that_is_not_there() {
    let library = read(Path::new("/none"), &Numbers::new());
    assert_eq!(refusals(&library), ["/none: no such file or directory"]);
}

/// The pod's list survives the container, so the numbers do too.
#[test]
fn the_list_beside_the_program() {
    let (directory, list) = (
        shelf_of(&[("b.mid", &quarters(0, &[60]))]),
        tempdir().unwrap(),
    );
    let read = || Shelf::new(directory.path(), Some(list.path().into()), 1).read(&mut |_| {});
    read();
    put(directory.path(), "a.mid", &quarters(0, &[60]));
    read();
    let line = |name, number| {
        format!(
            "  - {{ name: \"{name}\", style: \"\", program: {number}, beats: 4, unit: 4, quarterNotesPerMinute: 100 }}\n"
        )
    };
    assert_eq!(
        list_of(list.path()),
        format!("patterns:\n{}{}", line("a", 2), line("b", 1))
    );
    // Without numbers that it can read, the files get them by name again.
    for broken in ["{", "{\"b.mid\":200}"] {
        fs::write(list.path().join("numbers.json"), broken).unwrap();
        read();
        assert_eq!(
            list_of(list.path()),
            format!("patterns:\n{}{}", line("a", 1), line("b", 2))
        );
    }
}

fn loaded(directory: &Path, channel: u8) -> Shelf {
    let mut shelf = Shelf::new(directory, None, channel);
    again(&mut shelf);
    shelf
}

fn again(shelf: &mut Shelf) {
    shelf.read(&mut |_| {});
    shelf.load(true);
}

fn playing(shelf: &Shelf) -> std::sync::Arc<file_player::Song> {
    shelf.ready.as_ref().unwrap().song(4, 4).unwrap()
}

/// A file in 6/8 was exported as 3/4. The notes are the same.
#[test]
fn the_meter_of_a_file_is_corrected() {
    let directory = shelf_of(&[("a.mid", &in_meter(3, 4, 100.0, 0, &[60]))]);
    let mut shelf = loaded(directory.path(), 1);
    put(directory.path(), "a.mid", &in_meter(6, 8, 77.0, 0, &[60]));
    again(&mut shelf);
    let now = shelf.ready.as_ref().unwrap().song(6, 8).unwrap();
    assert_eq!(
        (now.beats, now.unit, now.quarter_notes_per_minute),
        (6, 8, 77)
    );
}

/// A new file that comes before the one that plays by name doesn't interrupt it.
#[test]
fn the_first_file_of_the_list_plays() {
    let directory = shelf_of(&[("riff.mid", &quarters(0, &[60]))]);
    let mut shelf = loaded(directory.path(), 1);
    put(directory.path(), "a.mid", &quarters(0, &[72]));
    again(&mut shelf);
    assert_eq!(playing(&shelf).path, "riff.mid");
}

/// Somebody has chosen nothing, and the first file by name has nothing for this channel.
#[test]
fn a_file_that_sounds_comes_before_silent_ones() {
    let directory = shelf_of(&[
        ("a-drums.mid", &quarters(9, &[36])),
        ("b-piano.mid", &quarters(0, &[60])),
    ]);
    for (channel, want) in [(3, "b-piano.mid"), (10, "a-drums.mid")] {
        assert_eq!(playing(&loaded(directory.path(), channel)).path, want);
    }
}

#[test]
fn a_new_file_that_sounds_comes_before_a_silent_one_that_plays() {
    let directory = shelf_of(&[("a-drums.mid", &quarters(9, &[36]))]);
    let mut shelf = loaded(directory.path(), 3);
    put(directory.path(), "piano.mid", &quarters(0, &[60]));
    again(&mut shelf);
    assert_eq!(playing(&shelf).path, "piano.mid");
}
