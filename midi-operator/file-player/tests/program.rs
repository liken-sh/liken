//! The program on devices, which are pipes here.

use std::fs;
use std::os::fd::OwnedFd;
use std::path::{Path, PathBuf};
use std::thread;
use std::time::Duration;

use clock::Ending;
use clock::pipes::{self, Pipe, Running};
use rustix::event::{PollFd, PollFlags, Timespec, poll};
use rustix::fs::inotify;
use tempfile::{TempDir, tempdir};

/// The Bar Marker of a bar, and the first tick.
fn bar(number: u8) -> [u8; 9] {
    [0xF0, 0x7F, 0x7F, 3, 1, number, 0, 0xF7, 0xF8]
}

fn a_song(key: u8) -> Vec<u8> {
    let note = midifile::Note {
        start: 0,
        length: 96,
        channel: 0,
        key,
        velocity: 80,
        open: false,
    };
    let song = midifile::File {
        ticks_per_quarter_note: 96,
        quarter_notes_per_minute: 100.0,
        beats: 4,
        unit: 4,
        length: 384,
        notes: vec![note],
    };
    song.bytes()
}

fn environment<'a>(clock: &'a str, out: &'a str, channel: &'a str) -> impl Fn(&str) -> String + 'a {
    move |name| {
        let value = match name {
            "MIDI_DEVICE_CLOCK" => clock,
            "MIDI_DEVICE_OUT" => out,
            "MIDI_CHANNEL_OUT" => channel,
            _ => "",
        };
        value.into()
    }
}

/// A directory for the files and one for their list, as the operator mounts them.
fn mounted() -> TempDir {
    let root = tempdir().unwrap();
    fs::create_dir(root.path().join("files")).unwrap();
    fs::create_dir(root.path().join("list")).unwrap();
    root
}

fn start(root: &Path, clock: &str, out: &str) -> Running {
    let (root, clock, out) = (root.to_owned(), clock.to_owned(), out.to_owned());
    Running::start(move |ending| {
        file_player::run(&root, &[], &environment(&clock, &out, "3"), ending)
    })
}

/// Somebody adds a file while the program runs. It comes into the list and plays.
#[test]
fn a_file_that_is_added_while_the_program_runs() {
    let root = mounted();
    let files = root.path().join("files");
    fs::write(files.join("broken.mid"), "an MP3").unwrap();
    let [mut clock, mut out] = ["clock", "out"].map(|name| Pipe::new(root.path(), name));
    let list = Watch::on(&root.path().join("list"));
    let playing = start(root.path(), &clock.path, &out.path);
    list.wait_for("broken.mid");
    fs::write(files.join("riff.mid"), a_song(60)).unwrap();
    list.wait_for("riff");
    // The song is ready for one of the next bars.
    let sending = thread::spawn(move || {
        for _ in 0..2_000 {
            clock.send(&bar(1));
            thread::sleep(Duration::from_millis(1));
        }
        clock
    });
    assert_eq!(out.read(), [0x92, 60, 80]);
    assert_eq!(playing.end(), Ok(()));
    drop(sending);
}

/// The kubelet can end the pod at any time, also while a device isn't there yet.
#[test]
fn the_player_ends_before_its_clock_is_there() {
    let root = mounted();
    fs::write(root.path().join("files/riff.mid"), a_song(60)).unwrap();
    let clock = pipes::make(root.path(), "clock");
    let mut out = Pipe::new(root.path(), "out");
    let mut playing = start(root.path(), &clock, &out.path);
    playing.tell();
    let mut clock = Pipe::open(&clock);
    clock.send(&bar(1));
    assert_eq!(playing.result(), Ok(()));
    assert!(out.rest().is_empty());
}

/// Hears when the program writes its list, which it renames into place.
struct Watch(OwnedFd, PathBuf);

impl Watch {
    fn on(directory: &Path) -> Self {
        let hears = inotify::init(inotify::CreateFlags::NONBLOCK).unwrap();
        inotify::add_watch(&hears, directory, inotify::WatchFlags::MOVED_TO).unwrap();
        Self(hears, directory.join("sequencer.yaml"))
    }

    fn wait_for(&self, words: &str) {
        let has_them = || fs::read_to_string(&self.1).is_ok_and(|list| list.contains(words));
        while !has_them() {
            let limit = Timespec {
                tv_sec: 10,
                tv_nsec: 0,
            };
            let count = poll(&mut [PollFd::new(&self.0, PollFlags::IN)], Some(&limit)).unwrap();
            assert!(count > 0, "the list never had {words}");
            let _ = rustix::io::read(&self.0, &mut [0; 4096]);
        }
    }
}

#[test]
fn index_checks_the_files_and_writes_the_list() {
    let root = mounted();
    let (ending, _told) = Ending::pair().unwrap();
    let index = || file_player::run(root.path(), &["index".into()], &|_| String::new(), &ending);
    assert!(
        index()
            .unwrap_err()
            .ends_with(" has no MIDI files, want some such as classical/ode-to-joy.mid")
    );
    fs::write(root.path().join("files/a riff.mid"), a_song(60)).unwrap();
    index().unwrap();
    let list = fs::read_to_string(root.path().join("sequencer.yaml")).unwrap();
    let want = "patterns:\n  - { name: \"a-riff\", style: \"\", program: 1, beats: 4, unit: 4, quarterNotesPerMinute: 100 }\n";
    assert_eq!(list, want);
    fs::write(root.path().join("files/broken.mid"), "an MP3").unwrap();
    assert!(
        index()
            .unwrap_err()
            .contains("can't play:\nbroken.mid: this isn't a Standard MIDI File")
    );
}

#[test]
fn the_program_refuses_to_start() {
    let root = mounted();
    let (ending, _told) = Ending::pair().unwrap();
    let error =
        file_player::run(root.path(), &[], &environment("", "", "17"), &ending).unwrap_err();
    assert!(error.starts_with("MIDI_CHANNEL_OUT is \"17\""), "{error}");
    let error = file_player::run(
        root.path(),
        &["play".into()],
        &environment("", "", "1"),
        &ending,
    )
    .unwrap_err();
    assert!(error.starts_with("the arguments are [\"play\"]"), "{error}");
}
