use std::sync::atomic::{AtomicBool, Ordering};

use tempfile::TempDir;

use super::*;

fn video(path: &str, modified: i64) -> Video {
    Video {
        library: "features".into(),
        path: path.into(),
        language: "en".into(),
        text: format!("{path}.srt"),
        modified,
        episode: path.starts_with("serial"),
    }
}

fn said(text: &str) -> Vec<Line> {
    vec![Line {
        start_ms: 61_500,
        text: text.into(),
    }]
}

// The paths of the videos one expression meets.
fn paths(path: &Path, expression: &str) -> Vec<String> {
    let reader = Reader::open(path).unwrap();
    reader
        .matching(expression, 25)
        .unwrap()
        .into_iter()
        .map(|id| reader.video(id).unwrap().1)
        .collect()
}

#[test]
fn an_indexed_line_is_found_by_its_folded_words_and_quoted_as_it_is_written() {
    let dir = TempDir::new().unwrap();
    let path = dir.path().join("index.db");
    let mut index = Index::open(&path).unwrap();
    let lines = said("KEEPER: We're gonna need\na lantern! [thunder]");
    index.put([(video("a.mkv", 1), lines)]).unwrap();

    let reader = Reader::open(&path).unwrap();
    let found = reader.matching("\"were going to need a lan\" *", 25);
    let id = found.unwrap()[0];
    assert_eq!(
        reader.lines(id).unwrap(),
        said("We're gonna need a lantern!")
    );
    assert!(paths(&path, "\"thunder\"").is_empty());
}

#[test]
fn films_answer_before_episodes_whatever_order_they_were_indexed_in() {
    let dir = TempDir::new().unwrap();
    let path = dir.path().join("index.db");
    let mut index = Index::open(&path).unwrap();
    for name in ["serial-1.mkv", "b.mkv", "serial-2.mkv", "a.mkv"] {
        index.put([(video(name, 1), said("Ahoy there."))]).unwrap();
    }
    index.trim().unwrap();
    assert_eq!(
        paths(&path, "\"ahoy there\""),
        ["b.mkv", "a.mkv", "serial-1.mkv", "serial-2.mkv"]
    );
}

#[test]
fn a_video_indexed_again_answers_by_its_new_text_alone() {
    let dir = TempDir::new().unwrap();
    let path = dir.path().join("index.db");
    let mut index = Index::open(&path).unwrap();
    index
        .put([(video("a.mkv", 1), said("Bring the lantern."))])
        .unwrap();
    index
        .put([(video("a.mkv", 2), said("Bring the rope."))])
        .unwrap();

    assert!(paths(&path, "\"lantern\"").is_empty());
    assert_eq!(paths(&path, "\"rope\""), ["a.mkv"]);
    let held = index.held().unwrap();
    assert_eq!(held[&video("a.mkv", 2).key()], ("a.mkv.srt".to_string(), 2));

    index.remove(&[video("a.mkv", 2).key()]).unwrap();
    assert!(paths(&path, "\"rope\"").is_empty());
    assert!(index.held().unwrap().is_empty());
}

#[test]
fn an_index_survives_being_opened_again() {
    let dir = TempDir::new().unwrap();
    let path = dir.path().join("index.db");
    let mut index = Index::open(&path).unwrap();
    index.put([(video("a.mkv", 1), said("Ahoy."))]).unwrap();
    drop(index);
    assert_eq!(Index::open(&path).unwrap().held().unwrap().len(), 1);
}

// What a file can be instead of an index.
enum Damage {
    Junk,
    Truncated,
    Version,
    Emptied,
}

#[test]
fn a_file_that_is_no_index_of_this_version_is_built_again() {
    for damage in [
        Damage::Junk,
        Damage::Truncated,
        Damage::Version,
        Damage::Emptied,
    ] {
        let dir = TempDir::new().unwrap();
        let path = dir.path().join("index.db");
        let mut index = Index::open(&path).unwrap();
        index.put([(video("a.mkv", 1), said("Ahoy."))]).unwrap();
        index.trim().unwrap();
        drop(index);
        damaged(&path, &damage);

        let mut index = Index::open(&path).unwrap();
        assert!(index.held().unwrap().is_empty());
        index.put([(video("b.mkv", 1), said("Ahoy."))]).unwrap();
        assert_eq!(paths(&path, "\"ahoy\""), ["b.mkv"]);
    }
}

fn damaged(path: &Path, damage: &Damage) {
    match damage {
        Damage::Junk => std::fs::write(path, "not a database, not a database").unwrap(),
        Damage::Truncated => {
            let bytes = std::fs::read(path).unwrap();
            std::fs::write(path, &bytes[..5_000]).unwrap();
        }
        Damage::Version => Connection::open(path)
            .unwrap()
            .pragma_update(None, "user_version", VERSION + 1)
            .unwrap(),
        Damage::Emptied => std::fs::write(path, "").unwrap(),
    }
}

#[test]
fn a_file_that_cannot_be_opened_is_an_error_and_not_a_rebuild() {
    let dir = TempDir::new().unwrap();
    assert!(Index::open(&dir.path().join("missing/index.db")).is_err());
    assert!(Reader::open(&dir.path().join("index.db")).is_err());
}

#[test]
fn lines_that_do_not_unpack_are_no_lines() {
    assert!(unpacked(b"junk").is_empty());
}

// A search that opened the old file and the new one's shared memory ended
// the whole process, so without the lock this test fails by a crash or
// never ends. Most runs without it do so within the rounds given here.
#[test]
fn an_index_is_deleted_and_built_again_beside_searches_that_open_it() {
    let dir = TempDir::new().unwrap();
    let path = dir.path().join("index.db");
    let done = AtomicBool::new(false);
    std::thread::scope(|scope| {
        for _ in 0..4 {
            scope.spawn(|| {
                while !done.load(Ordering::Relaxed) {
                    let _ = Reader::open(&path);
                }
            });
        }
        for _ in 0..600 {
            remove(&path);
            let mut index = Index::open(&path).unwrap();
            index.put([(video("a.mkv", 1), said("Ahoy."))]).unwrap();
        }
        done.store(true, Ordering::Relaxed);
    });
    assert_eq!(paths(&path, "\"ahoy\""), ["a.mkv"]);
}
