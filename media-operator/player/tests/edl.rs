//! The program edl.

use std::path::Path;
use std::process::{Command, Output};

use tempfile::TempDir;

fn edl(arguments: &[&str]) -> Output {
    Command::new(env!("CARGO_BIN_EXE_edl"))
        .args(arguments)
        .output()
        .unwrap()
}

fn album(name: &str) -> String {
    let folder = Path::new(env!("CARGO_MANIFEST_DIR"))
        .join("testdata/albums")
        .join(name);
    folder.to_str().unwrap().to_owned()
}

#[test]
fn it_prints_the_timeline() {
    let folder = album("every-format");
    let text = String::from_utf8(edl(&[&folder]).stdout).unwrap();
    let first = format!("{folder}/01 - one.mp3");
    assert!(
        text.starts_with(&format!(
            "# mpv EDL v0\n%{}%{first},title=%8%Prélude\n",
            first.len()
        )),
        "{text}"
    );
}

#[test]
fn the_block_has_what_the_tags_say() {
    for (name, block) in [
        (
            "every-format",
            r#"{"type":"music","hint":"album","artist":"Claude Debussy","album":"Suite bergamasque","year":1905}"#,
        ),
        // The first file has every tag in an older form of ID3.
        (
            "id3",
            r#"{"type":"music","hint":"album","artist":"Claude Debussy","album":"Suite bergamasque","year":1905}"#,
        ),
        ("id3/16 - no tag.mp3", r#"{"type":"music","hint":"album"}"#),
    ] {
        let output = edl(&["--block", &album(name)]);
        assert_eq!(
            String::from_utf8(output.stdout).unwrap(),
            format!("{block}\n"),
            "{name}"
        );
    }
}

#[test]
fn a_problem_has_an_exit_code_and_a_message() {
    let empty = TempDir::new().unwrap();
    for (arguments, code, problem) in [
        (&[][..], 2, "usage: edl"),
        (&["--block"], 2, "usage: edl"),
        (&["one", "two"], 2, "usage: edl"),
        (&[empty.path().to_str().unwrap()], 1, "no audio files"),
        (&["/missing"], 1, "/missing"),
    ] {
        let output = edl(arguments);
        assert_eq!(output.status.code(), Some(code), "{arguments:?}");
        let message = String::from_utf8(output.stderr).unwrap();
        assert!(message.contains(problem), "{arguments:?}: {message}");
    }
}
