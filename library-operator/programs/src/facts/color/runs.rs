//! Tests of the fact over a library. The sheets are those of `testdata/color`.

use std::fs;
use std::path::Path;
use std::time::Duration;

use volume::names::Kind;

use super::RUNS;
use crate::facts::testing::Rig;

const FILM: &str = "Harbor Lights (1931)";

/// A film whose video has the sheets of a test picture beside it.
fn a_film(sheets: &str) -> Rig {
    let rig = Rig::new(Kind::Movies);
    rig.write(
        &format!("{FILM}/movie.nfo"),
        "<movie><title>Harbor Lights</title><year>1931</year><uniqueid type=\"tmdb\">1002</uniqueid></movie>",
    );
    rig.write(&format!("{FILM}/{FILM}.mkv"), "a film");
    let from = Path::new(env!("CARGO_MANIFEST_DIR"))
        .join("testdata/color")
        .join(format!("{sheets}.trickplay"));
    copy(
        &from,
        &rig.root().join(FILM).join(format!("{FILM}.trickplay")),
    );
    rig.walk();
    rig.lines();
    rig
}

fn copy(from: &Path, to: &Path) {
    fs::create_dir_all(to).unwrap();
    for entry in fs::read_dir(from).unwrap() {
        let entry = entry.unwrap();
        match entry.path().is_dir() {
            true => copy(&entry.path(), &to.join(entry.file_name())),
            false => _ = fs::copy(entry.path(), to.join(entry.file_name())).unwrap(),
        }
    }
}

#[test]
fn a_film_in_black_and_white_has_no_picture_with_a_color() {
    let rig = a_film("gray");

    rig.run(RUNS, "color").unwrap();

    let ledger = volume::read_ledger(&rig.root().join(FILM), "color").unwrap();
    let color = &ledger.colors[0];
    assert_eq!(
        (&*color.path, color.pictures, color.colorless),
        (&*format!("{FILM}.mkv"), 9, 9)
    );
    assert_eq!(rig.results("color"), ["movie:tmdb:1002 found"]);
    assert!(
        rig.lines()
            .last()
            .unwrap()
            .ends_with("measured the color of 1 films")
    );
    rig.walk();
    rig.lines();
    rig.run(RUNS, "color").unwrap();
    assert_eq!(rig.lines(), [""; 0]);
}

#[test]
fn a_sheet_that_cannot_be_read_is_an_error_with_its_reason() {
    let rig = a_film("progressive");

    rig.run(RUNS, "color").unwrap();

    assert_eq!(rig.results("color"), ["movie:tmdb:1002 error"]);
    let ledger = volume::read_ledger(&rig.root().join(FILM), "color").unwrap();
    assert!(
        ledger
            .attempt_at(".")
            .unwrap()
            .reason
            .ends_with("the sheet is a progressive JPEG or one in four inks")
    );
    assert_eq!(ledger.colors, []);
}

#[test]
fn a_folder_that_takes_no_ledger_has_an_error_in_the_catalog_alone() {
    let rig = a_film("color");
    rig.write(
        &format!("{FILM}/.liken/color.yaml"),
        "from_a_newer_version: 1\n",
    );

    rig.run(RUNS, "color").unwrap();

    assert_eq!(rig.results("color"), ["movie:tmdb:1002 error"]);
    assert!(rig.lines()[0].contains("could not write the color ledger of"));
}

#[test]
fn the_end_of_the_program_is_no_attempt() {
    let mut rig = a_film("color");
    rig.end = None;

    assert!(rig.run(RUNS, "color").is_err());

    assert_eq!(rig.results("color"), [""; 0]);
}

#[test]
fn new_sheets_are_measured_again() {
    let rig = a_film("gray");
    rig.run(RUNS, "color").unwrap();
    let directory = rig.root().join(FILM).join(format!("{FILM}.trickplay"));
    let later = rig.clock.now() + Duration::from_secs(60);
    fs::File::open(&directory)
        .unwrap()
        .set_modified(later)
        .unwrap();
    rig.walk();

    rig.run(RUNS, "color").unwrap();

    assert!(
        rig.lines()
            .last()
            .unwrap()
            .ends_with("measured the color of 1 films")
    );
}
