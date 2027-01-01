use std::fs;
use std::path::Path;

use bass::{describe, load_patterns};

const HALVES: &str = "tempo 100\nbar 1\nroot 8-8-\n";

fn write(directory: &Path, name: &str, text: &str) {
    let path = directory.join(name);
    fs::create_dir_all(path.parent().unwrap()).unwrap();
    fs::write(path, text).unwrap();
}

#[test]
fn the_patterns_of_a_directory() {
    let directory = tempfile::tempdir().unwrap();
    write(
        directory.path(),
        "metal/101-gallop.txt",
        "tempo 160\nlike halves\n",
    );
    write(directory.path(), "rock/1-halves.txt", HALVES);
    write(
        directory.path(),
        "jazz/049-waltz.txt",
        "tempo 150\nmeter 3/4\nbars 1 2\nroot 8--\n",
    );
    let patterns = load_patterns(directory.path()).unwrap();
    assert_eq!(
        describe(&patterns, &[]),
        "patterns:\n  - { name: \"halves\", style: \"rock\", program: 1, beats: 4, unit: 4, quarterNotesPerMinute: 100 }\n  \
         - { name: \"waltz\", style: \"jazz\", program: 49, beats: 3, unit: 4, quarterNotesPerMinute: 150 }\n  \
         - { name: \"gallop\", style: \"metal\", program: 101, beats: 4, unit: 4, quarterNotesPerMinute: 160 }\n"
    );
    assert_eq!(patterns[1].bars.len(), 2);
}

#[test]
fn a_file_that_the_bass_cannot_play() {
    for (name, text, want) in [
        (
            "rock/groove.txt",
            HALVES,
            "rock/groove.txt: the file's name isn't <style>/<program>-<name>.txt",
        ),
        (
            "rock/101-groove.mid",
            "MThd",
            "rock/101-groove.mid: the file's name isn't",
        ),
        (
            "rock/000-groove.txt",
            HALVES,
            "the program is 0, want 1 to 128",
        ),
        (
            "rock/129-groove.txt",
            HALVES,
            "the program is 129, want 1 to 128",
        ),
        (
            "blues/100-groove.txt",
            HALVES,
            "rock/100-taken.txt: blues/100-groove.txt already has the program 100, choose another",
        ),
        (
            "blues/101-taken.txt",
            HALVES,
            "rock/100-taken.txt: blues/101-taken.txt already has the name \"taken\", choose another",
        ),
        (
            "rock/101-groove.txt",
            "tempo 0",
            "rock/101-groove.txt: line 1: tempo is \"0\"",
        ),
    ] {
        let directory = tempfile::tempdir().unwrap();
        write(directory.path(), "rock/100-taken.txt", HALVES);
        write(directory.path(), name, text);
        let error = load_patterns(directory.path()).err().unwrap();
        assert!(error.contains(want), "{error}");
    }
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
