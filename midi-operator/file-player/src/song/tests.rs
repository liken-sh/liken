//! Arranges the files of testdata/arrangements.txt, which also has the answers of the Go
//! program that this one replaced.

use clock::log::quoted;
use clock::random::Random;
use clock::room::{Recording, hex};

use super::*;

fn arranged(case: &Recording) -> Result<String, String> {
    let file = File::read(&hex(&case.files()[0].1))?;
    let song = Song::arrange(&file, case.channel(1), case.setting("drums") == Some("yes"))?;
    let note = |n: &Note| {
        format!(
            " {}.{}.{}.{}.{}",
            n.tick, n.after, n.length, n.key, n.velocity
        )
    };
    let bars = (0..song.bars()).map(|bar| {
        format!(
            " |{}",
            song.notes[song.bar(bar)]
                .iter()
                .map(note)
                .collect::<String>()
        )
    });
    let channels: Vec<String> = song.channels.iter().map(ToString::to_string).collect();
    Ok(format!(
        "{} {} {} [{}] {}{}",
        song.beats,
        song.unit,
        song.quarter_notes_per_minute,
        channels.join(" "),
        quoted(&song.remark),
        bars.collect::<String>()
    ))
}

#[test]
fn each_file_has_the_same_arrangement() {
    let all = Recording::read_all(include_str!("../../testdata/arrangements.txt"));
    assert!(all.len() > 100);
    for case in all {
        let answer = match arranged(&case) {
            Ok(song) => format!("> {song}\n"),
            Err(error) => format!("= {}\n", quoted(&error)),
        };
        assert_eq!(answer, case.story, "case {}", case.name);
    }
}

/// A song in one meter, with rests before its first note.
struct RandomSong {
    file: File,
    ticks_in_bar: i64, // of the file
    empty: i64,        // the bars before the first one with a note
    bars: i64,         // the bars from there on
}

fn random_song(random: &mut Random) -> RandomSong {
    let quarter = random.one_of(&[24, 96, 120, 192, 384, 480, 960, 50, 1000]);
    let (beats, unit) = random.one_of(&[(4, 4), (3, 4), (6, 8), (5, 4), (12, 8), (2, 2), (7, 8)]);
    let ticks_in_bar = quarter * 4 * beats / unit;
    let mut below = |limit: i64| random.below(limit as usize) as i64;
    let (empty, bars) = (below(3), 1 + below(12));
    let mut notes = Vec::new();
    for bar in 0..bars {
        for _ in 0..=below(6) {
            notes.push(midifile::Note {
                start: (empty + bar) * ticks_in_bar + below(ticks_in_bar),
                length: below(2 * ticks_in_bar),
                channel: 0,
                key: below(128) as u8,
                velocity: 1 + below(127) as u8,
                open: false,
            });
        }
    }
    notes.sort_by_key(|note| note.start);
    let mut length = notes
        .iter()
        .map(|note| note.start + note.length)
        .max()
        .unwrap();
    if below(2) == 0 {
        length = (length + ticks_in_bar - 1) / ticks_in_bar * ticks_in_bar;
    }
    let whole = if length % ticks_in_bar == 0 {
        length / ticks_in_bar - empty
    } else {
        0
    };
    let meter = Meter { at: 0, beats, unit };
    RandomSong {
        file: File {
            ticks_per_quarter_note: quarter,
            length,
            notes,
            tempos: Vec::new(),
            meters: vec![meter],
            pedals: Vec::new(),
        },
        ticks_in_bar,
        empty,
        bars: bars.max(whole),
    }
}

/// Each note of the part is at its place, in the bars of the clock.
#[test]
fn random_songs() {
    for seed in 0..1000 {
        let RandomSong {
            file,
            ticks_in_bar,
            empty,
            bars,
        } = random_song(&mut Random::new(seed));
        let song = Song::arrange(&file, 1, false).unwrap();
        assert_eq!(song.bars() as i64, bars, "seed {seed}");
        let ticks = 4 * TICKS_PER_QUARTER_NOTE * file.meters[0].beats / file.meters[0].unit;
        let mut places = std::collections::BTreeSet::new();
        for bar in 0..song.bars() {
            for note in &song.notes[song.bar(bar)] {
                let tick = (bar as i64 * ticks + i64::from(note.tick)) as f64;
                let of_file = (tick + f64::from(note.after) / 65536.0)
                    * file.ticks_per_quarter_note as f64
                    / TICKS_PER_QUARTER_NOTE as f64;
                places.insert((of_file.round() as i64 + empty * ticks_in_bar, note.key));
            }
        }
        let want = file
            .notes
            .iter()
            .map(|note| (note.start, note.key))
            .collect();
        assert_eq!(places, want, "seed {seed}");
        assert_eq!(places.len(), song.notes.len(), "seed {seed}");
    }
}

/// Whatever is in a file, each note is in a bar of the clock and has an end.
#[test]
fn files_with_wrong_bytes() {
    let all = Recording::read_all(include_str!("../../testdata/arrangements.txt"));
    let good: Vec<Vec<u8>> = all.iter().map(|case| hex(&case.files()[0].1)).collect();
    let mut arranged = 0;
    for seed in 0..5000 {
        let mut random = Random::new(seed);
        let mut data = good[random.below(good.len())].clone();
        random.damage(&mut data);
        let channel = 1 + random.below(16) as u8;
        let Ok(file) = File::read(&data) else {
            continue;
        };
        let Ok(song) = Song::arrange(&file, channel, false) else {
            continue;
        };
        arranged += 1;
        let ticks = 4 * TICKS_PER_QUARTER_NOTE * song.beats / song.unit;
        let bars = song.bars() as i64;
        assert!((1..=MOST_BARS).contains(&bars) && song.quarter_notes_per_minute >= 1);
        for bar in 0..song.bars() {
            let notes = &song.notes[song.bar(bar)];
            assert!(
                notes.is_sorted_by_key(|note| (note.tick, note.after)),
                "seed {seed}"
            );
            let fits = |note: &Note| {
                i64::from(note.tick) < ticks
                    && (1..=bars * ticks).contains(&note.length.into())
                    && note.key < 128
            };
            assert!(notes.iter().all(fits), "seed {seed}: {notes:?}");
        }
        assert_eq!(
            song.first.last().map(|&last| last as usize),
            Some(song.notes.len())
        );
        assert!(song.notes.len() <= file.notes.len(), "seed {seed}");
    }
    assert!(arranged > 1000, "only {arranged} files could play");
}
