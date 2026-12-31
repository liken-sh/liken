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
    fs::create_dir_all(root.path().join("patterns/rock")).unwrap();
    fs::write(
        root.path().join("patterns/rock/001-halves.txt"),
        "tempo 100\nbar 1\nroot 8-8-\n",
    )
    .unwrap();
    let (ending, _told) = Ending::pair().unwrap();
    bass::run(root.path(), &["index".into()], &|_| String::new(), &ending).unwrap();
    root
}

type Variables<'a> = &'a [(&'a str, &'a str)];

fn environment(variables: Variables) -> impl Fn(&str) -> String {
    move |name| {
        variables
            .iter()
            .rfind(|(each, _)| *each == name)
            .map(|(_, value)| (*value).into())
            .unwrap_or_default()
    }
}

#[test]
fn index_writes_the_list() {
    let list = fs::read_to_string(an_image().path().join("sequencer.yaml")).unwrap();
    let want = "patterns:\n  - { name: \"halves\", style: \"rock\", program: 1, beats: 4, unit: 4, quarterNotesPerMinute: 100 }\n";
    assert_eq!(list, want);
}

/// Starts the bass on some devices, and without a keyboard when the path is empty.
fn start(root: &Path, clock: &str, chords: &str, out: &str) -> Running {
    let root = root.to_owned();
    let devices = [clock, chords, out].map(str::to_owned);
    Running::start(move |ending| {
        let [clock, chords, out] = &devices;
        let variables = [
            ("MIDI_DEVICE_CLOCK", &clock[..]),
            ("MIDI_DEVICE_CHORDS", chords),
            ("MIDI_DEVICE_OUT", out),
            ("MIDI_CHANNEL_OUT", "2"),
            ("MIDI_CHANNEL_CHORDS", "1"),
        ];
        bass::run(&root, &[], &environment(&variables), ending)
    })
}

const A_MINOR: [u8; 9] = [0x90, 60, 100, 0x90, 64, 100, 0x90, 69, 100];

#[test]
fn the_bass_plays_on_its_devices() {
    let root = an_image();
    let [mut clock, mut chords, mut out] =
        ["clock", "chords", "out"].map(|name| Pipe::new(root.path(), name));
    let playing = start(root.path(), &clock.path, &chords.path, &out.path);
    chords.send(&A_MINOR);
    clock.send(&bar(1));
    // Whichever pipe the program reads first, the note comes.
    assert_eq!(out.read(), [0x91, 33, 112]);
    assert_eq!(playing.end(), Ok(()));
    assert_eq!(out.read(), [0x81, 33, 0, 0xB1, 123, 0]);
}

/// The kubelet can end the pod at any time, also while a keyboard isn't there yet.
#[test]
fn the_bass_ends_before_its_keyboard_is_there() {
    let root = an_image();
    let [mut clock, mut out] = ["clock", "out"].map(|name| Pipe::new(root.path(), name));
    let chords = pipes::make(root.path(), "chords");
    let mut playing = start(root.path(), &clock.path, &chords, &out.path);
    playing.tell();
    clock.send(&bar(1));
    let mut chords = Pipe::open(&chords);
    chords.send(&A_MINOR);
    assert_eq!(playing.result(), Ok(()));
    assert_eq!(out.rest(), []);
}

/// Without an entry chords, the bass has no keyboard, and plays a chord loop.
#[test]
fn the_bass_starts_without_a_keyboard() {
    let root = an_image();
    let [mut clock, mut out] = ["clock", "out"].map(|name| Pipe::new(root.path(), name));
    let a_minor = clock::LoopChord {
        beat: 1,
        numbers: [9, 9, 3, 7, 0],
    };
    let said = clock::LoopBar {
        bar: 1,
        place: 1,
        length: 1,
        chords: [a_minor, Default::default()],
        ..Default::default()
    };
    let playing = start(root.path(), &clock.path, "", &out.path);
    clock.send(&[&said.message()[..], &bar(1)].concat());
    assert_eq!(out.read(), [0x91, 33, 112]);
    assert_eq!(playing.end(), Ok(()));
}

#[test]
fn the_bass_refuses_to_start() {
    let (image, empty) = (an_image(), tempdir().unwrap());
    let missing = empty.path().join("missing").display().to_string();
    let no_file = "no such file or directory";
    let play: &[String] = &["play".into()];
    let index: &[String] = &["index".into()];
    type Case<'a> = (&'a TempDir, &'a [String], (&'a str, &'a str), String);
    let cases: [Case; 6] = [
        (
            &image,
            play,
            ("", ""),
            "the arguments are [\"play\"], want none to play, or index".into(),
        ),
        (
            &image,
            &[],
            ("MIDI_DEVICE_CHORDS", &missing),
            format!("opening the keyboard in MIDI_DEVICE_CHORDS: open {missing}: {no_file}"),
        ),
        (
            &image,
            &[],
            ("MIDI_CHANNEL_CHORDS", "17"),
            "MIDI_CHANNEL_CHORDS is \"17\", want a MIDI channel from 1 to 16, or nothing".into(),
        ),
        (
            &image,
            &[],
            ("MIDI_CHANNEL_OUT", ""),
            "MIDI_CHANNEL_OUT is \"\"".into(),
        ),
        (&empty, &[], ("", ""), no_file.into()),
        (&empty, index, ("", ""), no_file.into()),
    ];
    for (root, arguments, change, want) in cases {
        let null = "/dev/null";
        let variables = [
            ("MIDI_DEVICE_CLOCK", null),
            ("MIDI_DEVICE_CHORDS", null),
            ("MIDI_DEVICE_OUT", null),
            ("MIDI_CHANNEL_OUT", "2"),
            change,
        ];
        let (ending, _told) = Ending::pair().unwrap();
        let error =
            bass::run(root.path(), arguments, &environment(&variables), &ending).unwrap_err();
        assert!(error.contains(&want), "{error}");
    }
}
