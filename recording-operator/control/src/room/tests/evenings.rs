//! Evenings that the Go program had, step by step. Each file of `testdata/room` has what the
//! room knew and what the screen showed.

use std::path::{Path, PathBuf};

use super::replay::replay;

fn files(folder: &Path) -> Vec<PathBuf> {
    let entries = std::fs::read_dir(folder).expect("the folder is there");
    let mut files: Vec<_> = entries
        .map(|entry| entry.expect("the entry is readable").path())
        .filter(|path| path.extension().is_some_and(|kind| kind == "jsonl"))
        .collect();
    files.sort();
    files
}

/// Returns how many pictures agree, and what is wrong.
fn replay_all(folder: &Path) -> (usize, Vec<String>) {
    let mut pictures = 0;
    let mut wrong = Vec::new();
    for path in files(folder) {
        let text = std::fs::read_to_string(&path).expect("the file is readable");
        let name = path.file_name().unwrap_or_default().to_string_lossy();
        match replay(&text) {
            Ok(count) => pictures += count,
            Err(why) => wrong.push(format!("{name}: {why}")),
        }
    }
    (pictures, wrong)
}

#[test]
fn every_picture_is_the_one_of_the_go_program() {
    let kept = Path::new(env!("CARGO_MANIFEST_DIR")).join("testdata/room");
    let (pictures, wrong) = replay_all(&kept);
    assert!(wrong.is_empty(), "{}", wrong.join("\n"));
    assert!(pictures > 0, "there is no picture");
}

/// Run it by hand after a change, with the files of the traced Go program:
/// `ROOM_CASES=folder cargo test more_evenings -- --ignored --nocapture`.
#[test]
#[ignore = "it needs a folder with evenings"]
fn more_evenings() {
    let folder = std::env::var("ROOM_CASES").expect("ROOM_CASES names a folder");
    let (pictures, wrong) = replay_all(Path::new(&folder));
    println!("{pictures} pictures agree, and {} files don't", wrong.len());
    assert!(wrong.is_empty(), "{}", wrong.join("\n"));
}
