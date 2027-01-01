//! Plays the scripts of testdata/recordings.txt on a fake clock. The file also has what
//! the Go program that the bass replaced did with each of them, to the nanosecond.

use std::fs;
use std::path::Path;

use bass::{Ears, Pattern, Player, load_patterns};
use clock::room::{Recording, Room, Script};

fn library(files: &[(&str, String)]) -> Vec<Pattern> {
    let directory = tempfile::tempdir().unwrap();
    for (name, text) in files {
        let path = directory.path().join(format!("{name}.txt"));
        fs::create_dir_all(path.parent().unwrap()).unwrap();
        fs::write(path, text).unwrap();
    }
    load_patterns(directory.path()).unwrap()
}

#[test]
fn each_recording_plays_the_same() {
    let ours = Path::new(env!("CARGO_MANIFEST_DIR")).join("patterns");
    let all = Recording::read_all(include_str!("../testdata/recordings.txt"));
    assert!(all.len() > 200);
    for case in all {
        let files = case.files();
        let mut patterns = if files.is_empty() {
            load_patterns(&ours).unwrap()
        } else {
            library(&files)
        };
        if let Some(only) = case.setting("only") {
            patterns.retain(|pattern| {
                only == format!("{}/{}", pattern.label.style, pattern.label.name)
            });
        }
        let chords = case
            .setting("chords")
            .map(|channel| channel.parse().unwrap());
        let ears = Ears {
            keyboard: case.setting("alone").is_none(),
            chords,
            ..Ears::NONE
        };
        let player = Player::new(patterns, Vec::new(), ears, Box::new(|_: usize| 0)).unwrap();
        let story = Room::play(Script::read(&case.script), player, case.channel(2));
        assert_eq!(story, case.story, "{}", case.name);
    }
}
