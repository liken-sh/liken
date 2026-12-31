//! Plays the scripts of testdata/recordings.txt on a fake clock, while the files change.
//! testdata/recordings.txt also has what the Go program that this one replaced did with
//! each of them, to the nanosecond, and the list that it wrote for the operator.

use std::cell::{Cell, RefCell};
use std::collections::BTreeMap;
use std::fs;
use std::path::{Path, PathBuf};
use std::rc::Rc;
use std::sync::Arc;

use clock::Inputs;
use clock::room::{Recording, Room, Script, hex, logged};
use file_player::{Copying, Player, Ready, Shelf, Songs};

/// Reads the files in the thread of the test, at the time when the program's own thread
/// would: after a second without a change. Reading takes no time here.
struct AtOnce {
    shelf: RefCell<Shelf>,
    wanted: Cell<usize>,
    copying: RefCell<Copying>,
    clock: Room,
}

impl AtOnce {
    fn settle(&self) {
        if self.copying.borrow_mut().ends(self.clock.now()) {
            self.read();
        }
    }

    fn read(&self) {
        let mut shelf = self.shelf.borrow_mut();
        shelf.read(&mut |_| {});
        shelf.load(true);
    }
}

struct Shared(Rc<AtOnce>);

impl Songs for Shared {
    fn ready(&self) -> Option<Arc<Ready>> {
        self.0.settle();
        self.0.shelf.borrow().ready.clone()
    }

    fn choose(&self, number: usize) {
        self.0.settle();
        if self.0.wanted.replace(number) != number {
            let mut shelf = self.0.shelf.borrow_mut();
            shelf.wanted = Some(number);
            shelf.load(false);
        }
    }
}

/// The files of a case. Its names have %20 for a space.
#[derive(Clone)]
struct Files(PathBuf);

impl Files {
    fn at(&self, name: &str) -> PathBuf {
        let path = self.0.join(name.replace("%20", " "));
        let _ = fs::create_dir_all(path.parent().unwrap());
        path
    }

    /// Does one step of a script: `p` puts a file, `d` deletes one, and `l` makes a link.
    /// Some of them can't, as when a directory has the name.
    fn step(&self, words: &str) {
        let _ = match words.split(' ').collect::<Vec<_>>()[..] {
            ["p", name, data] => fs::write(self.at(name), hex(data)),
            ["d", name] => fs::remove_file(self.at(name)),
            ["l", name, to] => std::os::unix::fs::symlink(to, self.at(name)),
            _ => panic!("{words}"),
        };
    }
}

/// Returns what the program wrote, and then its log and its list. The log has the lines
/// of two threads, so their order says nothing.
fn story(case: &Recording) -> String {
    let directory = tempfile::tempdir().unwrap();
    let (files, list) = (
        Files(directory.path().join("files")),
        directory.path().join("list"),
    );
    fs::create_dir_all(&files.0).unwrap();
    fs::create_dir_all(&list).unwrap();
    let list = case.setting("list").is_none().then_some(list);
    for (name, data) in case.files() {
        files.step(&format!("p {name} {data}"));
    }
    if let Some(numbers) = case.setting("numbers") {
        fs::write(list.as_ref().unwrap().join("numbers.json"), numbers).unwrap();
    }
    let channel = case.channel(1);
    let room = Room::new(Script::read(&case.script));
    let clock = room.clone();
    let (songs, mut log) = logged(|| {
        let songs = AtOnce {
            shelf: RefCell::new(Shelf::new(&files.0, list.clone(), channel)),
            wanted: Cell::new(0),
            copying: RefCell::default(),
            clock,
        };
        songs.read();
        Rc::new(songs)
    });
    let (hears, changes) = (songs.clone(), files.clone());
    let room = room.on_step(move |now, words| {
        hears.settle();
        if words == "n" {
            hears.copying.borrow_mut().goes_on(now)
        } else {
            changes.step(words)
        }
    });
    let player = Player::new(Rc::new(Shared(songs.clone())), channel);
    let played = room.follow(player, channel);
    log.extend(logged(|| songs.settle()).1);
    let log: String = log.iter().map(|line| format!("! {line}\n")).collect();
    let shown = played + &log + &list.map(|list| listed(&list)).unwrap_or_default();
    in_order(&shown.replace(&files.0.display().to_string(), "/files"))
}

fn listed(list: &Path) -> String {
    let text = fs::read_to_string(list.join("sequencer.yaml")).unwrap();
    let numbers = fs::read(list.join("numbers.json")).unwrap_or_default();
    let numbers: BTreeMap<String, i64> = serde_json::from_slice(&numbers).unwrap_or_default();
    let lines: String = text
        .trim()
        .lines()
        .map(|line| format!("! {line}\n"))
        .collect();
    format!("{lines}! {}\n", numbers.len())
}

fn in_order(story: &str) -> String {
    let mut lines: Vec<&str> = story.lines().collect();
    lines.sort_by_key(|line| if line.starts_with('>') { "" } else { line });
    lines.join("\n")
}

#[test]
fn each_recording_plays_the_same() {
    let all = Recording::read_all(include_str!("../testdata/recordings.txt"));
    assert!(all.len() > 60);
    for case in all {
        assert_eq!(story(&case), in_order(&case.story), "{}", case.name);
    }
}
