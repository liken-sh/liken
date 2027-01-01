//! The examples of the screen (`screen/testdata/`) are pages that control can send. That each one
//! is a line of the contract is a test of `screen-contract`.

use std::collections::BTreeSet;
use std::fs::read_to_string;
use std::path::Path;

use screen_contract::{Hint, Line, Page, State};

/// The place of each key at the foot. Two keys with one place never come together.
fn place(keys: &str) -> Option<u32> {
    Some(match keys {
        "enter" => 60,
        "backspace" | "delete" | "↑ ↓" | "− =" => 340,
        "b" | "l" => 550,
        "m" | "r" | "g" => 752,
        "← →" => 850,
        "s" => 904,
        "[ ]" => 1050,
        "\\" => 1268,
        "f" | "n" | "k" => 1160,
        "j" => 1406,
        "esc" | "c" => 1400,
        "/" => 1860,
        _ => return None,
    })
}

/// Returns the keys that have no place at the foot, or one that another key has.
fn crowded(foot: &[Hint]) -> Vec<&str> {
    let mut taken = BTreeSet::new();
    let keys = foot.iter().map(|hint| &*hint.keys);
    keys.filter(|keys| place(keys).is_none_or(|place| !taken.insert(place)))
        .collect()
}

/// Checks what the screen expects of every page.
pub fn check(name: &str, page: &Page) {
    let lit = page.rows.iter().filter(|row| row.lit).count();
    assert!(lit <= 1, "{name}: {lit} rows are lit");
    let crowded = crowded(&page.foot);
    assert!(
        crowded.is_empty(),
        "{name}: the hints {crowded:?} have no place of their own"
    );
}

#[test]
fn control_can_send_the_pages_of_the_screens_examples() {
    let folder = Path::new("../screen/testdata").read_dir().unwrap();
    let mut count = 0;
    for file in folder.map(|entry| entry.unwrap().path()) {
        let name = file.file_name().unwrap().to_string_lossy().into_owned();
        if !name.starts_with("page-") {
            continue;
        }
        let line: Line = serde_json::from_str(&read_to_string(&file).unwrap()).unwrap();
        let page = line.page.as_ref().unwrap();
        check(&name, page);
        // An older screen reads these two together.
        match line.state {
            State::Ready => assert_eq!(line.session, None, "{name}"),
            State::Recording => assert!(line.session.is_some(), "{name}"),
            _ => {}
        }
        for track in page.rows.iter().flat_map(|row| &row.tracks) {
            let known = line.tracks.iter().any(|known| known.name == *track);
            assert!(known, "{name}: a row has the unknown track {track}");
        }
        count += 1;
    }
    assert!(count > 50, "only {count} examples were there");
}
