//! The program subtitlefonts, as the build of the player image runs it.

use std::process::{Command, Output};

use tempfile::TempDir;

fn subtitlefonts(arguments: &[&str]) -> Output {
    Command::new(env!("CARGO_BIN_EXE_subtitlefonts"))
        .args(arguments)
        .output()
        .unwrap()
}

#[test]
fn a_missing_argument_gives_the_usage() {
    let output = subtitlefonts(&["/house.ttf"]);
    assert_eq!(output.status.code(), Some(2));
    assert!(output.stderr.starts_with(b"usage: subtitlefonts "));
}

/// The build of the image stops, because an image without the copies draws small subtitles.
#[test]
fn a_font_that_is_missing_is_an_error() {
    let folder = TempDir::new().unwrap();
    let path = folder.path().to_str().unwrap();
    let output = subtitlefonts(&["/missing.ttf", path, path]);
    assert_eq!(output.status.code(), Some(1));
    assert!(output.stderr.starts_with(b"subtitlefonts: "));
}
