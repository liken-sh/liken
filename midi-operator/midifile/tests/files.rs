//! Reads the files of testdata/files.txt, which also has the answers of the Go package
//! that this crate replaced.

use clock::log::quoted;
use clock::random::Random;
use clock::room::{Recording, hex};
use midifile::{File, Note, Song};

fn notes(all: &[Note]) -> String {
    let note = |n: &Note| {
        format!(
            " {}.{}.{}.{}.{}.{}",
            n.start, n.length, n.channel, n.key, n.velocity, n.open
        )
    };
    all.iter().map(note).collect()
}

fn as_file(data: &[u8]) -> Result<String, String> {
    let file = File::read(data)?;
    let bytes: String = file
        .bytes()
        .iter()
        .map(|byte| format!("{byte:02x}"))
        .collect();
    let (ticks, tempo) = (file.ticks_per_quarter_note, file.quarter_notes_per_minute);
    Ok(format!(
        "{ticks} {tempo:.6} {}/{} {}{} {bytes}",
        file.beats,
        file.unit,
        file.length,
        notes(&file.notes)
    ))
}

fn as_song(data: &[u8]) -> Result<String, String> {
    let song = Song::read(data)?;
    let tempos: String = song
        .tempos
        .iter()
        .map(|t| format!(" {}.{:.4}", t.at, t.quarter_notes_per_minute))
        .collect();
    let meters: String = song
        .meters
        .iter()
        .map(|m| format!(" {}.{}/{}", m.at, m.beats, m.unit))
        .collect();
    let pedals: String = song
        .pedals
        .iter()
        .map(|p| format!(" {}.{}.{}", p.at, p.channel, p.down))
        .collect();
    let (ticks, length) = (song.ticks_per_quarter_note, song.length);
    Ok(format!(
        "{ticks} {length} notes{} tempos{tempos} meters{meters} pedals{pedals}",
        notes(&song.notes)
    ))
}

#[test]
fn each_file_has_the_same_answer() {
    let all = Recording::read_all(include_str!("../testdata/files.txt"));
    assert!(all.len() > 20);
    for case in all {
        let data = hex(&case.files()[0].1);
        let read = if case.setting("as") == Some("Song") {
            as_song(&data)
        } else {
            as_file(&data)
        };
        let answer = match read {
            Ok(read) => format!("> {read}\n"),
            Err(error) => format!("= {}\n", quoted(&error)),
        };
        assert_eq!(answer, case.story, "case {}", case.name);
    }
}

#[test]
fn a_file_reads_back_as_it_was_written() {
    let note = |start, key| Note {
        start,
        length: 48,
        channel: 9,
        key,
        velocity: 90,
        open: false,
    };
    let file = File {
        ticks_per_quarter_note: 96,
        quarter_notes_per_minute: 120.0,
        beats: 7,
        unit: 8,
        length: 336,
        notes: vec![note(0, 36), note(0, 42), note(200, 38)],
    };
    let read = File::read(&file.bytes()).unwrap();
    assert_eq!(read.notes, file.notes);
    assert_eq!(
        (read.beats, read.unit, read.length, read.bars()),
        (7, 8, 336, 1)
    );
}

/// Anybody can put a file into the directory of a player.
#[test]
fn files_with_wrong_bytes() {
    let all = Recording::read_all(include_str!("../testdata/files.txt"));
    let good: Vec<Vec<u8>> = all.iter().map(|case| hex(&case.files()[0].1)).collect();
    let mut read = 0;
    for seed in 0..20_000 {
        let mut random = Random::new(seed);
        let mut data = good[random.below(good.len())].clone();
        random.damage(&mut data);
        let Ok(song) = Song::read(&data) else {
            continue;
        };
        read += 1;
        // Each event of the file has at least two bytes.
        let events = song.notes.len() + song.tempos.len() + song.meters.len() + song.pedals.len();
        assert!(events <= data.len() / 2, "seed {seed}: {events} events");
        let is_one = |note: &Note| {
            note.key < 128
                && (1..128).contains(&note.velocity)
                && note.start >= 0
                && note.length >= 0
                && note.start + note.length <= song.length
        };
        assert!(song.notes.iter().all(is_one), "seed {seed}");
    }
    assert!(read > 2000, "only {read} files could be read");
}
