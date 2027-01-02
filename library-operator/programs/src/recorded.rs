//! The cases in `testdata/`, one to a line, with the answers of the Go program.

use std::path::{Path, PathBuf};

use serde::de::DeserializeOwned;

/// Runs a check with each case of a file. `RECORDED_FROM` names another directory with files of the
/// same names, for a run with more cases than the repository keeps.
pub fn each<T: DeserializeOwned>(name: &str, check: impl Fn(T)) {
    let text =
        std::fs::read_to_string(path(name)).unwrap_or_else(|error| panic!("{name}: {error}"));
    assert!(!text.is_empty(), "{name} has no case");
    for (at, line) in text.lines().enumerate() {
        check(
            serde_json::from_str(line).unwrap_or_else(|error| panic!("{name}, case {at}: {error}")),
        );
    }
}

fn path(name: &str) -> PathBuf {
    let held = Path::new(env!("CARGO_MANIFEST_DIR"))
        .join("testdata")
        .join(name);
    let Some(more) = std::env::var_os("RECORDED_FROM") else {
        return held;
    };
    let other = Path::new(&more).join(held.file_name().expect("a name of a file"));
    if other.exists() { other } else { held }
}

/// The bytes of a base64 text, as Go's encoding/json writes a list of bytes.
pub fn bytes(text: &str) -> Vec<u8> {
    let value = |letter: u8| match letter {
        b'A'..=b'Z' => letter - b'A',
        b'a'..=b'z' => letter - b'a' + 26,
        b'0'..=b'9' => letter - b'0' + 52,
        b'+' => 62,
        b'/' => 63,
        _ => panic!("{letter} is not a letter of base64"),
    };
    let mut bytes = Vec::with_capacity(text.len() / 4 * 3);
    let (mut held, mut bits) = (0_u32, 0);
    for letter in text.trim_end_matches('=').bytes() {
        held = held << 6 | u32::from(value(letter));
        bits += 6;
        if bits >= 8 {
            bits -= 8;
            bytes.push((held >> bits) as u8);
        }
    }
    bytes
}
