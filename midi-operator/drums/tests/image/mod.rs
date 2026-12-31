//! Makes the MIDI files of the image, as its build does.

use std::fs;
use std::path::Path;

use drums::{Pattern, load_patterns, notation::parse};

/// Loads patterns from their text, by the name of their file.
pub fn library(texts: &[(&str, String)]) -> Vec<Pattern> {
    let directory = tempfile::tempdir().unwrap();
    for (name, text) in texts {
        let path = directory.path().join(format!("{name}.mid"));
        fs::create_dir_all(path.parent().unwrap()).unwrap();
        fs::write(path, parse(text).unwrap().bytes()).unwrap();
    }
    load_patterns(directory.path()).unwrap()
}

/// The texts of the image, by the name of their file.
pub fn texts() -> Vec<(String, String)> {
    let directory = Path::new(env!("CARGO_MANIFEST_DIR")).join("patterns");
    let files = grid::files_below(&directory).unwrap();
    let names = files.iter().filter_map(|file| file.strip_suffix(".txt"));
    names
        .map(|name| {
            (
                name.to_owned(),
                fs::read_to_string(directory.join(format!("{name}.txt"))).unwrap(),
            )
        })
        .collect()
}
