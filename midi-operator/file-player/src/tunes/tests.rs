use super::*;

#[test]
fn the_tunes_fill_their_bars() {
    let directory = tempfile::tempdir().unwrap();
    write(directory.path()).unwrap();
    for (file, bars) in [
        ("classical/ode-to-joy.mid", 16),
        ("classical/minuet-in-g.mid", 8),
    ] {
        let read = File::read(&fs::read(directory.path().join(file)).unwrap()).unwrap();
        assert_eq!(
            (read.bars(), read.length),
            (bars, bars * read.bar_length()),
            "{file}"
        );
    }
}

#[test]
fn a_word_that_is_no_note() {
    let cases: [&'static [&'static str]; 6] = [
        &["C4"],
        &["C:1"],
        &["H4:1"],
        &["C9:1"],
        &[":1"],
        &["C4:1", "C4:2"],
    ];
    for parts in cases {
        let tune = Tune {
            file: "",
            quarter_notes_per_minute: 120.0,
            beats: 4,
            parts,
        };
        assert!(tune.midi().is_err(), "{parts:?} became a tune");
    }
}

#[test]
fn a_directory_that_nobody_can_make() {
    let file = tempfile::NamedTempFile::new().unwrap();
    assert!(write(file.path()).is_err());
}
