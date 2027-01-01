//! The names of the pattern files, and the list that the operator reads.

use std::fs;

use grid::{Label, Listed, check_labels, describe, files_below};

fn label(path: &str) -> Label {
    Label::read(path, ".txt").unwrap()
}

#[test]
fn the_name_of_a_file() {
    let read = label("country-folk/061-train-beat.txt");
    assert_eq!(
        (&read.style[..], read.program, &read.name[..]),
        ("country-folk", 61, "train-beat")
    );
    assert_eq!(read.path(), "country-folk/train-beat");
    assert_eq!(label("rock/8-2-beat.txt").program, 8);
}

#[test]
fn a_name_that_says_too_little() {
    let form = "the file's name isn't <style>/<program>-<name>.txt in lowercase letters, digits, and hyphens";
    for (path, want) in [
        ("001-groove.txt", form),
        ("rock/groove.txt", form),
        ("rock/001-groove.mid", form),
        ("rock/0001-groove.txt", form),
        ("Rock/001-groove.txt", form),
        ("rock/001-the--groove.txt", form),
        ("rock/more/001-groove.txt", form),
        ("rock/000-groove.txt", "the program is 0, want 1 to 128"),
        ("rock/129-groove.txt", "the program is 129, want 1 to 128"),
    ] {
        let error = Label::read(path, ".txt").unwrap_err();
        assert!(error.starts_with(want), "{path}: {error}");
    }
}

#[test]
fn two_files_with_one_number_or_name() {
    let files = [
        "blues/007-shuffle.txt",
        "jazz/007-swing.txt",
        "rock/008-shuffle.txt",
    ];
    let labels = files.map(label);
    let mistakes = check_labels(files.into_iter().zip(&labels));
    let want = [
        "jazz/007-swing.txt: blues/007-shuffle.txt already has the program 7, choose another",
        "rock/008-shuffle.txt: blues/007-shuffle.txt already has the name \"shuffle\", choose another",
    ];
    assert_eq!(mistakes, want);
}

#[test]
fn the_list_for_the_operator() {
    let label = label("jazz/050-1-2.txt");
    for (form, want) in [(None, ""), (Some("plain"), ", form: \"plain\"")] {
        let listed = Listed {
            label: &label,
            beats: 3,
            unit: 4,
            quarter_notes_per_minute: 132,
            form,
        };
        let want = format!(
            "patterns:\n  - {{ name: \"1-2\", style: \"jazz\", program: 50, beats: 3, unit: 4, quarterNotesPerMinute: 132{want} }}\n"
        );
        assert_eq!(describe([listed]), want);
    }
}

#[test]
fn the_files_of_a_directory() {
    let directory = tempfile::tempdir().unwrap();
    for name in ["rock/2.txt", "rock/1.txt", "a.txt", "rock/more/3.txt"] {
        let path = directory.path().join(name);
        fs::create_dir_all(path.parent().unwrap()).unwrap();
        fs::write(path, "").unwrap();
    }
    assert_eq!(
        files_below(directory.path()).unwrap(),
        ["a.txt", "rock/1.txt", "rock/2.txt", "rock/more/3.txt"]
    );
    assert_eq!(files_below(&directory.path().join("a.txt")).unwrap(), ["."]);
    let error = files_below(&directory.path().join("gone")).unwrap_err();
    assert_eq!(error, "stat .: no such file or directory");
}
