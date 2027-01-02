use std::fs;
use std::time::{Duration, SystemTime};

use super::super::tests::{Opened, opened};
use super::*;
use crate::clock::Clock;

/// A library on a volume, with a clock that is three days ahead. Every file of it is old then.
struct Library {
    root: tempfile::TempDir,
    opened: Opened,
}

fn library(files: &[&str]) -> Library {
    let root = tempfile::tempdir().unwrap();
    for file in files {
        let path = root.path().join(file);
        fs::create_dir_all(path.parent().unwrap()).unwrap();
        fs::write(path, "x").unwrap();
    }
    let mut opened = opened(&[], "");
    let later = SystemTime::now() + Duration::from_secs(3 * 24 * 60 * 60);
    opened.program.clock = Clock::by_hand(later);
    Library { root, opened }
}

impl Library {
    /// Removes what the notes name, and returns the log and the files that are left.
    fn removed(&self, notes: &[(&str, &str)]) -> (Vec<String>, Vec<String>) {
        for (name, note) in notes {
            fs::write(self.opened.phases.path().join(name), note).unwrap();
        }
        let mut close = Close::of_the_container(&self.opened.program).unwrap();
        close.root = self.root.path().to_owned();
        close.log = self
            .opened
            .program
            .log
            .with_root(&close.root.to_string_lossy());
        close.remove_leftovers();
        (self.opened.lines.take(), files(self.root.path(), ""))
    }
}

fn files(root: &Path, below: &str) -> Vec<String> {
    let mut all = Vec::new();
    for entry in fs::read_dir(root.join(below)).unwrap() {
        let path = Path::new(below).join(entry.unwrap().file_name());
        let path = path.to_string_lossy().into_owned();
        if root.join(&path).is_dir() {
            all.extend(files(root, &path));
        } else {
            all.push(path);
        }
    }
    all.sort();
    all
}

const FILM: &str = "Film (1982)/Film (1982).mkv";

#[test]
fn only_what_the_video_left_behind_goes() {
    let library = library(&[
        FILM,
        "Film (1982)/Film (1982).trickplay/320/0.jpg",
        "Film (1982)/Old.trickplay/320/0.jpg",
        "Film (1982)/.liken/titles/Old.mkv.jsonl",
        "Film (1982)/.liken/titles/Film (1982).mkv.jsonl",
        "Film (1982)/poster.jpg",
        "Film (1982)/.poster.jpg.liken-tmp-job",
        "outside.mkv",
    ]);
    let orphans = r#"{"outputs":[
        {"title":"Film (1982)","entry":"Old.trickplay","kind":"tiles"},
        {"title":"Film (1982)","entry":"Film (1982).trickplay","kind":"tiles"},
        {"title":"Film (1982)","entry":"Gone.trickplay","kind":"tiles"},
        {"title":"Film (1982)","entry":"Old.mkv","kind":"records"},
        {"title":"Film (1982)","entry":"Film (1982).mkv","kind":"records"},
        {"title":"Film (1982)","entry":"Film (1982).mkv","kind":"video"},
        {"title":"..","entry":"Old.trickplay","kind":"tiles"}],
        "temporaries":["../outside","/outside.mkv","","Film (1982)/poster.jpg"]}"#;
    let (log, left) = library.removed(&[(ORPHANS, orphans)]);
    assert_eq!(
        log,
        [
            "library.liken.sh: removed 2 outputs of gone videos and 0 stale temporaries, kept 3, and \
          could not remove 6"
        ]
    );
    let kept = [
        "Film (1982)/.liken/titles/Film (1982).mkv.jsonl",
        "Film (1982)/.poster.jpg.liken-tmp-job",
        FILM,
        "Film (1982)/Film (1982).trickplay/320/0.jpg",
        "Film (1982)/poster.jpg",
        "outside.mkv",
    ];
    assert_eq!(left, kept);
}

#[test]
fn a_partial_file_goes_when_it_is_old() {
    let partial = "Film (1982)/.liken/titles/Film.mkv.jsonl.partial-pod-1-7";
    let library = library(&[FILM, partial, "Film (1982)/notes.txt"]);
    let note = format!("[{partial:?}, \"../x\", \"Film (1982)/notes.txt\", \"gone\"]");
    let (log, left) = library.removed(&[(PARTIALS, &note)]);
    assert!(!log.join("\n").contains("Film"), "{log:?}");
    assert!(left.contains(&FILM.to_owned()) && left.contains(&"Film (1982)/notes.txt".to_owned()));
    assert!(
        log.iter()
            .any(|line| line.contains("refusing to remove path:")),
        "{log:?}"
    );
}

#[test]
fn a_note_that_can_not_be_read_removes_nothing() {
    let library = library(&[FILM, ".liken/art.yaml", ".liken/titles/model.json"]);
    let (log, left) = library.removed(&[(PARTIALS, "{"), (ORPHANS, "[")]);
    let told = [
        "could not read the stale partial files the scan found: ",
        "could not read the outputs of gone videos the scan found: ",
        "removed the files of the .liken directory at the library root and kept the titles model",
    ];
    for (line, told) in log.iter().zip(told) {
        assert!(line.contains(told), "{line}");
    }
    assert_eq!(left, [".liken/titles/model.json", FILM]);
}

#[test]
fn a_path_is_below_the_root_or_refused() {
    for (path, below) in [
        ("a", true),
        ("a/../b", true),
        ("./a", true),
        ("", false),
        ("/a", false),
        ("..", false),
        ("a/../../b", false),
    ] {
        assert_eq!(is_below(path), below, "{path}");
    }
}
