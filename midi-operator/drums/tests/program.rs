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

fn index(root: &Path) -> Result<String, String> {
    let (ending, _told) = Ending::pair().unwrap();
    drums::run(root, &["index".into()], &|_| String::new(), &ending)?;
    Ok(fs::read_to_string(root.join("sequencer.yaml")).unwrap())
}

fn write(root: &Path, name: &str, data: &[u8]) {
    let path = root.join(name);
    fs::create_dir_all(path.parent().unwrap()).unwrap();
    fs::write(path, data).unwrap();
}

/// The files that the Dockerfile copies.
fn our_image() -> TempDir {
    let root = tempdir().unwrap();
    for directory in ["patterns", "forms"] {
        let from = Path::new(env!("CARGO_MANIFEST_DIR")).join(directory);
        for file in grid::files_below(&from).unwrap() {
            let data = fs::read(from.join(&file)).unwrap();
            write(root.path(), &format!("{directory}/{file}"), &data);
        }
    }
    root
}

#[test]
fn the_list_has_the_forms_and_what_a_pattern_asks_for() {
    let list = index(our_image().path()).unwrap();
    let want = r#"forms:
  - { name: "plain", number: 1 }
  - { name: "signpost", number: 2, beats: 4, unit: 4, defaultFor: ["rock"] }
  - { name: "hold-the-one", number: 3, beats: 4, unit: 4, defaultFor: ["funk"] }
  - { name: "trading", number: 4, beats: 4, unit: 4, defaultFor: ["soul"] }
  - { name: "breath", number: 5, beats: 4, unit: 4 }
"#;
    assert!(list.ends_with(want), "{list}");
    let asking: Vec<&str> = list
        .lines()
        .filter(|line| line.ends_with(r#", form: "plain" }"#))
        .filter_map(|line| line.split('"').nth(1))
        .collect();
    assert_eq!(
        asking,
        [
            "big-chorus",
            "rock-fill",
            "second-line",
            "linear-funk",
            "disco",
            "funk-fill",
            "slow-jam",
            "soul-fill"
        ]
    );
}

/// The Dockerfile in the README adds a file, and a person can also replace one of ours.
#[test]
fn a_persons_own_midi_files_in_our_image() {
    let root = our_image();
    let before = index(root.path()).unwrap().lines().count();
    let own = drums::notation::parse("tempo 190\nmeter 3/4\nbar 1\nkick 888\n").unwrap();
    write(
        root.path(),
        "patterns/metal/097-double-kick.mid",
        &own.bytes(),
    );
    write(
        root.path(),
        "patterns/rock/001-straight-eighths.mid",
        &own.bytes(),
    );
    let list = index(root.path()).unwrap();
    assert_eq!(list.lines().count(), before + 1);
    for want in [
        r#"{ name: "double-kick", style: "metal", program: 97, beats: 3, unit: 4, quarterNotesPerMinute: 190 }"#,
        r#"{ name: "straight-eighths", style: "rock", program: 1, beats: 3, unit: 4, quarterNotesPerMinute: 190 }"#,
    ] {
        assert!(list.contains(want), "{list}");
    }
}

#[test]
fn a_form_with_a_mistake_fails_the_build() {
    for (name, text, want) in [
        (
            "forms/106-own.txt",
            "default for country-folk, rokc\neach 8 bars: play a\npart a\nhat 9...",
            "106-own.txt: line 1: no pattern has the style \"rokc\"",
        ),
        (
            "forms/106-own.txt",
            "each 8 bars: play a\npart a\nhat 9...\npart b\nhat 9...",
            "106-own.txt: line 4: no circle plays the part b",
        ),
        (
            "forms/106-own.txt",
            "each 8 bars: play a and b\npart a\nhat 9...\npart b\nkick 9...",
            "106-own.txt: line 1: nobody would hear the part a, because b takes its place",
        ),
        (
            "forms/006-own.txt",
            "each 8 bars: play a\npart a\ndrum 9...",
            "forms:\n006-own.txt: line 3: there's no drum or setting named \"drum\"",
        ),
        (
            "forms/006-own.txt",
            "each 8 bars: play a\npart a from beat 4\nhat 9...\nsnare ..9.",
            "006-own.txt: line 3: hat has a stroke before the part a begins, want dots there",
        ),
        (
            "forms/006-own.txt",
            "each 8 bars: play a\npart a only snare\nhat 9...",
            "006-own.txt: line 3: hat isn't in the part a, which has only snare",
        ),
        (
            "forms/006-own.txt",
            "each 8 bars: play a\npart a only hi-hat",
            "006-own.txt: line 2: there's no drum named \"hi-hat\"",
        ),
        (
            "forms/006-own.txt",
            "each 8 bars: play a\npart a\nhat 9......",
            "006-own.txt: line 3: hat has 7 steps, which don't divide",
        ),
        (
            "forms/006-own.txt",
            "each 8 bars: change time to cymbal",
            "006-own.txt: line 1: there's no drum named \"cymbal\"",
        ),
        (
            "forms/006-own.txt",
            "each 8 bars: change pattern to polka",
            "006-own.txt: line 1: there's no pattern named \"polka\"",
        ),
        (
            "forms/006-own.txt",
            "each 8 bars: play a\npart a\nsnare 8...\npart a for polka",
            "006-own.txt: line 4: there's no pattern named \"polka\"",
        ),
        (
            "forms/006-own.txt",
            "each 8 bars: change pattern to rock-in-three",
            "006-own.txt: line 1: the pattern rock-in-three is in 3/4, want one in 4/4",
        ),
        (
            "forms/006-own.txt",
            "default for rock",
            "006-own.txt: 002-signpost.txt already is the default for rock, choose another",
        ),
        (
            "forms/005-own.txt",
            "",
            "005-own.txt: 005-breath.txt already has the number 5, choose another",
        ),
        (
            "patterns/rock/101-own.txt",
            "tempo 100\nform plian\nbar 1\nkick 9...",
            "rock/own: form is \"plian\", want plain, signpost, hold-the-one, trading, or breath",
        ),
        (
            "patterns/rock/101-own.txt",
            "tempo 100\nfill 4, else 2\nbar 1\nkick 9...",
            "rock/101-own.txt: fill is \"4, else 2\", and the last bar of the pattern is 1",
        ),
        (
            "patterns/rock/101-own.txt",
            "fill 4",
            "line 1: fill is \"4\", want the bar with the fill and another one",
        ),
        (
            "patterns/rock/101-own.txt",
            "time left-foot",
            "line 1: time is \"left-foot\", want the drum that keeps the time",
        ),
        (
            "patterns/rock/101-own.txt",
            "form",
            "line 1: form has no name, want a line such as: form plain",
        ),
    ] {
        let root = our_image();
        write(root.path(), name, text.as_bytes());
        let error = index(root.path()).expect_err(text);
        assert!(error.contains(want), "{error}");
    }
}

#[test]
fn show_prints_a_form() {
    let root = our_image();
    let show = |words: &str| {
        let arguments: Vec<String> = words.split(' ').map(str::to_owned).collect();
        drums::picture(root.path(), &arguments)
    };
    let want = "trading on a loop of 10 bars, 40 bars until it begins again

   1  .. ...L ...F
  11  .. ...- ...F
  21  rr rrrL rrrF
  31  rr rrr- rrrB

  .  the pattern
  L  each 4 bars: play lift, 1st of 2
  F  each 8 bars: play fill-a, fill-b in turn, from either
  r  after each 16 bars: change time to ride
  B  each 32 bars: play big, then crash 8
  -  a turn for somebody else
";
    assert_eq!(show("trading --loop 10").unwrap(), want);
    assert_eq!(
        show("plain --loop 1").unwrap(),
        "plain on a loop of 1 bar: the pattern, and nothing else\n"
    );
    let file = root.path().join("forms/002-signpost.txt");
    let of_a_file = show(&file.display().to_string()).unwrap();
    assert!(of_a_file.contains("without a loop, 32 bars"), "{of_a_file}");
    for (words, want) in [
        (
            "polka",
            "there's no form named \"polka\", want plain, signpost,",
        ),
        ("trading --loop 33", "--loop is \"33\", want 1 to 32 bars"),
        (
            "trading 12",
            "the arguments after show are [\"trading\" \"12\"], want a form or a file",
        ),
        (
            "polka.txt",
            "reading the form polka.txt: no such file or directory",
        ),
    ] {
        let error = show(words).unwrap_err();
        assert!(error.starts_with(want), "{error}");
    }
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
            "the arguments are [\"play\"], want none to play, index to check".into(),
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

/// Some editors write one, and nobody sees it.
#[test]
fn a_byte_order_mark_is_no_mistake() {
    let root = our_image();
    let form = "\u{feff}default for blues\neach 8 bars: play a\npart a\nhat 9...";
    write(root.path(), "forms/106-own.txt", form.as_bytes());
    let pattern = "\u{feff}tempo 100\nbar 1\nkick 9...";
    write(
        root.path(),
        "patterns/metal/097-own.txt",
        pattern.as_bytes(),
    );
    let list = index(root.path()).unwrap();
    assert!(list.contains(r#"name: "own", number: 106"#), "{list}");
}
