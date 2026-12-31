//! The program that sends the clock of a MidiClock with spec.internal.

use std::fs;
use std::process::Command;

use clock::Output;
use clock::pipes::{self, Pipe, Process};
use clock::sender::Beat;

/// Keeps each write with its time.
#[derive(Default)]
struct Cable {
    now: i64,
    written: Vec<(i64, Vec<u8>)>,
}

impl Output for &mut Cable {
    fn write(&mut self, message: &[u8]) -> Result<(), String> {
        self.written.push((self.now, message.to_vec()));
        Ok(())
    }

    fn farewell(&mut self) {}
}

fn beat(arguments: &[&str]) -> Result<Beat, String> {
    Beat::read(
        &arguments
            .iter()
            .map(|each| (*each).to_owned())
            .collect::<Vec<_>>(),
    )
}

/// Sends a beat until a time, and returns the writes.
fn sent(beat: Beat, until: i64) -> Vec<(i64, Vec<u8>)> {
    let cable = std::cell::RefCell::new(Cable::default());
    let now = std::cell::Cell::new(0);
    struct Shared<'a>(&'a std::cell::RefCell<Cable>, &'a std::cell::Cell<i64>);
    impl Output for Shared<'_> {
        fn write(&mut self, message: &[u8]) -> Result<(), String> {
            let mut cable = self.0.borrow_mut();
            cable.now = self.1.get();
            (&mut &mut *cable).write(message)
        }
        fn farewell(&mut self) {}
    }
    let send = beat.send(&mut Shared(&cable, &now), |at| {
        now.set(at.min(until));
        at > until
    });
    send.unwrap();
    cable.into_inner().written
}

#[test]
fn the_sender_sends_an_even_beat() {
    let written = sent(beat(&["120", "3", "4"]).unwrap(), 2_999_000_000);
    let meter = [0xF0, 0x7F, 0x7F, 3, 2, 4, 3, 2, 24, 8, 0xF7];
    let marker = |number| [0xF0, 0x7F, 0x7F, 3, 1, number, 0, 0xF7];
    let ticks = [0xF8; 72];
    let want = [
        &meter[..],
        &marker(1),
        &[0xFA],
        &ticks,
        &meter,
        &marker(2),
        &ticks,
        &meter,
        &marker(3),
        &[0xFC],
    ]
    .concat();
    assert_eq!(
        written
            .iter()
            .flat_map(|(_, bytes)| bytes.clone())
            .collect::<Vec<_>>(),
        want
    );
    let times: Vec<i64> = written
        .iter()
        .filter(|(_, bytes)| bytes == &[0xF8])
        .map(|(at, _)| *at)
        .collect();
    assert_eq!(
        (times[1], times[48], times[143]),
        (20_833_333, 1_000_000_000, 2_979_166_666)
    );
}

/// A Bar Marker counts to 8191, and then the bars begin again.
#[test]
fn the_number_of_a_bar_begins_again() {
    let written = sent(beat(&["6000", "1", "64"]).unwrap(), 3_500_000_000);
    let numbers: Vec<u16> = written
        .iter()
        .filter(|(_, bytes)| bytes.len() == 8)
        .map(|(_, bytes)| u16::from(bytes[5]) | u16::from(bytes[6]) << 7)
        .collect();
    assert_eq!(numbers[8189..8193], [8190, 8191, 1, 2]);
}

#[test]
fn the_sender_checks_its_arguments() {
    for (arguments, want) in [
        (
            &[][..],
            "send-clock has 0 arguments, want a tempo, the beats of a bar, and the unit of a beat",
        ),
        (
            &["fast", "4", "4"],
            "reading the arguments of send-clock: strconv.ParseFloat: parsing \"fast\": invalid syntax",
        ),
        (
            &["1e400", "4", "4"],
            "reading the arguments of send-clock: strconv.ParseFloat: parsing \"1e400\": value out of range",
        ),
        (
            &["0", "4", "4"],
            "the tempo is 0 in 4/4, want a tempo over 0 and a unit such as 4 or 8",
        ),
        (&["120", "4", "3"], "the tempo is 120 in 4/3"),
        (&["120", "0", "4"], "the tempo is 120 in 0/4"),
    ] {
        let error = beat(arguments).unwrap_err();
        assert!(error.starts_with(want), "{error}");
    }
}

#[test]
fn the_program_needs_its_cable() {
    let directory = tempfile::tempdir().unwrap();
    let send = |arguments: &[&str], path: &str| {
        let mut program = Command::new(env!("CARGO_BIN_EXE_send-clock"));
        let ended = program
            .args(arguments)
            .env("MIDI_DEVICE_CLOCK", path)
            .output()
            .unwrap();
        (
            ended.status.success(),
            String::from_utf8(ended.stderr).unwrap(),
        )
    };
    let missing = directory.path().join("missing").display().to_string();
    let want = format!(
        "midi-operator: opening the clock in MIDI_DEVICE_CLOCK: open {missing}: no such file or directory\n"
    );
    assert_eq!(send(&["120", "4", "4"], &missing), (false, want));
    fs::write(&missing, "").unwrap();
    assert!(!send(&["120"], &missing).0);
}

fn start(path: &str) -> Process {
    let mut program = Command::new(env!("CARGO_BIN_EXE_send-clock"));
    Process::start(
        program
            .args(["240", "3", "4"])
            .env("MIDI_DEVICE_CLOCK", path),
    )
}

/// The program on a device, which is a pipe here, until SIGTERM comes.
#[test]
fn the_program_sends_until_it_has_to_end() {
    let directory = tempfile::tempdir().unwrap();
    let mut cable = Pipe::new(directory.path(), "cable");
    let program = start(&cable.path);
    let mut begin = BEGIN.to_vec();
    begin.push(0xF8);
    assert_eq!(cable.read::<21>()[..], begin);
    assert!(program.end().success());
    assert_eq!(cable.rest().last(), Some(&0xFC));
}

/// The meter, the Bar Marker of bar 1, and Start.
const BEGIN: [u8; 20] = [
    0xF0, 0x7F, 0x7F, 3, 2, 4, 3, 2, 24, 8, 0xF7, 0xF0, 0x7F, 0x7F, 3, 1, 1, 0, 0xF7, 0xFA,
];

/// The kubelet can end the pod at any time, also while a device isn't there yet. The
/// clock never ticks then.
#[test]
fn the_program_ends_before_its_cable_is_there() {
    let directory = tempfile::tempdir().unwrap();
    let cable = pipes::make(directory.path(), "cable");
    let program = start(&cable);
    program.tell();
    let mut cable = Pipe::open(&cable);
    assert!(program.result().success());
    assert_eq!(cable.rest(), [&BEGIN[..], &[0xFC]].concat());
}
