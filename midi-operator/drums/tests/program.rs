//! The program on devices, which are pipes here.

use std::fs;
use std::path::Path;

use clock::Ending;
use clock::pipes::{self, Pipe, Running};
use tempfile::{TempDir, tempdir};

/// The Bar Marker of a bar, and the first tick.
fn bar(number: u8) -> [u8; 9] {
    [0xF0, 0x7F, 0x7F, 3, 1, number, 0, 0xF7, 0xF8]
}

/// The files of the image below a directory, with their list.
fn an_image() -> TempDir {
    let root = tempdir().unwrap();
    let file = drums::notation::parse("tempo 100\nbar 1\nkick 8888\n").unwrap();
    fs::create_dir_all(root.path().join("patterns/rock")).unwrap();
    fs::write(
        root.path().join("patterns/rock/001-quarters.mid"),
        file.bytes(),
    )
    .unwrap();
    let (ending, _told) = Ending::pair().unwrap();
    drums::run(root.path(), &["index".into()], &|_| String::new(), &ending).unwrap();
    root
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

#[test]
fn index_writes_the_list() {
    let list = fs::read_to_string(an_image().path().join("sequencer.yaml")).unwrap();
    let want = "patterns:\n  - { name: \"quarters\", style: \"rock\", program: 1, beats: 4, unit: 4, quarterNotesPerMinute: 100 }\n";
    assert_eq!(list, want);
}

fn start(root: &Path, clock: &str, out: &str) -> Running {
    let (root, clock, out) = (root.to_owned(), clock.to_owned(), out.to_owned());
    Running::start(move |ending| drums::run(&root, &[], &environment(&clock, &out, "10"), ending))
}

#[test]
fn the_drums_play_on_their_devices() {
    let root = an_image();
    let [mut clock, mut out] = ["clock", "out"].map(|name| Pipe::new(root.path(), name));
    let playing = start(root.path(), &clock.path, &out.path);
    clock.send(&bar(1));
    assert_eq!(out.read(), [0x99, 36, 112]);
    assert_eq!(playing.end(), Ok(()));
    assert_eq!(out.read(), [0x89, 36, 0]);
}

/// The kubelet can end the pod at any time, also while a device isn't there yet.
#[test]
fn the_drums_end_before_their_clock_is_there() {
    let root = an_image();
    let clock = pipes::make(root.path(), "clock");
    let mut out = Pipe::new(root.path(), "out");
    let mut playing = start(root.path(), &clock, &out.path);
    playing.tell();
    let mut clock = Pipe::open(&clock);
    clock.send(&bar(1));
    assert_eq!(playing.result(), Ok(()));
    assert_eq!(out.rest(), []);
}

/// The kubelet waits for the end of the program, and a synthesizer that is gone reads
/// nothing.
#[test]
fn the_drums_end_while_their_output_is_full() {
    let root = an_image();
    let [mut clock, mut out] = ["clock", "out"].map(|name| Pipe::new(root.path(), name));
    out.fill();
    let playing = start(root.path(), &clock.path, &out.path);
    clock.send(&bar(1));
    clock.wait_until_read();
    assert!(playing.end().unwrap_err().ends_with("i/o timeout"));
}

#[test]
fn one_device_for_both_directions() {
    let root = an_image();
    let cable = pipes::make(root.path(), "cable");
    // Only a program that opens the pipe once, to read and to write, doesn't wait for
    // another one here.
    assert_eq!(start(root.path(), &cable, &cable).end(), Ok(()));
}

#[test]
fn the_drums_refuse_to_start() {
    let (image, empty) = (an_image(), tempdir().unwrap());
    let missing = empty.path().join("missing").display().to_string();
    let (null, no_file) = ("/dev/null", "no such file or directory");
    let play: &[String] = &["play".into()];
    let index: &[String] = &["index".into()];
    for (root, arguments, env, want) in [
        (
            &image,
            play,
            environment(null, null, "10"),
            "the arguments are [\"play\"], want none to play, or index".into(),
        ),
        (
            &image,
            &[],
            environment(null, null, "17"),
            "MIDI_CHANNEL_OUT is \"17\", want a MIDI channel from 1 to 16".into(),
        ),
        (
            &image,
            &[],
            environment(&missing, null, "10"),
            format!("opening the clock in MIDI_DEVICE_CLOCK: open {missing}: {no_file}"),
        ),
        (
            &image,
            &[],
            environment(null, &missing, "10"),
            format!("opening the output in MIDI_DEVICE_OUT: open {missing}: {no_file}"),
        ),
        (&empty, &[], environment(null, null, "10"), no_file.into()),
        (&empty, index, environment(null, null, "10"), no_file.into()),
    ] {
        let (ending, _told) = Ending::pair().unwrap();
        let error = drums::run(root.path(), arguments, &env, &ending).unwrap_err();
        assert!(error.contains(&want), "{error}");
    }
}
