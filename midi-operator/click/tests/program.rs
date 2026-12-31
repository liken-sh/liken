//! The program on devices, which are pipes here.

use std::path::Path;
use std::process::{Command, Stdio};

use clock::pipes::{self, Pipe, Process};
use tempfile::tempdir;

/// The click on some devices.
fn click(clock: &str, out: &str, channel: &str) -> Command {
    let mut click = Command::new(env!("CARGO_BIN_EXE_click"));
    click
        .env("MIDI_DEVICE_CLOCK", clock)
        .env("MIDI_DEVICE_OUT", out)
        .env("MIDI_CHANNEL_OUT", channel);
    click
}

/// The click that plays, between the one that sends the clock and a synthesizer.
fn playing(directory: &Path) -> (Pipe, Process, Pipe) {
    let (mut clock, mut out) = (Pipe::new(directory, "clock"), Pipe::new(directory, "out"));
    let click = Process::start(&mut click(&clock.path, &out.path, "10"));
    clock.send(&COUNT_IN);
    assert_eq!(out.read(), [0x99, 0x4C, 0x70]);
    (clock, click, out)
}

/// The Bar Marker of a count-in, and its first tick.
const COUNT_IN: [u8; 9] = [0xF0, 0x7F, 0x7F, 3, 1, 0, 0, 0xF7, 0xF8];

#[test]
fn the_click_plays_on_its_devices() {
    let directory = tempdir().unwrap();
    let (_clock, click, mut out) = playing(directory.path());
    assert!(click.end().success());
    assert_eq!(out.read(), [0x89, 0x4C, 0]);
}

/// The kubelet can end the pod at any time, also while a device isn't there yet.
#[test]
fn the_click_ends_before_its_clock_is_there() {
    let directory = tempdir().unwrap();
    let clock = pipes::make(directory.path(), "clock");
    let mut out = Pipe::new(directory.path(), "out");
    let click = Process::start(&mut click(&clock, &out.path, "10"));
    click.tell();
    let mut clock = Pipe::open(&clock);
    clock.send(&COUNT_IN);
    assert!(click.result().success());
    assert_eq!(out.rest(), []);
}

/// A device can carry both directions, and a program opens it once then.
#[test]
fn one_device_for_both_directions() {
    let directory = tempdir().unwrap();
    let cable = pipes::make(directory.path(), "cable");
    // Only a program that opens the pipe once, to read and to write, doesn't wait for
    // another one here.
    let click = Process::start(&mut click(&cable, &cable, "10"));
    assert!(click.end().success());
}

#[test]
fn the_click_ends_when_its_clock_is_gone() {
    let directory = tempdir().unwrap();
    let (clock, click, mut out) = playing(directory.path());
    drop(clock);
    assert!(!click.result().success());
    assert_eq!(out.read(), [0x89, 0x4C, 0]);
}

/// The kubelet waits for the end of the program, and a synthesizer that is gone reads
/// nothing.
#[test]
fn the_click_ends_while_its_output_is_full() {
    let directory = tempdir().unwrap();
    let (mut clock, mut out) = (
        Pipe::new(directory.path(), "clock"),
        Pipe::new(directory.path(), "out"),
    );
    out.fill();
    let click = Process::start(&mut click(&clock.path, &out.path, "10"));
    clock.send(&COUNT_IN);
    clock.wait_until_read();
    assert!(!click.end().success(), "the note had no room");
}

/// Nobody has to end the click then.
#[test]
fn the_click_ends_without_its_clock_and_without_room() {
    let directory = tempdir().unwrap();
    let (clock, click, mut out) = playing(directory.path());
    out.fill();
    drop(clock);
    assert!(!click.result().success());
}

#[test]
fn the_click_refuses_to_start() {
    let missing = tempdir()
        .unwrap()
        .path()
        .join("missing")
        .display()
        .to_string();
    for (clock, out, channel, want) in [
        (
            &missing[..],
            &missing[..],
            "",
            "MIDI_CHANNEL_OUT is \"\", want a MIDI channel from 1 to 16".to_owned(),
        ),
        (
            &missing,
            &missing,
            "0",
            "MIDI_CHANNEL_OUT is \"0\", want a MIDI channel from 1 to 16".into(),
        ),
        (
            &missing,
            &missing,
            "10",
            format!("opening the clock in MIDI_DEVICE_CLOCK: open {missing}"),
        ),
        (
            "/dev/null",
            &missing,
            "10",
            format!("opening the output in MIDI_DEVICE_OUT: open {missing}"),
        ),
    ] {
        let ended = click(clock, out, channel)
            .stderr(Stdio::piped())
            .output()
            .unwrap();
        let error = String::from_utf8(ended.stderr).unwrap();
        assert!(
            !ended.status.success() && error.starts_with(&format!("click: {want}")),
            "{error}"
        );
    }
}

/// The operator reads this list from the image.
#[test]
fn the_list_has_both_patterns() {
    let list = include_str!("../sequencer.yaml");
    let lines: Vec<&str> = list.lines().filter(|line| !line.starts_with('#')).collect();
    assert_eq!(lines[0], "patterns:");
    for (name, program) in [("count-in", 1), ("every-beat", 2)] {
        assert!(
            list.contains(&format!("name: {name}"))
                && list.contains(&format!("program: {program}")),
            "{list}"
        );
    }
}

/// The guide builds the click step by step, so its code is this code.
#[test]
fn the_guide_shows_this_program() {
    let guide = include_str!("../../docs/content/docs/guides/write-a-sequencer.md");
    let program = [
        include_str!("../src/click.rs"),
        include_str!("../src/main.rs"),
    ]
    .concat();
    let shown = |language: &str| -> Vec<&str> {
        let blocks = guide.split(language).skip(1);
        blocks
            .map(|block| block.split("```").next().unwrap())
            .collect()
    };
    let code = shown("```rust\n");
    assert!(code.len() > 5);
    for snippet in code {
        assert!(
            program.contains(snippet),
            "the click doesn't have this code of the guide:\n{snippet}"
        );
    }
    let crates = shown("```toml\n")[0];
    for (name, features) in [("rustix", "[\"event\", \"fs\"]"), ("signal-hook", "")] {
        // The guide says 1 where ours is pinned to =1.2.3, so a reader gets the newest one.
        let version = version_of(name, crates);
        let pinned = version_of(name, include_str!("../../Cargo.toml"));
        assert!(
            pinned.starts_with(&format!("={version}.")) && crates.contains(features),
            "{name} is {pinned}, and {version} in the guide"
        );
    }
    let list = shown("```yaml\n")[0];
    assert!(
        include_str!("../sequencer.yaml").contains(list),
        "sequencer.yaml has no such list:\n{list}"
    );
}

/// The version that a Cargo.toml has for a crate.
fn version_of<'a>(name: &str, manifest: &'a str) -> &'a str {
    let line = manifest.lines().find(|line| line.starts_with(name));
    let versions = line.unwrap().split('"').nth(1);
    versions.unwrap()
}
