//! Plays the scripts of testdata/recordings.txt on a fake clock. The file also has what
//! the Go program that the drums replaced did with each of them, to the nanosecond.

mod image;

use clock::room::{Recording, Room, Script};
use drums::Player;

#[test]
fn each_recording_plays_the_same() {
    let texts = image::texts();
    let all = Recording::read_all(include_str!("../testdata/recordings.txt"));
    assert!(all.len() > 90);
    for case in all {
        let mut files = case.files();
        if files.is_empty() {
            files = texts
                .iter()
                .map(|(name, text)| (&name[..], text.clone()))
                .collect();
        }
        let mut patterns = image::library(&files);
        if let Some(only) = case.setting("only") {
            patterns.retain(|pattern| {
                only == format!("{}/{}", pattern.label.style, pattern.label.name)
            });
        }
        let story = Room::play(
            Script::read(&case.script),
            Player::new(patterns),
            case.channel(10),
        );
        assert_eq!(story, case.story, "{}", case.name);
    }
}
