//! The program that makes the MIDI files in the build of the image.

use std::fs;
use std::path::Path;
use std::process::Command;

fn convert(from: &Path, to: &Path) -> Result<(), String> {
    let program = env!("CARGO_BIN_EXE_drum-patterns");
    let ran = Command::new(program).args([from, to]).output().unwrap();
    if ran.status.success() {
        Ok(())
    } else {
        Err(String::from_utf8(ran.stderr).unwrap())
    }
}

#[test]
fn each_pattern_becomes_a_file() {
    let to = tempfile::tempdir().unwrap();
    convert(
        &Path::new(env!("CARGO_MANIFEST_DIR")).join("patterns"),
        to.path(),
    )
    .unwrap();
    let data = fs::read(to.path().join("rock/008-rock-in-three.mid")).unwrap();
    let file = midifile::File::read(&data).unwrap();
    assert_eq!(
        (
            file.beats,
            file.unit,
            file.quarter_notes_per_minute,
            file.bars()
        ),
        (3, 4, 120.0, 4)
    );
}

#[test]
fn every_mistake_is_named() {
    let (from, to) = (tempfile::tempdir().unwrap(), tempfile::tempdir().unwrap());
    fs::create_dir(from.path().join("rock")).unwrap();
    assert!(
        convert(from.path(), to.path())
            .unwrap_err()
            .contains("has no patterns")
    );
    fs::write(from.path().join("rock/101-a.txt"), "tempo x").unwrap();
    fs::write(from.path().join("rock/102-b.txt"), "drum 9...").unwrap();
    let error = convert(from.path(), to.path()).unwrap_err();
    for want in [
        "rock/101-a.txt: line 1: tempo is \"x\"",
        "rock/102-b.txt: line 1: there's no drum",
    ] {
        assert!(error.contains(want), "{error}");
    }
}
